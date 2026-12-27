//go:build !js

package shell

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	ade "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
)

func TestStudioEmbedsConsole(t *testing.T) {
	view, app := startShell(t, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
	if view.Exists("id:campus-desk") || view.Exists("id:ade-console") {
		t.Fatal("Studio started at a desk")
	}
	view.Post(func() { app.ActiveNav.Set(state.NavProjects) })
	view.Settle()
	if !view.Exists("id:campus-desk") || !view.Exists("id:journal-destination") || view.Exists("id:ade-console") {
		t.Fatal("Studio did not mount its embedded console")
	}
	view.Press("id:campus-explore")
	view.Settle()
	if view.Exists("id:campus-desk") {
		t.Fatal("Studio did not return to the world")
	}
	view.Post(func() { app.OpenStudio() })
	view.Settle()
	var nav state.NavSection
	view.Post(func() { nav = app.ActiveNav.GetUntracked() })
	view.Settle()
	if nav != state.NavStudio {
		t.Fatalf("the office opened at %q", nav)
	}
}

func TestProductViews(t *testing.T) {
	for _, name := range []string{"studio", "desktop"} {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				opts := state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, StudioApp: name == "studio"}
				if opts.StudioApp {
					return RootWithOptions(cx, opts)
				}
				return ade.RootWithOptions(cx, opts)
			}, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
			app.Settle()
			app.Screenshot(name)
		})
	}
}
