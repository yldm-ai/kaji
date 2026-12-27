package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAutomationAlerts(t *testing.T) {
	at := func(hour int) time.Time { return time.Date(2026, 12, 27, hour, 0, 0, 0, time.UTC) }
	ended := func(hour int) *time.Time { v := at(hour); return &v }
	got := AutomationAlerts([]protocol.Schedule{
		{ID: "quiet", Name: "Quiet"},
		{ID: "gone", Trouble: &protocol.ScheduleTrouble{RunID: "run-1", Status: protocol.ScheduleRunFailed, Error: "the folder is gone", At: at(3)}},
	}, []protocol.WorkflowRun{
		{ID: "wfrun-4", WorkflowID: "nightly", Name: "Nightly", Status: "failed", Error: "later", StartedAt: at(4), FinishedAt: ended(5), Unseen: true},
		{ID: "wfrun-3", WorkflowID: "nightly", Name: "Nightly", Status: "failed", Error: "earlier", StartedAt: at(2), FinishedAt: ended(2), Unseen: true},
		{ID: "wfrun-2", WorkflowID: "release", Name: "Release", Status: "waiting_gate", StartedAt: at(1), PendingGate: &protocol.WorkflowGateState{Prompt: "Ship it?"}},
		{ID: "wfrun-1", WorkflowID: "old", Name: "Old", Status: "failed", StartedAt: at(0), FinishedAt: ended(0)},
	})
	want := []struct {
		key, name, text string
		kind            AttentionKind
		at              time.Time
	}{
		{"workflow:release:wfrun-2", "Release", "Ship it?", AttentionPermission, at(1)},
		{"workflow:nightly", "Nightly", "later", AttentionFailed, at(5)},
		{"schedule:gone", "gone", "the folder is gone", AttentionFailed, at(3)},
	}
	if len(got) != len(want) {
		t.Fatalf("alerts = %+v", got)
	}
	for i, w := range want {
		if a := got[i]; a.Key() != w.key || a.Name != w.name || a.Text != w.text || a.Kind != w.kind || !a.At.Equal(w.at) {
			t.Errorf("alert %d = %+v, want %+v", i, a, w)
		}
	}
}
