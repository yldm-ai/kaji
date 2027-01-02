//go:build !js

package schedule_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent that a Kaji's webhook wakes was busy for a day: its next run has the new question, and one more run has all of yesterday as a summary. None of the events is refused, and those of another sender still get a run each.
func TestEventsOfAKajiAreNotReplayedToASchedule(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sessions, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := schedule.NewRunner(st, sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.SetKajiEvents(eventhooks.Next)
	allow := func(runs int) {
		r.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: runs} })
	}
	allow(1)
	create := func(prompt string) protocol.Schedule {
		t.Helper()
		sc, err := r.Create(protocol.Schedule{Name: prompt, Prompt: prompt, Provider: "demo", Cwd: t.TempDir(), Webhook: &protocol.ScheduleWebhookTrigger{}})
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	busy, manager, other := create("hang forever"), create("Look at {{payload.summary}}"), create("other {{payload.n}}")
	if _, err := r.RunOnce(busy.ID); err != nil {
		t.Fatal(err)
	}
	send := func(scheduleID, id, typ string, body any) {
		t.Helper()
		b, _ := json.Marshal(body)
		res, err := r.TriggerWebhook(scheduleID, protocol.ScheduleRunTrigger{Source: protocol.ScheduleTriggerWebhook, Event: typ, DeliveryID: id, ReceivedAt: time.Now().UTC()}, b)
		if err != nil || res != protocol.WebhookResultQueued {
			t.Fatalf("%s: %q %v", id, res, err)
		}
	}
	event := func(id, typ, sessionID string, at time.Time) {
		t.Helper()
		ev := protocol.HookEvent{ID: id, Type: typ, Time: at, ServerID: "b", Stream: "s", Summary: "event " + id, Session: &protocol.HookSession{ID: sessionID}}
		if typ == protocol.HookSessionStuck { // The demo agent would ask something itself at the word question.
			ev.NeedsInputSince = &at
			ev.Needs = []protocol.ControlNeed{{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Text: "Which color?", Since: at}}}
		}
		send(manager.ID, id, typ, ev)
	}
	now := time.Now().UTC()
	old := now.Add(-27 * time.Hour)
	for i := range 20 {
		event(fmt.Sprint("old", i), protocol.HookSessionFailed, fmt.Sprint("failed", i), old)
	}
	event("open", protocol.HookSessionStuck, "se-open", old)
	for i := range 2 {
		send(other.ID, fmt.Sprint("other", i), "alert", map[string]any{"n": i, "time": old})
	}
	event("fresh", protocol.HookSessionStuck, "se-fresh", now)
	// Only now: an earlier event whose run is still on its way to a slot would start with the old ones.
	allow(3)
	r.LimitsChanged()
	settled := func(id string, n int) []protocol.ScheduleRun {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			runs, err := r.Logs(id, 50)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) >= n && !slices.ContainsFunc(runs, func(r protocol.ScheduleRun) bool { return r.Status == protocol.ScheduleRunRunning }) {
				slices.Reverse(runs)
				return runs
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d runs: %+v", len(runs), runs)
			}
		}
	}
	settled(other.ID, 2)
	runs := settled(manager.ID, 2)
	if waiting, err := st.CountScheduleTriggers(); err != nil || waiting != 0 || len(runs) != 2 {
		t.Fatalf("%d runs, and %d events still wait: %v", len(runs), waiting, err)
	}
	if got := runs[0].Trigger; got.DeliveryID != "fresh" || got.KajiEvent != nil {
		t.Errorf("first run %+v", got)
	}
	if got := runs[1].Trigger; got.Event != protocol.HookEventsBacklog {
		t.Errorf("second run %+v", got)
	}
	rows, _, _, err := st.FetchTimeline(runs[1].SessionID, 0, 1, false)
	if err != nil || len(rows) == 0 || !strings.Contains(rows[0].Item.Text, "21 events") || !strings.Contains(rows[0].Item.Text, "se-open") || !strings.Contains(rows[0].Item.Text, "Which color?") {
		t.Errorf("prompt of the summary: %v %+v", err, rows)
	}
}
