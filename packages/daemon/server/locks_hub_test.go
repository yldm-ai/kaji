//go:build !js

package server

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHubGlobalProjectAndDeviceLocksAcrossHosts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)

	// Both workers have local clones of the same remote repository (placedHost sets up origin -> bare remote).
	sa, err := a.cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: a.project.Path, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	sb, err := b.cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: b.project.Path, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Global project lock: worker A acquires by local cwd; worker B's clone has the same remote and must queue.
	first, err := a.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID:  sa.ID,
		Cwd:        a.project.Path,
		Reason:     "merge main from alpha",
		TTLSeconds: 180,
	})
	if err != nil || !first.Acquired || first.Lock.Scope != protocol.SessionLockScopeHub || first.Lock.Kind != protocol.SessionLockKindProject {
		t.Fatalf("alpha acquire: %+v, %v", first, err)
	}
	second, err := b.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sb.ID,
		Cwd:       b.project.Path,
		Reason:    "merge main from beta",
	})
	if err != nil || second.Acquired || second.Position != 1 || second.Lock.Holder.SessionID != sa.ID || second.Lock.Holder.ServerID != a.ServerID() {
		t.Fatalf("beta should wait behind alpha on global project lock: %+v, %v", second, err)
	}

	// All hosts see the exact same global lock table.
	for name, h := range map[string]*placedHost{"control": control, "a": a, "b": b} {
		list, err := h.cl.ListSessionLocks(ctx)
		if err != nil || len(list) != 1 || list[0].Holder.SessionID != sa.ID || len(list[0].Queue) != 1 {
			t.Fatalf("%s listLocks: %+v, %v", name, list, err)
		}
	}

	// Worker A renews its lease through the hub.
	renewed, err := a.cl.RenewSessionLock(ctx, protocol.SessionLockRequest{
		SessionID:  sa.ID,
		Cwd:        a.project.Path,
		TTLSeconds: 300,
		Reason:     "still merging",
	})
	if err != nil || !renewed.Renewed || renewed.Lock.Holder.Reason != "still merging" {
		t.Fatalf("alpha renew: %+v, %v", renewed, err)
	}

	// Worker A releases -> worker B is promoted and woken across the host link.
	rel, err := a.cl.ReleaseSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sa.ID,
		Cwd:       a.project.Path,
	})
	if err != nil || !rel.Released || rel.Next == nil || rel.Next.SessionID != sb.ID || rel.Next.ServerID != b.ServerID() {
		t.Fatalf("alpha release: %+v, %v", rel, err)
	}
	waitFor(t, 15*time.Second, "beta session to receive lock_granted notification", func() bool {
		tl, err := b.cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sb.ID, Limit: 50})
		if err != nil {
			return false
		}
		return slices.ContainsFunc(tl.Rows, func(r protocol.TimelineRow) bool { return r.Item.ToolName == "lock_granted" })
	})
	if _, err := b.cl.ReleaseSessionLock(ctx, protocol.SessionLockRequest{SessionID: sb.ID, Cwd: b.project.Path}); err != nil {
		t.Fatal(err)
	}

	// 1b. Network git remotes in SSH and HTTPS forms map to the same canonical global project key.
	netA, err := a.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sa.ID,
		RepoURL:   "git@github.com:YLDM-AI/kaji.git",
		Reason:    "release tag",
	})
	if err != nil || !netA.Acquired || netA.Lock.Key != "project:github.com/yldm-ai/kaji" {
		t.Fatalf("network repo acquire: %+v, %v", netA, err)
	}
	netB, err := b.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sb.ID,
		RepoURL:   "https://github.com/yldm-ai/kaji",
		NoWait:    true,
	})
	if err != nil || netB.Acquired || netB.Lock.Key != netA.Lock.Key {
		t.Fatalf("https form should contend with ssh form: %+v, %v", netB, err)
	}
	if _, err := a.cl.ReleaseSessionLock(ctx, protocol.SessionLockRequest{SessionID: sa.ID, RepoURL: "https://github.com/yldm-ai/kaji.git"}); err != nil {
		t.Fatal(err)
	}

	// 2. Global test-device lock: host-scoped and enforced across hosts.
	devA, err := a.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sa.ID,
		Device:    "pixel-8",
		Reason:    "android instrumentation test",
	})
	if err != nil || !devA.Acquired || devA.Lock.Kind != protocol.SessionLockKindDevice || devA.Lock.DeviceHost != a.ServerID() {
		t.Fatalf("alpha device acquire: %+v, %v", devA, err)
	}
	// Worker B requesting the same device on Alpha (referenced by server ID) must contend.
	devBOnAlpha, err := b.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID:  sb.ID,
		Device:     "pixel-8",
		DeviceHost: a.ServerID(),
		NoWait:     true,
	})
	if err != nil || devBOnAlpha.Acquired || devBOnAlpha.Lock.Holder.ServerID != a.ServerID() {
		t.Fatalf("beta targeting alpha's device should contend: %+v, %v", devBOnAlpha, err)
	}
	// Worker B locking its own pixel-8 succeeds concurrently.
	devBLocal, err := b.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{
		SessionID: sb.ID,
		Device:    "pixel-8",
		Reason:    "beta local emulator",
	})
	if err != nil || !devBLocal.Acquired || devBLocal.Lock.DeviceHost != b.ServerID() {
		t.Fatalf("beta local device should succeed: %+v, %v", devBLocal, err)
	}

	// Archiving session on worker drops its lock on the hub automatically.
	if _, err := a.cl.ArchiveSession(ctx, sa.ID, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "hub to drop archived worker session's device lock", func() bool {
		list, err := control.cl.ListSessionLocks(ctx)
		return err == nil && len(list) == 1 && list[0].Holder.SessionID == sb.ID
	})

	// 3. Fail-closed when control computer is unreachable.
	control.Close()
	waitFor(t, 20*time.Second, "worker to notice control computer is away", func() bool {
		_, _, err := b.controlLink()
		return err != nil
	})
	if _, err := b.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{SessionID: sb.ID, Resource: "deploy-slot"}); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("worker must fail closed when hub is unreachable, got: %v", err)
	}
}

