//go:build !js

package locks

import (
	"context"
	"errors"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type rig struct {
	mu       sync.Mutex
	saved    map[string][]byte
	sessions map[string]protocol.SessionSnapshot
	sent     []string
	refuse   map[string]bool
}

func newRig(ids ...string) *rig {
	r := &rig{saved: map[string][]byte{}, sessions: map[string]protocol.SessionSnapshot{}, refuse: map[string]bool{}}
	for _, id := range ids {
		r.sessions[id] = protocol.SessionSnapshot{ID: id, Title: "Session " + id, Cwd: "/src/app/" + id, Status: protocol.SessionStatusIdle}
	}
	return r
}

func (r *rig) set(id string, edit func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	snap := r.sessions[id]
	edit(&snap)
	r.sessions[id] = snap
	return snap
}

func (r *rig) table(t *testing.T) *Table {
	t.Helper()
	tb := New(Deps{
		Load: func() (map[string][]byte, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return maps.Clone(r.saved), nil
		},
		Save: func(key string, data []byte) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.saved[key] = data
			return nil
		},
		Delete: func(key string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.saved, key)
			return nil
		},
		Session: func(id string) (protocol.SessionSnapshot, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			snap, ok := r.sessions[id]
			return snap, ok
		},
		Deliver: func(id, event, name, _ string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.refuse[id] {
				return errors.New("session is closed")
			}
			r.sent = append(r.sent, id+" "+event+" "+name)
			return nil
		},
		// Every folder of a path like /src/app/<worktree> belongs to the repository /src/app.
		RepoRoot: func(_ context.Context, cwd string) (string, bool) {
			return filepath.Dir(cwd), strings.HasPrefix(cwd, "/src/")
		},
		SweepInterval: time.Hour,
	})
	if err := tb.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tb.Close)
	return tb
}

func (r *rig) waitSent(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		got = slices.Clone(r.sent)
		r.mu.Unlock()
		if slices.Equal(got, want) {
			return
		}
	}
	t.Fatalf("messages %q, want %q", got, want)
}

func acquire(t *testing.T, tb *Table, req protocol.SessionLockRequest) protocol.SessionLockAcquireResult {
	t.Helper()
	res, err := tb.Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func holderOf(tb *Table, name string) string {
	for _, l := range tb.List() {
		if l.Name == name {
			return l.Holder.SessionID
		}
	}
	return ""
}

func TestWorktreesShareTheirRepositoryLock(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Reason: "merge"}); !res.Acquired || res.Lock.Name != "app" || res.Lock.Repo != "/src/app" {
		t.Fatalf("first session: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a"}); !res.Acquired || res.Lock.Holder.Reason != "merge" {
		t.Fatalf("acquiring again keeps the lock and its reason: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"}); res.Acquired || res.Position != 1 || res.Lock.Holder.Title != "Session a" {
		t.Fatalf("second session: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "c"}); res.Position != 2 {
		t.Fatalf("third session: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"}); res.Position != 1 || len(res.Lock.Queue) != 2 {
		t.Fatalf("asking again must not queue twice: %+v", res)
	}
	res, err := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "a"})
	if err != nil || !res.Released || res.Next == nil || res.Next.SessionID != "b" || res.Next.Title != "Session b" {
		t.Fatalf("release: %+v %v", res, err)
	}
	r.waitSent(t, "b lock-granted app")
	// A waiting session that gives up leaves the holder alone.
	if res, err := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "c"}); err != nil || !res.Released || res.Next.SessionID != "b" {
		t.Fatalf("leave the queue: %+v %v", res, err)
	}
	if res, _ := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "c"}); res.Released {
		t.Fatalf("nothing left to release: %+v", res)
	}
	if _, err := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "b"}); err != nil {
		t.Fatal(err)
	}
	if list := tb.List(); len(list) != 0 || len(r.saved) != 0 {
		t.Fatalf("released lock is still there: %+v %v", list, r.saved)
	}
}

