//go:build !js

package eventhooks

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An old question from the queue of the last run is told as news while its session still waits, is only counted once it does not, and is kept back while nobody knows.
func TestOldQuestionInTheQueueIsCheckedFirst(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-18 * time.Hour)
	for name, last := range map[string]Standing{"open": StandingOpen, "over": StandingOver} {
		t.Run(name, func(t *testing.T) {
			url, got := receiver(t, func(int) int { return 200 })
			file := filepath.Join(t.TempDir(), "queue.json")
			start := func(url string, standing func(protocol.HookEvent) (protocol.HookEvent, Standing)) *Sender {
				return startSender("srv", file, func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }, standing, quiet, 100, 20*time.Millisecond)
			}
			unknown := func(ev protocol.HookEvent) (protocol.HookEvent, Standing) { return ev, StandingUnknown }
			away := start("http://127.0.0.1:1/", unknown)
			away.Emit(wait("asked", protocol.HookSessionQuestion, "s", old, old))
			away.Emit(wait("asked again", protocol.HookSessionQuestion, "s", old.Add(time.Hour), old))
			away.Close(0)

			var known atomic.Bool
			s := start(url, func(ev protocol.HookEvent) (protocol.HookEvent, Standing) {
				if !known.Load() {
					return ev, StandingUnknown
				}
				if ev.ID != "asked again" {
					t.Errorf("asked about %s", ev.ID)
				}
				ev.ID, ev.Time = "news", time.Now().UTC()
				return ev, last
			})
			t.Cleanup(func() { s.Close(0) })
			// It holds up nothing meanwhile.
			s.Emit(wait("fresh", protocol.HookSessionQuestion, "fresh", now, now))
			if ev := next(t, got).ev; ev.ID != "fresh" {
				t.Fatalf("got %s of %s", ev.ID, ev.Time)
			}
			select {
			case r := <-got:
				t.Fatalf("got %s although nobody knows whether it is open", r.ev.ID)
			case <-time.After(2 * standingRetry):
			}
			known.Store(true)
			if last == StandingOpen {
				if ev := next(t, got).ev; ev.ID != "news" || time.Since(ev.Time) > time.Minute || ev.Needs[0].AgeSeconds < int64(18*3600) {
					t.Errorf("got %+v", ev)
				}
			}
			if b := next(t, got).ev.Backlog; b == nil || b.Count != 2 || len(b.Waiting) != 0 {
				t.Errorf("summary %+v", b)
			}
			waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
		})
	}
}
