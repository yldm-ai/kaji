//go:build !js

package eventhooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A reader that is a day behind hears of what happens now before the questions that are still open, and the failures of that day are counted.
func TestNewEventsPassADayOfWarnings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	put := func(ev protocol.HookEvent) {
		t.Helper()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	// Each of its own session, as the events about one wait keep their order.
	asks := func(id string, at time.Time) protocol.HookEvent {
		ev := question(id, at)
		ev.Session = &protocol.HookSession{ID: id}
		return ev
	}
	const old = 100
	for i := range old {
		// Every other one is a question.
		at := now.Add(-25*time.Hour + time.Duration(i)*10*time.Minute)
		if i%2 == 0 {
			put(failure(fmt.Sprint("old", i), at))
		} else {
			put(asks(fmt.Sprint("old", i), at))
		}
	}
	var got []string
	awaited := false
	f.Await = func() (bool, error) {
		// They arrive while the output still has the event before.
		if len(got) != 3 || awaited {
			return false, nil
		}
		awaited = true
		put(asks("new question", now))
		put(failure("new failure", now))
		return true, nil
	}
	if err := f.Poll(now, func(e FollowedEvent) error { got = append(got, e.Event.ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != old/2+3 || got[3] != "new failure" || got[4] != "new question" {
		t.Fatalf("got %d events, %q", len(got), got[:min(len(got), 8)])
	}
}

// The error of Await ends the follower without losing the event that was next.
func TestFollowerStopsWhileItAwaitsTheReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	if code := post(r, event("a", 1, time.Now()), nil); code != 200 {
		t.Fatal(code)
	}
	stop := errors.New("stop")
	f.Await = func() (bool, error) { return false, stop }
	if err := f.Poll(time.Now(), func(FollowedEvent) error { t.Error("handed on"); return nil }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	f.Close()
	if ids, _ := poll(t, openFollower(t, path)); len(ids) != 1 {
		t.Errorf("got %q", ids)
	}
}

// Behind a receiver that is slow with each event, a new failure is sent before the questions of yesterday.
func TestSenderSendsNewEventsBeforeOldOnes(t *testing.T) {
	held, release := make(chan struct{}, 1), make(chan struct{})
	url, got := receiver(t, func(n int) int {
		if n == 0 {
			held <- struct{}{}
			<-release
		}
		return http.StatusOK
	})
	s := testSender(t, protocol.EventWebhookConfig{URL: url}, t.Output(), 100)
	old := time.Now().Add(-23 * time.Hour)
	for i := range 5 {
		at := old.Add(time.Duration(i) * time.Minute)
		s.Emit(wait(fmt.Sprint("old", i), protocol.HookSessionQuestion, fmt.Sprint("session", i), at, at))
	}
	<-held
	s.Emit(wait("new", protocol.HookSessionQuestion, "new", time.Now(), time.Now()))
	close(release)
	var ids []string
	for range 6 {
		ids = append(ids, next(t, got).ev.ID)
	}
	if ids[1] != "new" {
		t.Errorf("got %q", ids)
	}
}

// A new event that is no warning takes turns with the old questions, so neither waits for all of the other. What is too old for that is still counted.
func TestNewEventsTakeTurnsWithOldQuestions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	put := func(ev protocol.HookEvent) {
		t.Helper()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	old := now.Add(-25 * time.Hour)
	for i := range 50 {
		at := old.Add(time.Duration(i) * time.Minute)
		put(wait(fmt.Sprint("old", i), protocol.HookSessionQuestion, fmt.Sprint("session", i), at, at))
	}
	put(progress("expired", old))
	for i := range 3 {
		put(protocol.HookEvent{ID: fmt.Sprint("idle", i), Type: protocol.HookSessionIdle, Time: now, ServerID: "b"})
	}
	put(failure("new failure", now))
	stop := errors.New("stop")
	var got []string
	emit := func(limit int) func(FollowedEvent) error {
		return func(e FollowedEvent) error {
			if len(got) == limit {
				return stop
			}
			if e.Event.Backlog != nil {
				e.Event.ID = fmt.Sprint("backlog of ", e.Event.Backlog.Count)
			}
			got = append(got, e.Event.ID)
			return nil
		}
	}
	// A restart in between neither repeats nor loses one.
	if err := f.Poll(now, emit(4)); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	f.Close()
	if err := openFollower(t, path).Poll(now, emit(-1)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"new failure", "old0", "idle0", "old1"}; !slices.Equal(got[:4], want) {
		t.Errorf("got %q first, want %q", got[:4], want)
	}
	if i := slices.Index(got, "idle2"); i < 0 || i > 9 {
		t.Errorf("the last new event came at %d", i)
	}
	seen := map[string]bool{}
	for _, id := range got {
		seen[id] = true
	}
	if len(got) != 55 || len(seen) != 55 || got[54] != "backlog of 1" {
		t.Errorf("got %d events, %d different, the last %q", len(got), len(seen), got[len(got)-1])
	}
}

// A 32-hour backlog on the same host, session or pull request does not pull old condition events ahead of fresh ones, and all of it is one summary.
func TestFreshEventsPass32HourSameConditionBacklog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	put := func(ev protocol.HookEvent) {
		t.Helper()
		ev.Severity = ev.Level()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	sameHostPressure := func(id, level, kind string, at time.Time) protocol.HookEvent {
		return protocol.HookEvent{ID: id, Type: protocol.HookHostPressure, Time: at, ServerID: "srv-a", Host: &protocol.HookHost{Level: level, Pressure: &protocol.HostPressure{Kind: kind}}}
	}
	sameSessionWait := func(id, typ string, at time.Time) protocol.HookEvent {
		return protocol.HookEvent{ID: id, Type: typ, Time: at, ServerID: "srv-a", Session: &protocol.HookSession{ID: "sess-1"}}
	}
	samePRChecks := func(id, typ string, at time.Time) protocol.HookEvent {
		return protocol.HookEvent{ID: id, Type: typ, Time: at, ServerID: "srv-a", PullRequest: &protocol.HookPullRequest{ChangeRequestRef: protocol.ChangeRequestRef{URL: "https://example.com/org/repo/pull/1"}}}
	}

	old := now.Add(-32 * time.Hour)
	for i := range 20 {
		at := old.Add(time.Duration(i) * time.Hour)
		pID := fmt.Sprintf("old-pressure-%02d", i)
		level := protocol.PressureWarning
		if i%3 == 1 {
			level = protocol.PressureSevere
		} else if i%3 == 2 {
			level = protocol.PressureNone
		}
		put(sameHostPressure(pID, level, protocol.PressureDisk, at))

		lTyp := protocol.HookHostOffline
		if i%2 == 1 {
			lTyp = protocol.HookHostOnline
		}
		lID := fmt.Sprintf("old-link-%02d", i)
		put(protocol.HookEvent{ID: lID, Type: lTyp, Time: at.Add(time.Minute), ServerID: "srv-a"})

		wTyp := protocol.HookSessionQuestion
		if i%2 == 1 {
			wTyp = protocol.HookSessionResolved
		}
		wID := fmt.Sprintf("old-wait-%02d", i)
		put(sameSessionWait(wID, wTyp, at.Add(2*time.Minute)))

		cTyp := protocol.HookPRChecksFailed
		if i%2 == 1 {
			cTyp = protocol.HookPRChecksPassed
		}
		cID := fmt.Sprintf("old-checks-%02d", i)
		put(samePRChecks(cID, cTyp, at.Add(3*time.Minute)))
	}
	for i := range 5 {
		at := old.Add(time.Duration(i) * time.Hour)
		put(progress(fmt.Sprintf("old-progress-%d", i), at))
		put(protocol.HookEvent{
			ID:       fmt.Sprintf("old-summary-%d", i),
			Type:     protocol.HookEventsBacklog,
			Time:     at.Add(10 * time.Minute),
			ServerID: "srv-a",
			Backlog:  &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionProgress: 3}, From: at, To: at.Add(5 * time.Minute)},
		})
	}

	// Fresh events on the exact same conditions, plus a fresh non-important info event.
	put(sameHostPressure("fresh-pressure-warn", protocol.PressureWarning, protocol.PressureDisk, now.Add(-10*time.Second)))
	put(sameHostPressure("fresh-pressure-crit", protocol.PressureSevere, protocol.PressureDisk, now.Add(-5*time.Second)))
	put(sameHostPressure("fresh-pressure-none", protocol.PressureNone, protocol.PressureDisk, now.Add(-4*time.Second)))
	put(samePRChecks("fresh-checks-fail", protocol.HookPRChecksFailed, now.Add(-9*time.Second)))
	put(samePRChecks("fresh-checks-pass", protocol.HookPRChecksPassed, now.Add(-3*time.Second)))
	put(sameSessionWait("fresh-wait-ask", protocol.HookSessionQuestion, now.Add(-8*time.Second)))
	put(sameSessionWait("fresh-wait-done", protocol.HookSessionResolved, now.Add(-2*time.Second)))
	put(protocol.HookEvent{ID: "fresh-link-down", Type: protocol.HookHostOffline, Time: now.Add(-7 * time.Second), ServerID: "srv-a"})
	put(protocol.HookEvent{ID: "fresh-link-up", Type: protocol.HookHostOnline, Time: now.Add(-1 * time.Second), ServerID: "srv-a"})
	put(protocol.HookEvent{ID: "fresh-idle", Type: protocol.HookSessionIdle, Time: now, ServerID: "srv-a"})

	var got []string
	var finalBacklog *protocol.HookBacklog
	if err := f.Poll(now, func(e FollowedEvent) error {
		if e.Event.Backlog != nil {
			if finalBacklog != nil {
				t.Errorf("got more than one backlog summary: %+v", e.Event.Backlog)
			}
			finalBacklog = e.Event.Backlog
			got = append(got, fmt.Sprintf("backlog(%d)", e.Event.Backlog.Count))
			return nil
		}
		got = append(got, e.Event.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	wantFresh := []string{
		"fresh-pressure-warn",
		"fresh-pressure-crit",
		"fresh-checks-fail",
		"fresh-wait-ask",
		"fresh-link-down",
		"fresh-wait-done",
		"fresh-pressure-none",
		"fresh-checks-pass",
		"fresh-link-up",
	}
	if !slices.Equal(got[:len(wantFresh)], wantFresh) {
		t.Fatalf("first %d events = %q\nwant %q", len(wantFresh), got[:len(wantFresh)], wantFresh)
	}
	if want := []string{"backlog(100)", "fresh-idle"}; !slices.Equal(got[len(wantFresh):], want) || finalBacklog.Severity != protocol.SeverityCritical {
		t.Fatalf("then %q, want %q; summary %+v", got[len(wantFresh):], want, finalBacklog)
	}
}

// In the sender, a fresh event on the same condition passes a day of backlog on that host or session, which is counted.
func TestSenderFreshEventPassesSameConditionBacklog(t *testing.T) {
	held, release := make(chan struct{}, 2), make(chan struct{})
	got := make(chan received, 100)
	var heldCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := received{header: r.Header, body: body}
		_ = json.Unmarshal(body, &rec.ev)
		if heldCount.Add(1) == 1 {
			held <- struct{}{}
			<-release
		}
		w.WriteHeader(http.StatusOK)
		got <- rec
	}))
	t.Cleanup(srv.Close)
	s := testSender(t, protocol.EventWebhookConfig{URL: srv.URL}, t.Output(), 100)
	now := time.Now().UTC()
	old := now.Add(-23 * time.Hour)
	for i := range 6 {
		at := old.Add(time.Duration(i) * time.Hour)
		s.Emit(protocol.HookEvent{
			ID:       fmt.Sprintf("old-pressure-%d", i),
			Type:     protocol.HookHostPressure,
			Time:     at,
			ServerID: "srv-a",
			Host:     &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk}},
		})
		s.Emit(protocol.HookEvent{
			ID:       fmt.Sprintf("old-wait-%d", i),
			Type:     protocol.HookSessionQuestion,
			Time:     at,
			ServerID: "srv-a",
			Session:  &protocol.HookSession{ID: "sess-1"},
		})
	}
	<-held
	s.Emit(protocol.HookEvent{
		ID:       "fresh-pressure-warn",
		Type:     protocol.HookHostPressure,
		Time:     now.Add(-2 * time.Second),
		ServerID: "srv-a",
		Host:     &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk}},
	})
	s.Emit(protocol.HookEvent{
		ID:       "fresh-pressure-crit",
		Type:     protocol.HookHostPressure,
		Time:     now,
		ServerID: "srv-a",
		Host:     &protocol.HookHost{Level: protocol.PressureSevere, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk}},
	})
	s.Emit(protocol.HookEvent{
		ID:       "fresh-wait",
		Type:     protocol.HookSessionQuestion,
		Time:     now,
		ServerID: "srv-a",
		Session:  &protocol.HookSession{ID: "sess-1"},
	})
	close(release)
	var singles []string
	counted := 0
	for !slices.Contains(singles, "fresh-pressure-crit") || !slices.Contains(singles, "fresh-wait") || counted < 11 {
		ev := next(t, got).ev
		if ev.Backlog != nil {
			counted += ev.Backlog.Count
			continue
		}
		singles = append(singles, ev.ID)
	}
	// One old question was under way before the session asked again.
	slices.Sort(singles)
	if want := []string{"fresh-pressure-crit", "fresh-pressure-warn", "fresh-wait"}; len(singles) != 4 || !slices.Equal(singles[:3], want) || counted != 11 {
		t.Errorf("got %q and %d counted, want %q and 11", singles, counted, want)
	}
}

