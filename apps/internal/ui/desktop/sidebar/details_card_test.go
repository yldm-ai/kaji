package sidebar

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheCardIsNamedLikeItsRow points at a task in the project's own folder, whose workspace is only called after its branch, and at one with a title of its own.
func TestTheCardIsNamedLikeItsRow(t *testing.T) {
	for _, c := range []struct{ workspace, want string }{{"main", "Fix the login"}, {"Login", "Login"}} {
		ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			return detailsContent(cx, app,
				func() protocol.Workspace {
					return protocol.Workspace{ID: "w", Title: c.workspace, Branch: "main", Cwd: "/kaji"}
				},
				func() state.AttentionKind { return state.AttentionReady },
				func() sidebar.WsSessionSummary { return sidebar.WsSessionSummary{} },
				func() *protocol.SessionSnapshot { return &protocol.SessionSnapshot{Title: "Fix the login"} })
		})
		if got := ui.Find("id:ws-card-title").Text; got != c.want {
			t.Errorf("the card of the workspace %q is called %q, want %q", c.workspace, got, c.want)
		}
	}
}
