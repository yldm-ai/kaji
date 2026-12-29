//go:build (darwin && !ios) || (linux && !android)

package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startTrashApp is an app on a daemon whose trash belongs to the test, with a workspace that holds a.txt and b.txt.
func startTrashApp(t *testing.T) (app *nsgotest.App, s *AppState, work string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	// The daemon would start the agents installed here, which write to the home folder while it is removed.
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		s.Toasts.Limit = 20
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	work = t.TempDir()
	putFile(t, work, "a.txt", "a")
	putFile(t, work, "b.txt", "b")
	// The app dials an address that refuses, and its next try would drop this client.
	app.WaitUntil(10*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	s.mu.Lock()
	s.reconnectSeq++
	s.client, s.clientHostID = cl, s.ActiveHostID.GetUntracked()
	s.mu.Unlock()
	s.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{Trash: true}})
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: work}})
	s.SelectedWorkspaceID.Set("ws-1")
	app.Settle()
	return app, s, work
}

func (s *AppState) trashForTest(t *testing.T, app *nsgotest.App, work, rel string) {
	t.Helper()
	seq := s.Shell.undoSeq
	s.DeleteEntry(rel, false, func() {}, func(reason string) { t.Errorf("no trash: %s", reason) })
	app.WaitUntil(10*time.Second, func() bool { return s.Shell.undoSeq > seq })
	if _, err := os.Lstat(filepath.Join(work, rel)); !os.IsNotExist(err) {
		t.Fatalf("%s is still there: %v", rel, err)
	}
	app.Settle()
}

func TestUndoOfAnEarlierDeletion(t *testing.T) {
	app, s, work := startTrashApp(t)
	s.trashForTest(t, app, work, "a.txt")
	s.trashForTest(t, app, work, "b.txt")
	app.Press("id:toast-1-action")
	app.WaitUntil(10*time.Second, func() bool { _, err := os.Lstat(filepath.Join(work, "a.txt")); return err == nil })
	if _, err := os.Lstat(filepath.Join(work, "b.txt")); err == nil {
		t.Error("the later deletion was undone too")
	}
}

// Deleting a file closes its tab, and with it what was typed there and not saved. Undo brings back both.
func TestUndoOfADeletionBringsBackWhatWasTyped(t *testing.T) {
	app, s, work := startTrashApp(t)
	s.OpenFiles.Set([]OpenFileTab{{Path: "a.txt", Content: "a and more", Original: "a"}, {Path: "b.txt", Content: "b", Original: "b"}})
	s.OpenFilePath.Set("a.txt")
	s.trashForTest(t, app, work, "a.txt")
	if tabs := s.OpenFiles.GetUntracked(); len(tabs) != 1 || tabs[0].Path != "b.txt" {
		t.Fatalf("tabs after the deletion: %+v", tabs)
	}
	app.Press("id:toast-1-action")
	app.WaitUntil(10*time.Second, func() bool { _, err := os.Lstat(filepath.Join(work, "a.txt")); return err == nil })
	app.WaitUntil(10*time.Second, func() bool { return len(s.OpenFiles.GetUntracked()) == 2 })
	for _, tab := range s.OpenFiles.GetUntracked() {
		if tab.Path == "a.txt" && tab.Content != "a and more" {
			t.Fatalf("the tab holds %q", tab.Content)
		}
	}
}

// Undo pressed in another workspace keeps what was typed for when the user is back.
func TestUndoOfADeletionInAnotherWorkspaceKeepsWhatWasTyped(t *testing.T) {
	app, s, work := startTrashApp(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: work}, {ID: "ws-2", Cwd: t.TempDir()}})
	s.OpenFiles.Set([]OpenFileTab{{Path: "a.txt", Content: "a and more", Original: "a"}, {Path: "b.txt", Content: "b", Original: "b"}})
	s.OpenFilePath.Set("b.txt")
	s.trashForTest(t, app, work, "a.txt")
	s.SelectWorkspace("ws-2")
	app.Settle()
	app.Press("id:toast-1-action")
	app.WaitUntil(10*time.Second, func() bool { _, err := os.Lstat(filepath.Join(work, "a.txt")); return err == nil })
	settleAnswers(app)
	for _, tab := range s.OpenFiles.GetUntracked() {
		t.Fatalf("the other workspace shows %q", tab.Path)
	}
	s.SelectWorkspace("ws-1")
	app.Settle()
	typed := map[string]string{}
	for _, tab := range s.OpenFiles.GetUntracked() {
		typed[tab.Path] = tab.Content
	}
	if len(typed) != 2 || typed["a.txt"] != "a and more" {
		t.Fatalf("back in the workspace its tabs hold %q", typed)
	}
}

// Undo of a deletion that cannot be undone still brings back what was typed.
func TestUndoThatFailsBringsBackWhatWasTyped(t *testing.T) {
	for name, spoil := range map[string]func(*testing.T, *AppState, string){
		"another file took its place": func(t *testing.T, _ *AppState, work string) { putFile(t, work, "a.txt", "new") },
		"no connection": func(_ *testing.T, s *AppState, _ string) {
			s.mu.Lock()
			s.client = nil
			s.mu.Unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			app, s, work := startTrashApp(t)
			s.OpenFiles.Set([]OpenFileTab{{Path: "a.txt", Content: "a and more", Original: "a"}, {Path: "b.txt", Content: "b", Original: "b"}})
			s.OpenFilePath.Set("a.txt")
			s.trashForTest(t, app, work, "a.txt")
			spoil(t, s, work)
			app.Press("id:toast-1-action")
			typed := func() bool {
				for _, tab := range s.OpenFiles.GetUntracked() {
					if tab.Path == "a.txt" {
						return tab.Content == "a and more"
					}
				}
				return false
			}
			app.WaitUntil(10*time.Second, typed)
			settleAnswers(app)
			if data, err := os.ReadFile(filepath.Join(work, "a.txt")); !typed() || err == nil && string(data) == "a" {
				t.Fatalf("typed text is back: %v, the file holds %q", typed(), data)
			}
		})
	}
}