// While a sender is backing off on an old event, a fresh event that arrives goes first as soon as the receiver is back.
func TestSenderBackoffYieldsToFreshEvent(t *testing.T) {
	url, got := receiver(t, func(int) int { return http.StatusOK })
	var mu sync.Mutex
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/"}
	s := newSender("srv", "", func() protocol.EventWebhookConfig {
		mu.Lock()
		defer mu.Unlock()
		return cfg
	}, quiet, 100, 20*time.Millisecond)
	t.Cleanup(func() { s.Close(0) })

	now := time.Now().UTC()
	s.Emit(wait("old-question", protocol.HookSessionQuestion, "old", now.Add(-20*time.Hour), now.Add(-20*time.Hour)))
	waitUntil(t, func() bool { return s.Delivery().Error != "" })

	s.Emit(wait("fresh-question", protocol.HookSessionQuestion, "fresh", now, now))
	mu.Lock()
	cfg.URL = url
	mu.Unlock()

	first := next(t, got).ev.ID
	second := next(t, got).ev.ID
	if first != "fresh-question" || second != "old-question" {
		t.Fatalf("got %q then %q, want fresh-question then old-question", first, second)
	}
}

// Behind a large 32-hour backlog on the same host, fresh events are handed on first and within milliseconds.
func TestFollowerFreshEventLatencyWithLarge32HourBacklog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	put := func(ev protocol.HookEvent) {
		t.Helper()
		ev.Severity = ev.Level()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	old := now.Add(-32 * time.Hour)
	for i := range 500 {
		at := old.Add(time.Duration(i) * 3 * time.Minute)
		switch i % 4 {
		case 0:
			put(protocol.HookEvent{ID: fmt.Sprintf("old-p-%d", i), Type: protocol.HookHostPressure, Time: at, ServerID: "srv-a", Host: &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk}}})
		case 1:
			put(failure(fmt.Sprintf("old-f-%d", i), at))
		default:
			put(progress(fmt.Sprintf("old-d-%d", i), at))
		}
	}
	put(protocol.HookEvent{ID: "fresh-pressure", Type: protocol.HookHostPressure, Time: now, ServerID: "srv-a", Host: &protocol.HookHost{Level: protocol.PressureWarning, Pressure: &protocol.HostPressure{Kind: protocol.PressureDisk}}})
	put(question("fresh-question", now))

	stop := errors.New("stop")
	var got []string
	start := time.Now()
	err := f.Poll(now, func(e FollowedEvent) error {
		got = append(got, e.Event.ID)
		if len(got) == 2 {
			return stop
		}
		return nil
	})
	elapsed := time.Since(start)
	if !errors.Is(err, stop) {
		t.Fatalf("Poll = %v", err)
	}
	if want := []string{"fresh-question", "fresh-pressure"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if elapsed > time.Second {
		t.Fatalf("fresh events took %s behind 32h backlog", elapsed)
	}
}
