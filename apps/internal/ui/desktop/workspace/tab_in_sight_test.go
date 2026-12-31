//go:build !js && !android

package workspace

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// inStrip reports whether the view is inside the viewport of the strip it scrolls in.
func inStrip(app *nsgotest.App, id string) bool {
	tab := app.Find("id:" + id)
	at := tab.WindowFrame()
	for p := tab.Parent; p != nil; p = p.Parent {
		if p.Kind == nsgotest.KindScroll {
			strip := p.WindowFrame()
			return at.Origin.X >= strip.Origin.X && at.Origin.X+at.Size.Width <= strip.Origin.X+strip.Size.Width
		}
	}
	return false
}

// TestTheShownFileHasItsTabInSight opens more files than the editor's strip has room for: each one that is shown has its tab there, also in a narrower pane.
func TestTheShownFileHasItsTabInSight(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Workspace", Cwd: "/work"}})
		s.SelectedWorkspaceID.Set("w")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, s, state.PaneEditor)}}
	}, nsgotest.Size(700, 500), nsgotest.Idiom(core.IdiomDesktop))
	var files []state.OpenFileTab
	for i := range 9 {
		files = append(files, state.OpenFileTab{Path: fmt.Sprintf("/work/chapter-%d.go", i), Content: "package x"})
	}
	show := func(open int, path string) {
		t.Helper()
		app.Post(func() {
			s.OpenFiles.Set(files[:open])
			s.OpenFilePath.Set(path)
		})
		app.Settle()
		if tab := "editor-tab-" + filepath.Base(path); !inStrip(app, tab) {
			t.Errorf("%s is open and %s is out of sight", path, tab)
		}
	}
	show(1, files[0].Path)
	show(6, files[5].Path)
	show(9, files[8].Path)
	show(9, files[0].Path)
	show(9, files[4].Path)
	app.Resize(560, 500)
	app.Settle()
	show(9, files[4].Path)
}
