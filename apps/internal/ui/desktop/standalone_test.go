//go:build !js

package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/studioapp"
)

func TestStandaloneConsole(t *testing.T) {
	var a *state.AppState
	launched := 0
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, LaunchStudio: true})
		return Root{Client: ADE, App: a}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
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

func TestToolLeavesForDestination(t *testing.T) {
	var a *state.AppState
	var surface Surface
	client := ADE
	client.Layout = func(cx *core.Scope, app *state.AppState) Surface {
		surface = standalone(cx, app)
		return surface
	}
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{Client: client, App: a}
	}, nsgotest.Size(940, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	const wait = 5 * time.Second
	view.WaitFor("id:workbench-views", wait)
	view.Press("id:workbench-views")
	view.WaitFor("id:tool-open-review", wait)
	view.Press("id:tool-open-review")
	view.WaitFor("id:tool-page-review", wait)
	view.Post(func() {
		a.ActiveNav.Set(state.NavProjects)
		surface.Reveal()
	})
	view.WaitFor("id:ade-console", wait)
	var nav state.NavSection
	view.Post(func() { nav = a.ActiveNav.GetUntracked() })
	view.Settle()
	if nav != state.NavProjects || view.Exists("id:tool-page-review") {
		t.Fatalf("external navigation left the tool open or changed destination %q", nav)
	}
}

func TestGetKajiStudio(t *testing.T) {
	var a *state.AppState
	var installed atomic.Bool
	installer := filepath.Join(t.TempDir(), "Kaji Studio.dmg")
	if err := os.WriteFile(installer, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	home, tries := t.TempDir(), 0
	view := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", LocalHomeDir: home, SkipFirstRun: true})
		a.StudioApp.Download = func(_ context.Context, _ string, progress func(loaded, total int64)) (string, error) {
			if tries++; tries == 1 {
				return "", errors.New("no network")
			}
			progress(1<<20, 1<<20)
			return installer, nil
		}
		return Root{Client: ADE, App: a}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	view.OpenURL = func(string) bool { return installed.Load() }
	view.Settle()
	view.Press("id:nav-studio")
	view.WaitFor("id:studio-app-get", 5*time.Second)
	view.Press("id:studio-app-get")
	view.WaitFor("id:studio-app-page", 5*time.Second)
	if len(view.OpenedFiles) != 0 {
		t.Fatalf("opened %v after a failed download", view.OpenedFiles)
	}
	view.Press("id:studio-app-get")
	view.WaitFor("id:studio-app-open", 5*time.Second)
	if len(view.OpenedFiles) != 1 || view.OpenedFiles[0].Path != installer {
		t.Fatalf("opened %v", view.OpenedFiles)
	}
	view.Press("id:studio-app-open")
	view.Settle()
	if !view.Exists("id:studio-app-open") {
		t.Fatal("the dialog went away before Kaji Studio was installed")
	}
	installed.Store(true)
	view.Press("id:studio-app-open")
	view.WaitForGone("id:studio-app-dialog", 5*time.Second)
	view.Press("id:nav-studio")
	view.Settle()
	if view.Exists("id:studio-app-dialog") || view.OpenedURLs[len(view.OpenedURLs)-1] != studioapp.URL {
		t.Fatalf("the installed Studio did not open: %v", view.OpenedURLs)
	}
}