// TestLockOfARemovedHost removes the computer of a lock's holder from the fleet: nobody is left there who could release it.
func TestLockOfARemovedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	session := func(h *placedHost) string {
		t.Helper()
		snap, err := h.cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: h.project.Path, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		return snap.ID
	}
	sa, sb := session(a), session(b)
	if res, err := a.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{SessionID: sa, Resource: "deploy"}); err != nil || !res.Acquired {
		t.Fatalf("alpha acquire: %+v, %v", res, err)
	}

	// The control computer asks another one for a lock only while the two disagree about the role.
	cli, _, err := control.conn.links.Client(b.ServerID())
	if err != nil {
		t.Fatal(err)
	}
	if res, err := cli.AcquireSessionLock(ctx, protocol.SessionLockRequest{ServerID: b.ServerID(), SessionID: sb, Resource: "deploy"}); err == nil {
		t.Errorf("a computer that is not the control computer gave out a lock: %+v", res)
	}

	if _, _, known := control.remoteLockSessionState(ctx, a.ServerID(), sa); !known {
		t.Fatal("the holder's computer does not answer")
	}
	host, ok := control.conn.links.Resolve(a.ServerID())
	if !ok {
		t.Fatal("the holder's computer is not in the fleet")
	}
	if err := control.store.DeleteConnectedHost(host.ID); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	if _, active, known := control.remoteLockSessionState(ctx, a.ServerID(), sa); active || !known {
		t.Errorf("a session of a removed computer: active %v, known %v", active, known)
	}
}

// A control computer starts again while sessions of other computers hold and wait for locks. Which of them still live is asked once those computers are connected.
func TestLocksOfOtherComputersOutliveARestart(t *testing.T) {
	home := t.TempDir()
	start := func() *Daemon {
		t.Helper()
		d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	d := start()
	if _, err := d.store.SaveConnectedHost(protocol.ConnectedHost{ID: "away", ServerID: "kaji-away", Name: "Away", URL: "ws://127.0.0.1:1/ws"}); err != nil {
		t.Fatal(err)
	}
	for key, data := range map[string]string{
		"resource:held":    `{"kind":"resource","name":"held","holder":{"sessionId":"se-1","serverId":"kaji-away"}}`,
		"resource:granted": `{"kind":"resource","name":"granted","holder":{"sessionId":"se-2","serverId":"kaji-away","untold":true}}`,
		"resource:mine":    `{"kind":"resource","name":"mine","holder":{"sessionId":"se-gone"},"queue":[{"sessionId":"se-3","serverId":"kaji-away"}]}`,
	} {
		if err := d.store.SaveSessionLock(key, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()

	holders := map[string]string{}
	for _, l := range start().locks.List() {
		holders[l.Name] = l.Holder.SessionID
	}
	want := map[string]string{"held": "se-1", "granted": "se-2", "mine": "se-3"}
	if !maps.Equal(holders, want) {
		t.Errorf("holders after the restart = %v, want %v", holders, want)
	}
}
