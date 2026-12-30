package focus

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

func TestWorkspaceQueryFollowsHost(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	defer cx.Dispose()
	app := &state.AppState{ActiveHostID: core.NewSignal(cx, "local")}
	first, second := WorkspaceQuery(cx, app), WorkspaceQuery(cx, app)
	first.Set("payments")
	if second.Get() != "" || first.Get() != "payments" {
		t.Fatal("workspace search leaked into another picker")
	}
	app.ActiveHostID.Set("remote")
	if first.Get() != "" {
		t.Fatal("a local workspace search hid workspaces on a new host")
	}
}
