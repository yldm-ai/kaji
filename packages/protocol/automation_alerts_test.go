package protocol

import (
	"testing"
	"time"
)

func TestAutomationAlerts(t *testing.T) {
	at := func(hour int) time.Time { return time.Date(2026, 12, 27, hour, 0, 0, 0, time.UTC) }
	ended := func(hour int) *time.Time { v := at(hour); return &v }
	got := AutomationAlerts([]Schedule{
		{ID: "quiet", Name: "Quiet"},
		{ID: "gone", Trouble: &ScheduleTrouble{RunID: "run-1", Status: ScheduleRunFailed, Error: "the folder is gone", At: at(3)}},
	}, []WorkflowRun{
		{ID: "wfrun-4", WorkflowID: "nightly", Name: "Nightly", Status: "failed", Error: "later", StartedAt: at(4), FinishedAt: ended(5), Unseen: true},
		{ID: "wfrun-3", WorkflowID: "nightly", Name: "Nightly", Status: "failed", Error: "earlier", StartedAt: at(2), FinishedAt: ended(2), Unseen: true},
		{ID: "wfrun-2", WorkflowID: "release", Name: "Release", Status: "waiting_gate", StartedAt: at(1), PendingGate: &WorkflowGateState{Prompt: "Ship it?"}},
		{ID: "wfrun-1", WorkflowID: "old", Name: "Old", Status: "failed", StartedAt: at(0), FinishedAt: ended(0)},
	}, []Bot{
		{ID: "bot-1", Name: "Idle"},
		{ID: "bot-2", Name: "Helper", Held: BotHeldEvents{ConnectorID: "conn-1", Source: "GitHub acme/site", At: at(4)}},
	})
	want := []struct {
		id, run, name, text string
		reason              string
		at                  time.Time
	}{
		{"release", "wfrun-2", "Release", "Ship it?", AttentionPermission, at(1)},
		{"nightly", "wfrun-4", "Nightly", "later", AttentionError, at(5)},
		{"bot-2", "conn-1", "Helper", "GitHub acme/site", AttentionError, at(4)},
		{"gone", "run-1", "gone", "the folder is gone", AttentionError, at(3)},
	}
	if len(got) != len(want) {
		t.Fatalf("alerts = %+v", got)
	}
	for i, w := range want {
		if a := got[i]; a.ID != w.id || a.RunID != w.run || a.Name != w.name || a.Text != w.text || a.Reason != w.reason || !a.At.Equal(w.at) {
			t.Errorf("alert %d = %+v, want %+v", i, a, w)
		}
	}
}