func TestResourceLocks(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "Android-Emulator"}); !res.Acquired || res.Lock.Repo != "" {
		t.Fatalf("resource: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "b", Resource: " android-emulator ", NoWait: true}); res.Acquired || res.Position != 0 || len(res.Lock.Queue) != 0 {
		t.Fatalf("names ignore case, and noWait stays out of the queue: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"}); !res.Acquired {
		t.Fatalf("a resource does not block the repository: %+v", res)
	}
	if _, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "a", Cwd: "/tmp/x"}); err == nil {
		t.Fatal("a folder outside a repository has no lock")
	}
	if _, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "nobody", Resource: "x"}); err == nil {
		t.Fatal("an unknown session cannot hold a lock")
	}
}

func TestSessionsCannotWaitForEachOther(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "x"})
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "b", Resource: "y"})
	if _, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "a", Resource: "y"}); err == nil || !strings.Contains(err.Error(), "release that first") {
		t.Fatalf("waiting with a lock in hand: %v", err)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "y", NoWait: true}); res.Acquired {
		t.Fatalf("noWait may still ask: %+v", res)
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "z"}); !res.Acquired {
		t.Fatalf("a free lock can be added: %+v", res)
	}
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "c", Resource: "x"})
	if _, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "c", Resource: "free"}); err == nil {
		t.Fatal("a waiting session must not take other locks, as it would then wait while holding one")
	}
}

func TestLocksOfGoneSessionsMoveOn(t *testing.T) {
	r := newRig("a", "b", "c", "d")
	tb := r.table(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		acquire(t, tb, protocol.SessionLockRequest{SessionID: id})
	}
	tb.Drop("b")
	r.mu.Lock()
	r.refuse["c"] = true
	r.mu.Unlock()
	tb.SessionUpdated(r.set("a", func(s *protocol.SessionSnapshot) { s.Archived = true }))
	// b left the queue and c cannot be woken, so d is next.
	r.waitSent(t, "d lock-granted app")
	if got := holderOf(tb, "app"); got != "d" {
		t.Fatalf("holder %q", got)
	}
}

func TestIdleHolderLosesTheLockOnlyWhileOthersWait(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	start := time.Now()
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a"})
	tb.sweep(start)
	tb.sweep(start.Add(time.Hour))
	if got := holderOf(tb, "app"); got != "a" {
		t.Fatalf("nobody waits, holder %q", got)
	}
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"})
	tb.sweep(start)
	tb.sweep(start.Add(DefaultIdleLimit - time.Second))
	// A turn between two checks restarts the clock.
	tb.SessionUpdated(r.set("a", func(s *protocol.SessionSnapshot) { s.Status = protocol.SessionStatusRunning }))
	tb.SessionUpdated(r.set("a", func(s *protocol.SessionSnapshot) { s.Status = protocol.SessionStatusIdle }))
	second := start.Add(DefaultIdleLimit)
	tb.sweep(second)
	tb.sweep(second.Add(DefaultIdleLimit - time.Second))
	if got := holderOf(tb, "app"); got != "a" {
		t.Fatalf("within the limit, holder %q", got)
	}
	tb.sweep(second.Add(DefaultIdleLimit))
	r.waitSent(t, "a lock-lost app", "b lock-granted app")
	if got := holderOf(tb, "app"); got != "b" {
		t.Fatalf("holder %q", got)
	}
}

func TestUserReleaseTellsTheHolder(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a"})
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"})
	res, err := tb.Release(t.Context(), protocol.SessionLockRequest{Cwd: "/src/app/a"})
	if err != nil || !res.Released || res.Next.SessionID != "b" {
		t.Fatalf("release: %+v %v", res, err)
	}
	r.waitSent(t, "a lock-lost app", "b lock-granted app")
}

func TestLocksSurviveARestart(t *testing.T) {
	r := newRig("a", "b", "c")
	tb := r.table(t)
	for _, id := range []string{"a", "b", "c"} {
		acquire(t, tb, protocol.SessionLockRequest{SessionID: id})
	}
	tb.Close()
	if _, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "a", Resource: "x"}); err == nil {
		t.Fatal("a closed table takes no locks")
	}

	// The holder went away while the daemon was down.
	r.set("a", func(s *protocol.SessionSnapshot) { s.Archived = true })
	tb = r.table(t)
	r.waitSent(t, "b lock-granted app")
	if name, waits := tb.Waiting("c"); !waits || name != "app" {
		t.Fatalf("queue lost: %q %v", name, waits)
	}
	tb.Close()

	// The daemon stopped after handing the lock over and before saying so.
	r.mu.Lock()
	for key, data := range r.saved {
		r.saved[key] = []byte(strings.Replace(string(data), `"sessionId":"b"`, `"sessionId":"b","untold":true`, 1))
	}
	r.mu.Unlock()
	tb = r.table(t)
	r.waitSent(t, "b lock-granted app", "b lock-granted app")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, waits := tb.Waiting("b"); !waits {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a told holder still counts as waiting")
		}
	}
}

