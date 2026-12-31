//go:build !js

package eventhooks

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func openFollower(t *testing.T, path string) *Follower {
	t.Helper()
	f, err := OpenFollower(path, path+".cursor")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

func poll(t *testing.T, f *Follower) (ids []string, backlog *protocol.HookBacklog) {
	t.Helper()
	if err := f.Poll(time.Now(), func(e FollowedEvent) error {
		if e.Event.Backlog != nil {
			if backlog != nil {
				t.Error("more than one summary")
			}
			backlog = e.Event.Backlog
			return nil
		}
		ids = append(ids, e.Event.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return ids, backlog
}

func TestFollowerGoesOnAfterItsCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	now := time.Now().UTC()
	take := func(id string, n int64, at time.Time) {
		t.Helper()
		if code := post(r, event(id, n, at), nil); code != 200 {
			t.Fatalf("%s: %d", id, code)
		}
	}
	check := func(f *Follower, want ...string) {
		t.Helper()
		if got, backlog := poll(t, f); !slices.Equal(got, want) || backlog != nil {
			t.Fatalf("got %q and %+v, want %q", got, backlog, want)
		}
	}
	take("before", 1, now)
	f := openFollower(t, path)
	check(f)
	if _, err := OpenFollower(path, path+".cursor"); err == nil {
		t.Error("a second reader took the cursor")
	}
	f.Close()
	// Arrives before the first event was ever handed on.
	take("one", 2, now)
	f = openFollower(t, path)
	check(f, "one")
	check(f)

	// Both sides restart, and the sender repeats itself.
	f.Close()
	r.Close()
	r = openReceiver(t, path, "")
	take("one", 2, now)
	f = openFollower(t, path)
	check(f)
	take("two", 3, now.Add(time.Second))
	take("three", 4, now.Add(2*time.Second))

	// An event that could not be handed on comes again, and the one before it does not.
	n := 0
	if err := f.Poll(time.Now(), func(FollowedEvent) error {
		if n++; n == 2 {
			return errors.New("closed")
		}
		return nil
	}); err == nil {
		t.Fatal("the error was lost")
	}
	f.Close()
	f = openFollower(t, path)
	check(f, "three")

	// A copy takes the place of the file, which tail -F would print all over again.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	check(f)
	take("four", 5, now.Add(3*time.Second))
	check(f, "four")
	f.Close()

	// The file begins anew while nobody reads, with a repeated event in it.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	line := func(body string) string {
		b, _ := json.Marshal(receivedLine{TS: 1, Body: body})
		return string(b) + "\n"
	}
	if err := os.WriteFile(path, []byte(line(event("again", 5, now.Add(3*time.Second)))+line(event("five", 6, now.Add(4*time.Second)))+`{"ts": 1, "bo`), 0o600); err != nil {
		t.Fatal(err)
	}
	f = openFollower(t, path)
	check(f, "five")
}

func TestFollowerSumsUpOldEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	old := time.Now().UTC().Add(-3 * time.Hour)
	for i, id := range []string{"a", "b", "c"} {
		post(r, event(id, int64(i+1), old.Add(time.Duration(i)*time.Minute)), nil)
	}
	failed, _ := json.Marshal(protocol.HookEvent{ID: "failed", Type: protocol.HookSessionFailed, Time: old, ServerID: "b"})
	post(r, string(failed), nil)
	post(r, event("new", 4, time.Now()), nil)
	ids, backlog := poll(t, f)
	if !slices.Equal(ids, []string{"new"}) || backlog == nil || backlog.Count != 4 || backlog.Types[protocol.HookSessionFailed] != 1 || backlog.Types[protocol.HookSessionIdle] != 3 || !backlog.From.Equal(old) || !backlog.To.Equal(old.Add(2*time.Minute)) {
		t.Fatalf("got %q, %+v", ids, backlog)
	}
	f.Close()
	if ids, backlog := poll(t, openFollower(t, path)); len(ids) != 0 || backlog != nil {
		t.Errorf("after a restart: %q, %+v", ids, backlog)
	}
}

// Events that got old while the receiver was away, or came old from a host, arrive as one summary, over a restart too, and failures with them.
func TestSenderSumsUpOldEvents(t *testing.T) {
	url, got := receiver(t, func(int) int { return 200 })
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/", Events: []string{protocol.HookSessionIdle, protocol.HookSessionFailed}}
	file := filepath.Join(t.TempDir(), "queue.json")
	start := func(cfg protocol.EventWebhookConfig) *Sender {
		return newSender("srv", file, func() protocol.EventWebhookConfig { return cfg }, quiet, 5, time.Millisecond)
	}
	old := time.Now().Add(-2 * time.Hour)
	s := start(cfg)
	for i := range 20 {
		s.Emit(protocol.HookEvent{ID: "old" + string(rune('a'+i)), Type: protocol.HookSessionIdle, Time: old.Add(time.Duration(i) * time.Second)})
	}
	s.Emit(protocol.HookEvent{ID: "failed", Type: protocol.HookSessionFailed, Time: old})
	time.Sleep(50 * time.Millisecond)
	s.Close(0)
	cfg.URL = url
	s = start(cfg)
	defer s.Close(0)
	for i := range 5 {
		s.Emit(protocol.HookEvent{ID: "late" + string(rune('a'+i)), Type: protocol.HookSessionIdle, Time: old.Add(time.Hour)})
	}
	s.Emit(protocol.HookEvent{ID: "new", Type: protocol.HookSessionIdle, Time: time.Now()})
	var ids []string
	count, summaries := 0, 0
	for end := time.After(30 * time.Second); count < 26 || len(ids) < 1; {
		select {
		case r := <-got:
			if b := r.ev.Backlog; b != nil {
				count += b.Count
				summaries++
				if r.ev.Type != protocol.HookEventsBacklog || !strings.Contains(r.ev.Summary, "session.idle") {
					t.Errorf("summary = %+v", r.ev)
				}
				continue
			}
			ids = append(ids, r.ev.ID)
		case <-end:
			t.Fatalf("got %q and %d in summaries", ids, count)
		}
	}
	slices.Sort(ids)
	// Another summary is of what came after one was on its way.
	if !slices.Equal(ids, []string{"new"}) || count != 26 || summaries > 3 {
		t.Errorf("got %q and %d in %d summaries", ids, count, summaries)
	}
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	if l := s.Delivery().Latency; l == nil || l.Count != 1 || l.MaxMillis > time.Minute.Milliseconds() {
		t.Errorf("latency = %+v", l)
	}
}

// TestSenderKeepsNewEventsWhenOldOnesFillTheQueue emits a new event while old ones fill the queue behind a delivery that takes its time.
func TestSenderKeepsNewEventsWhenOldOnesFillTheQueue(t *testing.T) {
	arrived, answer := make(chan struct{}), make(chan struct{})
	url, got := receiver(t, func(n int) int {
		if n == 0 {
			close(arrived)
			<-answer
		}
		return 200
	})
	cfg := protocol.EventWebhookConfig{URL: url, Events: []string{protocol.HookSessionIdle}}
	s := newSender("srv", filepath.Join(t.TempDir(), "queue.json"), func() protocol.EventWebhookConfig { return cfg }, quiet, 5, time.Millisecond)
	defer s.Close(0)
	now := time.Now()
	s.Emit(protocol.HookEvent{ID: "first", Type: protocol.HookSessionIdle, Time: now})
	<-arrived
	for i := range 5 {
		s.Emit(protocol.HookEvent{ID: "old" + string(rune('a'+i)), Type: protocol.HookSessionIdle, Time: now.Add(-2 * time.Hour)})
	}
	s.Emit(protocol.HookEvent{ID: "new", Type: protocol.HookSessionIdle, Time: now})
	close(answer)
	if ev := next(t, got).ev; ev.ID != "first" {
		t.Errorf("the first delivery is %+v", ev)
	}
	if ev := next(t, got).ev; ev.ID != "new" {
		t.Errorf("the event after it is %+v, want the new one", ev)
	}
	if b := next(t, got).ev.Backlog; b == nil || b.Count != 5 {
		t.Errorf("the summary is of %+v, want the 5 old events", b)
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	// Every event is written to disk for good, which takes its time on a busy computer.
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}
