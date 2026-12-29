//go:build !js && !android

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnEmptyTabHasANameInTheLanguageOfTheApp puts a tab without an address beside one with a page, in Japanese.
func TestAnEmptyTabHasANameInTheLanguageOfTheApp(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, DaemonURL: "ws://127.0.0.1:1/ws"})
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "orders"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Orders", Cwd: "/work", CreatedAt: cx.WallTime()}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneBrowser)
		s.Browser.OpenTab("w", "http://127.0.0.1:1/", true, false)
		s.Browser.OpenTab("w", "", false, false)
		return BrowserPane(cx, s)
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Locale: "ja", HasWebView: true}))
	app.Settle()
	app.Screenshot("words/tab")
	app.Find("id:browser-tab-2 >> text:新しいタブ")
}