func TestDeviceLocksAndLeaseRenewalAndExpiry(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	res := acquire(t, tb, protocol.SessionLockRequest{
		SessionID:  "a",
		Device:     "Pixel-8",
		DeviceHost: "srv-alpha",
		Reason:     "android e2e",
		TTLSeconds: 60,
	})
	if !res.Acquired || res.Lock.Kind != protocol.SessionLockKindDevice || res.Lock.Key != "device:srv-alpha:pixel-8" || res.Lock.Holder.ExpiresAt == nil {
		t.Fatalf("device acquire: %+v", res)
	}
	// Same device on a different host does not collide.
	otherHost := acquire(t, tb, protocol.SessionLockRequest{
		SessionID:  "b",
		Device:     "pixel-8",
		DeviceHost: "srv-beta",
	})
	if !otherHost.Acquired || otherHost.Lock.Key != "device:srv-beta:pixel-8" {
		t.Fatalf("different host device should not collide: %+v", otherHost)
	}
	// Release beta device so b can wait on alpha device.
	if _, err := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "b", Device: "pixel-8", DeviceHost: "srv-beta"}); err != nil {
		t.Fatal(err)
	}
	// Renew extends expiry.
	origExp := *res.Lock.Holder.ExpiresAt
	renewed, err := tb.Renew(t.Context(), protocol.SessionLockRequest{
		SessionID:  "a",
		Device:     "pixel-8",
		DeviceHost: "srv-alpha",
		TTLSeconds: 300,
		Reason:     "android e2e extended",
	})
	if err != nil || !renewed.Renewed || renewed.Lock.Holder.ExpiresAt == nil || !renewed.Lock.Holder.ExpiresAt.After(origExp) {
		t.Fatalf("renew: %+v %v", renewed, err)
	}
	// Non-holder renew returns Renewed=false.
	denied, err := tb.Renew(t.Context(), protocol.SessionLockRequest{
		SessionID:  "b",
		Device:     "pixel-8",
		DeviceHost: "srv-alpha",
		TTLSeconds: 60,
	})
	if err != nil || denied.Renewed {
		t.Fatalf("non-holder renew should fail: %+v %v", denied, err)
	}
	// Queue b, then expire a's lease via sweep.
	waitRes := acquire(t, tb, protocol.SessionLockRequest{
		SessionID:  "b",
		Device:     "pixel-8",
		DeviceHost: "srv-alpha",
		TTLSeconds: 90,
	})
	if waitRes.Acquired || waitRes.Position != 1 {
		t.Fatalf("wait device: %+v", waitRes)
	}
	tb.sweep(renewed.Lock.Holder.ExpiresAt.Add(time.Second))
	r.waitSent(t, "a lock-lost Pixel-8", "b lock-granted Pixel-8")
	if got := holderOf(tb, "Pixel-8"); got != "b" {
		t.Fatalf("holder after lease expiry = %q, want b", got)
	}
	// Even with empty queue, explicit TTL expiry releases the lock.
	list := tb.List()
	if len(list) != 1 || list[0].Holder.ExpiresAt == nil {
		t.Fatalf("promoted holder should have lease expiry: %+v", list)
	}
	tb.sweep(list[0].Holder.ExpiresAt.Add(time.Second))
	if list := tb.List(); len(list) != 0 {
		t.Fatalf("expired lease with empty queue should be cleared: %+v", list)
	}
}

