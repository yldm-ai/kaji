//go:build !js

package desktop

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A computer that never answered may have any number of projects, so no page may say that it has none.
func TestPagesOfAnUnreachedComputerDoNotLookEmpty(t *testing.T) {
	var a *state.AppState
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{Client: ADE, App: a}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	view.WaitUntil(20*time.Second, func() bool { return a.ConnStatus.GetUntracked() == "error" })
	for _, nav := range []state.NavSection{state.NavHome, state.NavFleet, state.NavBotHub, state.NavProjects, state.NavAutomations} {
		view.Post(func() { a.ActiveNav.Set(nav) })
		view.Settle()
		if !view.Exists("id:page-unreached") || !view.Exists("id:page-unreached-remedy") {
			t.Errorf("%s does not say that the computer is not connected:\n%s", nav, view.Dump())
		}
		for _, claim := range []string{"No workspaces yet", "No projects yet", "No schedules yet", "Welcome"} {
			if strings.Contains(view.Dump(), claim) {
				t.Errorf("%s says %q of a computer that never answered", nav, claim)
			}
		}
	}
	view.Post(func() {
		a.ActiveNav.Set(state.NavProjects)
		a.Projects.Set([]protocol.Project{{ID: "p1", Name: "Known"}})
	})
	view.Settle()
	if view.Exists("id:page-unreached") {
		t.Error("projects that are known are hidden while the computer is away")
	}
}
