//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// OwnEditor opens the workspace in an app that Kaji does not know: a file that is no app is refused, and a chosen one starts with the folder, stays in the menu and has the key.
func OwnEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the app of this test is a shell script")
	}
	app, _, _ := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	dir := t.TempDir()
	notes, tool, opened := filepath.Join(dir, "notes.txt"), filepath.Join(dir, "Slate"), filepath.Join(dir, "opened")
	if err := os.WriteFile(notes, []byte("no app"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf %s \"$1\" > '"+opened+".part' && mv '"+opened+".part' '"+opened+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	menu := func() {
		app.Press("id:ws-header-more")
		app.WaitFor("id:btn-open-external-editor", 3*time.Second)
		app.Press("id:btn-open-external-editor")
		app.WaitFor("id:open-external-editor-choose", 3*time.Second)
	}
	opens := func(where string) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool { _, err := os.Stat(opened); return err == nil })
		folder, err := os.ReadFile(opened)
		if info, statErr := os.Stat(string(folder)); err != nil || statErr != nil || !info.IsDir() {
			t.Fatalf("%s started the app with %q: %v", where, folder, statErr)
		}
		if err := os.Remove(opened); err != nil {
			t.Fatal(err)
		}
	}

	menu()
	if app.Exists("id:open-external-editor-own") {
		t.Fatal("an app is in the menu that nobody added")
	}
	app.Settle()
	app.Screenshot("own-editor/01-menu")
	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Name: "notes.txt", Path: notes}} }
	app.Press("id:open-external-editor-choose")
	app.WaitFor("text:notes.txt is not an app that can be opened.", 5*time.Second)

	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Name: "Slate", Path: tool}} }
	menu()
	app.Press("id:open-external-editor-choose")
	opens("the choice")
	menu()
	app.WaitFor("id:open-external-editor-own >> text:Open in Slate", 3*time.Second)
	app.Settle()
	app.Screenshot("own-editor/02-chosen")
	app.Press("id:open-external-editor-own")
	opens("the menu")
	app.Key("mod+shift+o")
	opens("the key")
}
