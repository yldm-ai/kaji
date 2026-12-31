//go:build !js

package eventhooks

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// answeredByState is a session that asked and went on 18 hours ago, as the webhook of a single daemon tells it: with its states alone.
func answeredByState(now time.Time) []protocol.HookEvent {
	old := now.Add(-18 * time.Hour)
	asks := wait("asks", protocol.HookSessionState, "s", old, old)
	goesOn := protocol.HookEvent{ID: "goes on", Type: protocol.HookSessionState, Time: old.Add(time.Minute), ServerID: "b", Session: asks.Session, State: protocol.HookStateRunning, PreviousState: protocol.HookStateNeedsInput}
	return []protocol.HookEvent{asks, goesOn}
}

func TestAWaitThatAStateEndedIsNotReplayed(t *testing.T) {
	now := time.Now().UTC()
	t.Run("webhook", func(t *testing.T) {
		url, got := receiver(t, func(int) int { return 200 })
		file := filepath.Join(t.TempDir(), "queue.json")
		cfg := func(url string) func() protocol.EventWebhookConfig {
			return func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }
		}
		away := newSender("srv", file, cfg("http://127.0.0.1:1/"), quiet, 100, 20*time.Millisecond)
		for _, ev := range answeredByState(now) {
			away.Emit(ev)
		}
		away.Close(0)
		s := newSender("srv", file, cfg(url), quiet, 100, 20*time.Millisecond)
		t.Cleanup(func() { s.Close(0) })
		for counted := 0; counted < 2; {
			ev := next(t, got).ev
			if ev.Backlog == nil {
				t.Fatalf("got %s %s of %s", ev.Type, ev.ID, ev.Time)
			}
			counted += ev.Backlog.Count
		}
	})
	t.Run("reader", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "events.jsonl")
		r, f := openReceiver(t, path, ""), openFollower(t, path)
		for _, ev := range answeredByState(now) {
			b, _ := json.Marshal(ev)
			if code := post(r, string(b), nil); code != 200 {
				t.Fatal(code)
			}
		}
		if ids, backlog := poll(t, f); len(ids) != 0 || backlog == nil || backlog.Count != 2 {
			t.Errorf("got %q and %+v", ids, backlog)
		}
	})
}
