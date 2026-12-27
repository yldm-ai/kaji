//go:build !js && !android

package workspace

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPickButtonShowsOnlyWhatThePageAnswered presses the pick button on a page that answers, one whose script fails, and one that hangs.
func TestPickButtonShowsOnlyWhatThePageAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		answer, fault string
		picked        string
	}{
		"answers": {answer: `"{\"type\":\"kaji-design-pick\",\"tag\":\"button\",\"selector\":\"#pay\",\"url\":\"http://localhost:3000/\"}"`, picked: "#pay"},
		"refuses": {fault: "no script may run here"},
		"hangs":   {},
	} {
		t.Run(name, func(t *testing.T) {
			var s *state.AppState
			var id string
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
				s.Projects.Set([]protocol.Project{{ID: "p", Name: "orders"}})
				s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
				s.SelectedWorkspaceID.Set("w")
				s.ActiveNav.Set(state.NavWorkspace)
				s.ActivePane.Set(state.PaneBrowser)
				id = s.Browser.OpenTab("w", "http://localhost:3000/", true, false).ID
				return BrowserPane(cx, s)
			}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "en", HasWebView: true}))
			app.Settle()
			page := "id:browser-webview-" + id
			app.Press("id:btn-browser-design-mode")
			app.Settle()
			app.AnswerScript(page, `"design-mode-enabled"`, "")
			// Behind a lasting notice every later one waits.
			s.Toasts.Limit = 1
			s.Toasts.Show(ui.ToastContent{Title: "before", Duration: -1})
			app.Press("id:btn-browser-design-pick")
			asked := app.FindMounted(page).WebCommands
			if !slices.ContainsFunc(asked, func(c nsgotest.WebCommand) bool {
				return strings.Contains(c.Value, "__kajiDesignOn=true") && strings.Contains(c.Value, "__kajiDesignCapture()")
			}) {
				t.Fatalf("the page was asked %+v", asked)
			}
			if tc.answer != "" || tc.fault != "" {
				app.AnswerScript(page, tc.answer, tc.fault)
			}
			app.Settle()
			app.Advance(6 * time.Second)
			app.Settle()
			var got string
			if p := s.BrowserPickedElement.GetUntracked(); p != nil {
				got = p.Selector
			}
			if got != tc.picked {
				t.Fatalf("picked %q, want %q", got, tc.picked)
			}
			if said := s.Toasts.Waiting() > 0; said == (tc.picked != "") {
				t.Fatalf("a notice was shown: %v", said)
			}
		})
	}
}