func TestCrossHostCanonicalProjectLocks(t *testing.T) {
	var mu sync.Mutex
	saved := map[string][]byte{}
	remoteSessions := map[string]protocol.SessionSnapshot{
		"srv-a:s1": {ID: "s1", Title: "Alpha S1", Status: protocol.SessionStatusIdle},
		"srv-b:s1": {ID: "s1", Title: "Beta S1", Status: protocol.SessionStatusIdle},
	}
	var notices []string
	tb := New(Deps{
		LocalServerID:   "srv-control",
		LocalServerName: "Control",
		Scope:           func() string { return protocol.SessionLockScopeHub },
		Load:            func() (map[string][]byte, error) { return maps.Clone(saved), nil },
		Save: func(k string, d []byte) error {
			mu.Lock()
			defer mu.Unlock()
			saved[k] = d
			return nil
		},
		Delete: func(k string) error {
			mu.Lock()
			defer mu.Unlock()
			delete(saved, k)
			return nil
		},
		Session: func(string) (protocol.SessionSnapshot, bool) { return protocol.SessionSnapshot{}, false },
		SessionRemote: func(_ context.Context, serverID, sessionID string) (protocol.SessionSnapshot, bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			s, ok := remoteSessions[serverID+":"+sessionID]
			return s, ok && !s.Archived && s.Status != protocol.SessionStatusClosed, true
		},
		Deliver: func(string, string, string, string) error { return nil },
		DeliverRemote: func(_ context.Context, serverID, sessionID, event, name, _ string) error {
			mu.Lock()
			defer mu.Unlock()
			notices = append(notices, serverID+":"+sessionID+" "+event+" "+name)
			return nil
		},
		RepoCanonical: func(_ context.Context, _, _, repoURL string) (string, string, string, bool) {
			if strings.Contains(repoURL, "yldm-ai/kaji") {
				return "project:github.com/yldm-ai/kaji", "kaji", "github.com/yldm-ai/kaji", true
			}
			return "", "", "", false
		},
		RepoRoot:      func(context.Context, string) (string, bool) { return "", false },
		SweepInterval: time.Hour,
	})
	if err := tb.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tb.Close)

	// Same session ID ("s1") on two different hosts must be treated as distinct claims.
	r1 := acquire(t, tb, protocol.SessionLockRequest{
		ServerID:   "srv-a",
		ServerName: "Alpha",
		SessionID:  "s1",
		RepoURL:    "git@github.com:yldm-ai/kaji.git",
		Reason:     "merge on alpha",
	})
	if !r1.Acquired || r1.Lock.Scope != protocol.SessionLockScopeHub || r1.Lock.Kind != protocol.SessionLockKindProject {
		t.Fatalf("alpha acquire: %+v", r1)
	}
	r2 := acquire(t, tb, protocol.SessionLockRequest{
		ServerID:   "srv-b",
		ServerName: "Beta",
		SessionID:  "s1",
		RepoURL:    "https://github.com/yldm-ai/kaji",
		Reason:     "merge on beta",
	})
	if r2.Acquired || r2.Position != 1 || r2.Lock.Holder.ServerID != "srv-a" {
		t.Fatalf("beta should queue behind alpha: %+v", r2)
	}
	if _, err := tb.Release(t.Context(), protocol.SessionLockRequest{
		ServerID:  "srv-a",
		SessionID: "s1",
		RepoURL:   "git@github.com:yldm-ai/kaji.git",
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := slices.Clone(notices)
		mu.Unlock()
		if slices.Equal(got, []string{"srv-b:s1 lock-granted kaji"}) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("remote grant not delivered: %v", notices)
}

func TestRenewKeepsALockWithoutALease(t *testing.T) {
	r := newRig("a")
	tb := r.table(t)
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "deploy"})
	res, err := tb.Renew(t.Context(), protocol.SessionLockRequest{SessionID: "a", Resource: "deploy", Reason: "still at it"})
	if err != nil || !res.Renewed || res.Lock.Holder.Reason != "still at it" {
		t.Fatalf("renew: %+v, %v", res, err)
	}
	r.set("a", func(s *protocol.SessionSnapshot) { s.Status = protocol.SessionStatusRunning })
	tb.sweep(time.Now().Add(time.Hour))
	if got := holderOf(tb, "deploy"); got != "a" || res.Lock.Holder.ExpiresAt != nil {
		t.Fatalf("a renewal took the lock from its working holder: holder %q, lease until %v", got, res.Lock.Holder.ExpiresAt)
	}
}

