//go:build !js

package desktop

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestStandaloneConsole(t *testing.T) {
	var a *state.AppState
	launched := 0
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, LaunchStudio: true})
		return Root{App: a}
	}, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
	view.Settle()
	var nav state.NavSection
	readNav := func() { nav = a.ActiveNav.GetUntracked() }
	view.Post(readNav)
	view.Settle()
	if !view.Exists("id:ade-console") || !view.Exists("id:nav-studio") || view.Exists("id:campus-desk") || nav != state.NavHome {
		t.Fatalf("standalone console=%t launch=%t desk=%t nav=%q", view.Exists("id:ade-console"), view.Exists("id:nav-studio"), view.Exists("id:campus-desk"), nav)
	}
	view.Post(func() {
		if a.Shell.LaunchStudio != nil {
			a.Shell.LaunchStudio = func() { launched++ }
		}
		a.ActiveNav.Set(state.NavProjects)
	})
	view.Settle()
	view.Press("id:nav-studio")
	view.Post(readNav)
	view.Settle()
	if launched != 1 || nav != state.NavProjects {
		t.Fatalf("Studio launched %d times, console at %q", launched, nav)
	}
}
