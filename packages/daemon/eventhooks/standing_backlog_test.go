//go:build !js

package eventhooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A reader that is a day of warnings and errors behind hears of what happens now before all of them, and loses none.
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
	if len(got) != old+2 || got[3] != "new failure" || got[4] != "new question" {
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

// Behind a receiver that is slow with each event, a new failure is sent before the ones of yesterday.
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
		s.Emit(failure(fmt.Sprint("old", i), old.Add(time.Duration(i)*time.Minute)))
	}
	<-held
	s.Emit(failure("new", time.Now()))
	close(release)
	var ids []string
	for range 6 {
		ids = append(ids, next(t, got).ev.ID)
	}
	if ids[1] != "new" {
		t.Errorf("got %q", ids)
	}
}

// A new event that is no warning takes turns with the old warnings, so neither waits for all of the other. What is too old for that is still counted.
func TestNewEventsTakeTurnsWithOldWarnings(t *testing.T) {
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
		put(failure(fmt.Sprint("old", i), old.Add(time.Duration(i)*time.Minute)))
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