func TestLeaseLongerThanTheLimit(t *testing.T) {
	r := newRig("a")
	tb := r.table(t)
	for _, ttl := range []int{int(DefaultMaxLeaseTTL/time.Second) + 1, int(math.MaxInt64 / int64(time.Second) * 3 / 2)} {
		if res, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "a", Resource: "deploy", TTLSeconds: ttl}); err == nil {
			t.Errorf("a lease of %d seconds was granted until %v", ttl, res.Lock.Holder.ExpiresAt)
		}
	}
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "deploy", TTLSeconds: int(DefaultMaxLeaseTTL / time.Second)}); !res.Acquired {
		t.Fatalf("the longest lease: %+v", res)
	}
}

// TestGrantWaitsForAHostOutOfReach lets the host of the next session drop out just as the lock becomes that session's own.
func TestGrantWaitsForAHostOutOfReach(t *testing.T) {
	r := newRig("a", "c")
	tb := r.table(t)
	var away atomic.Bool
	tb.deps.LocalServerID = "control"
	tb.deps.SessionRemote = func(_ context.Context, _, id string) (protocol.SessionSnapshot, bool, bool) {
		return protocol.SessionSnapshot{ID: id, Status: protocol.SessionStatusIdle}, !away.Load(), !away.Load()
	}
	tb.deps.DeliverRemote = func(_ context.Context, _, id, event, name, _ string) error {
		if away.Load() {
			return errors.New("connected host is not online")
		}
		return tb.deps.Deliver(id, event, name, "")
	}
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a", Resource: "deploy"})
	acquire(t, tb, protocol.SessionLockRequest{ServerID: "far", SessionID: "b", Resource: "deploy"})
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "c", Resource: "deploy"})
	away.Store(true)
	if _, err := tb.Release(t.Context(), protocol.SessionLockRequest{SessionID: "a", Resource: "deploy"}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		tb.mu.Lock()
		done := !tb.draining
		tb.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the message is still being sent")
		}
	}
	tb.sweep(time.Now())
	if got := holderOf(tb, "deploy"); got != "b" {
		t.Fatalf("the session lost its turn to %q while its host was out of reach", got)
	}
	away.Store(false)
	tb.sweep(time.Now())
	r.waitSent(t, "b lock-granted deploy")
	// Told once, also by the checks that follow.
	tb.sweep(time.Now())
	r.waitSent(t, "b lock-granted deploy")
	if name, waits := tb.WaitingFor("far", "b"); waits {
		t.Errorf("the session still counts as waiting for %s", name)
	}
}

// TestLostLockIsToldOnceItsHostAnswers has a lease run out while the host of its session is out of reach.
func TestLostLockIsToldOnceItsHostAnswers(t *testing.T) {
	r := newRig("a")
	tb := r.table(t)
	var away atomic.Bool
	tb.deps.LocalServerID = "control"
	tb.deps.SessionRemote = func(_ context.Context, _, id string) (protocol.SessionSnapshot, bool, bool) {
		return protocol.SessionSnapshot{ID: id, Status: protocol.SessionStatusRunning}, !away.Load(), !away.Load()
	}
	tb.deps.DeliverRemote = func(_ context.Context, _, id, event, name, _ string) error {
		if away.Load() {
			return errors.New("connected host is not online")
		}
		return tb.deps.Deliver(id, event, name, "")
	}
	sent := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			tb.mu.Lock()
			done := !tb.draining
			tb.mu.Unlock()
			if done {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the message is still being sent")
			}
		}
	}
	acquire(t, tb, protocol.SessionLockRequest{ServerID: "far", SessionID: "b", Resource: "deploy", TTLSeconds: 60})
	acquire(t, tb, protocol.SessionLockRequest{ServerID: "far", SessionID: "b", Resource: "phone", TTLSeconds: 60})
	away.Store(true)
	tb.sweep(time.Now().Add(2 * time.Minute))
	sent()
	if got := holderOf(tb, "deploy"); got != "" {
		t.Fatalf("the expired lease is still held by %q", got)
	}
	tb.sweep(time.Now())
	away.Store(false)
	// Acquired again meanwhile, so there is nothing to warn of.
	acquire(t, tb, protocol.SessionLockRequest{ServerID: "far", SessionID: "b", Resource: "phone"})
	tb.sweep(time.Now())
	r.waitSent(t, "b lock-lost deploy")
	tb.sweep(time.Now())
	sent()
	r.waitSent(t, "b lock-lost deploy")
}
