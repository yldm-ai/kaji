//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startAway shows page for a workspace that the app read before its host went away.
func startAway(t *testing.T, page func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	r := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Kaji", Cwd: "/kaji"}})
		s.SelectedWorkspaceID.Set("w")
		s.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "main", Dirty: true, ModifiedCount: 1})
		return page(cx, s)
	}, nsgotest.Size(1200, 1600), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	r.Settle()
	return r, s
}

// TestPressesSayThatNothingIsConnected presses what the panes still show while the app connects to the host again.
func TestPressesSayThatNothingIsConnected(t *testing.T) {
	diffPage := func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneDiff), ui.Toasts{Toaster: app.Toasts}}}
	}
	for _, c := range []struct {
		name  string
		page  func(*core.Scope, *state.AppState) core.Node
		press func(*nsgotest.App)
	}{
		{"stage everything", diffPage, func(r *nsgotest.App) { r.Press("id:diff-stage-all") }},
		{"unstage everything", diffPage, func(r *nsgotest.App) { r.Press("id:diff-unstage-all") }},
		{"stash", gitPage, func(r *nsgotest.App) { r.Press("role:button Stash") }},
		{"ship", gitPage, func(r *nsgotest.App) { r.Press("id:git-ship-btn") }},
		{"create a branch", gitPage, func(r *nsgotest.App) {
			r.Press("id:git-new-branch-btn")
			r.WaitFor("id:git-new-branch-input", 3*time.Second)
			r.Type("id:git-new-branch-input", "feat/login")
			r.Submit("id:git-new-branch-input")
		}},
		{"name a file", explorerPage, func(r *nsgotest.App) {
			r.Press("id:btn-explorer-new-file")
			r.WaitFor("id:explorer-new-file-input", 3*time.Second)
			r.Type("id:explorer-new-file-input", "notes.md")
			r.Submit("id:explorer-new-file-input")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, s := startAway(t, c.page)
			// The Git pane says so where its commits would be.
			why := "text:" + locales.DaemonNotConnected(s.Scope)
			before := len(r.Query(why))
			c.press(r)
			r.Settle()
			if len(r.Query(why)) <= before {
				t.Error("nothing says why nothing happens")
			}
		})
	}
}

// TestARenameWaitsForTheConnection keeps the new name of a file that cannot be renamed for want of a connection.
func TestARenameWaitsForTheConnection(t *testing.T) {
	r, s := startAway(t, explorerPage)
	r.Post(func() { s.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "a.go", Path: "a.go"}}) })
	r.WaitFor("id:explorer-menu-a.go", 3*time.Second)
	r.Press("id:explorer-menu-a.go")
	r.WaitFor("id:explorer-rename-a.go", 3*time.Second)
	r.Press("id:explorer-rename-a.go")
	r.WaitFor("id:explorer-rename-input", 3*time.Second)
	r.Clear("id:explorer-rename-input")
	r.Type("id:explorer-rename-input", "b.go")
	r.Submit("id:explorer-rename-input")
	r.Settle()
	if !r.Exists("text:" + locales.DaemonNotConnected(s.Scope)) {
		t.Error("nothing says why nothing happens")
	}
	if !r.Exists("id:explorer-rename-input") || r.Find("id:explorer-rename-input").Text != "b.go" {
		t.Error("the new name is gone")
	}
}

// TestPanesOpenWithoutAWord opens the panes while there is no connection. The app says that when something is pressed, not when it reads by itself.
func TestPanesOpenWithoutAWord(t *testing.T) {
	for _, pane := range []state.PaneKind{state.PaneTerminal, state.PaneEditor, state.PaneDiff, state.PaneGit, state.PaneBrowser, state.PaneScripts, state.PaneDesign, state.PaneRepository, state.PaneDeploy, state.PaneCanvas, state.PaneSideChat} {
		t.Run(string(pane), func(t *testing.T) {
			var open *core.Signal[bool]
			r, s := startAway(t, func(cx *core.Scope, app *state.AppState) core.Node {
				open = core.NewSignal(cx, true)
				return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
					core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node { return toolPane(cx, app, pane) }},
					ui.Toasts{Toaster: app.Toasts},
				}}
			})
			// A pane may say it in its own place.
			r.Post(func() { open.Set(false) })
			r.Settle()
			if r.Exists("text:" + locales.DaemonNotConnected(s.Scope)) {
				t.Error("opening the pane says that nothing is connected")
			}
		})
	}
}

// TestASaveSaysThatNothingIsConnected presses what writes and reads the open file while its host is away. The edits stay.
func TestASaveSaysThatNothingIsConnected(t *testing.T) {
	r, s := startAway(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneEditor), ui.Toasts{Toaster: app.Toasts}}}
	})
	r.Post(func() {
		s.OpenFiles.Set([]state.OpenFileTab{{Path: "a.txt", Content: "new", Original: "old", Revision: "1", DiskState: state.DiskChanged, DiskRevision: "2"}})
		s.OpenFilePath.Set("a.txt")
		s.OpenFileOriginal.Set("old")
		s.OpenFileContent.Set("new")
	})
	why := "text:" + locales.DaemonNotConnected(s.Scope)
	for _, press := range []string{"id:editor-save", "id:editor-conflict-reload", "id:editor-conflict-overwrite"} {
		r.WaitFor(press, 3*time.Second)
		before := len(r.Query(why))
		r.Press(press)
		r.Settle()
		if len(r.Query(why)) <= before {
			t.Errorf("%s does nothing and says nothing", press)
		}
		r.Advance(10 * time.Second)
	}
	if got := s.OpenFiles.GetUntracked()[0].Content; got != "new" {
		t.Errorf("the edit is now %q", got)
	}
}
