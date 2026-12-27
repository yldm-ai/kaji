//go:build !js

package desktop

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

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

// On Linux the button says that there is no Kaji Studio yet, and offers no page.
func TestStudioMissingOnLinux(t *testing.T) {
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root{App: state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	view.OpenURL = func(string) bool { return false }
	view.Settle()
	view.Press("id:nav-studio")
	view.WaitFor("id:studio-app-dialog >> text:/Linux/", 5*time.Second)
	if view.Exists("id:studio-app-page") {
		t.Fatal("the dialog offers a page without a file for this system")
	}
	view.Press("id:studio-app-close")
	view.WaitForGone("id:studio-app-dialog", 5*time.Second)
	if want := []string{state.StudioURL}; !slices.Equal(view.OpenedURLs, want) {
		t.Fatalf("opened %v, want %v", view.OpenedURLs, want)
	}
}

func TestStudioMissing(t *testing.T) {
	var installed atomic.Bool
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root{App: state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	view.OpenURL = func(url string) bool { return url != state.StudioURL || installed.Load() }
	view.Settle()
	view.Press("id:nav-studio")
	view.WaitFor("id:studio-app-page", 5*time.Second)
	view.Press("id:studio-app-page")
	view.WaitForGone("id:studio-app-page", 5*time.Second)
	if want := []string{state.StudioURL, state.StudioPage}; !slices.Equal(view.OpenedURLs, want) {
		t.Fatalf("opened %v, want %v", view.OpenedURLs, want)
	}
	// Installed meanwhile, without a restart of Kaji.
	installed.Store(true)
	view.Press("id:nav-studio")
	view.Settle()
	if len(view.OpenedURLs) != 3 || view.OpenedURLs[2] != state.StudioURL || view.Exists("id:studio-app-page") {
		t.Fatalf("the installed Studio did not open: %v", view.OpenedURLs)
	}
}
