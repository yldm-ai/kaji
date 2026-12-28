package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMergeAutomationAlerts(t *testing.T) {
	alert := func(id, reason string, hour int) protocol.AutomationAlert {
		return protocol.AutomationAlert{Automation: protocol.AutomationWorkflow, ID: id, RunID: "run", Reason: reason, At: time.Date(2026, 12, 27, hour, 0, 0, 0, time.UTC)}
	}
	got := mergeAutomationAlerts([]protocol.AutomationAlert{alert("nightly", protocol.AttentionError, 4)}, []RemoteHost{
		{ID: "attic", Status: RemoteOffline, Alerts: []protocol.AutomationAlert{alert("nightly", protocol.AttentionError, 5)}},
		{ID: "build", Alerts: []protocol.AutomationAlert{alert("release", protocol.AttentionPermission, 1), alert("nightly", protocol.AttentionError, 3)}},
		{ID: "quiet"},
	})
	var keys []string
	for _, a := range got {
		keys = append(keys, a.Key())
		if a.Offline != (a.HostID == "attic") {
			t.Errorf("%s offline = %v", a.Key(), a.Offline)
		}
	}
	if want := []string{"build:workflow:release:run", "attic:workflow:nightly", "workflow:nightly", "build:workflow:nightly"}; !slices.Equal(keys, want) {
		t.Fatalf("alerts = %v, want %v", keys, want)
	}
	// Only an approval has to be answered.
	for i, want := range []bool{false, true} {
		if got[i].CanDismiss() != want {
			t.Errorf("%s can be dismissed: %v", keys[i], !want)
		}
	}
	if a := automationAlertOn("", false, protocol.AutomationAlert{Automation: protocol.AutomationEvents, Reason: protocol.AttentionError}); a.Kind != AttentionQuestion || !a.CanDismiss() {
		t.Errorf("events without a project = %+v", a)
	}
}
