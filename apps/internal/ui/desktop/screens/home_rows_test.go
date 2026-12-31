//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tasks that run in the project's own folder all have its branch as their workspace's name, so Home names them by their session, as the sidebar does.
func TestHomeNamesATaskOnTheBranchByItsSession(t *testing.T) {
	rows := []state.HomeRow{
		{Key: "branch", Workspace: protocol.Workspace{ID: "branch", Title: "main", Branch: "main", Cwd: "/shop"}, Session: protocol.SessionSnapshot{ID: "a", Title: "Fix the checkout"}},
		{Key: "named", Workspace: protocol.Workspace{ID: "named", Title: "Payments", Branch: "main", Cwd: "/shop"}, Session: protocol.SessionSnapshot{ID: "b", Title: "Look at the logs"}},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		no := func(string) bool { return false }
		var nodes []core.Node
		for _, r := range rows {
			nodes = append(nodes, homeRow(cx, s, func() state.HomeRow { return r }, func() map[string]string { return nil }, no, no))
		}
		return core.View{Children: nodes}
	}, nsgotest.Size(900, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	for id, want := range map[string]string{"branch": "Fix the checkout", "named": "Payments"} {
		if !app.Exists("id:home-row-" + id + " >> text:\"" + want + "\"") {
			t.Errorf("row %s does not say %q", id, want)
		}
	}
}
