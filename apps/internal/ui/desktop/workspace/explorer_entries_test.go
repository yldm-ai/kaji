//go:build !js

package workspace

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/explorer"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func explorerPage(_ *core.Scope, app *state.AppState) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{explorer.View{App: app, FullWidth: true}, ui.Toasts{Toaster: app.Toasts}}}
}

// afterAnswers returns once the answers the host gave before this call have been dealt with.
func (s liveScene) afterAnswers(t *testing.T) {
	t.Helper()
	// Whether the host refuses this request makes no difference here.
	_, _ = s.state.Client().ListFiles(t.Context(), "/other", "")
	s.Settle()
}

// TestNewEntryKeepsToItsWorkspace names a file for one workspace, has the host refuse the name, and chooses the other workspace before and after the host makes the file.
func TestNewEntryKeepsToItsWorkspace(t *testing.T) {
	s, host := startTwoWorkspaces(t, explorerPage)
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	name := func() {
		t.Helper()
		s.Press("id:btn-explorer-new-file")
		s.WaitFor("id:explorer-new-file-input", 3*time.Second)
		s.Type("id:explorer-new-file-input", "notes.md")
	}
	name()
	s.selectWorkspace("x")
	if s.Exists("id:explorer-new-file-input") {
		t.Error("the file being named for the first project is about to be made in the second")
		s.Press("id:explorer-create-bar >> label:Cancel")
	}

	s.selectWorkspace("w")
	name()
	s.state.Toasts.DismissAll()
	// The same reason told again takes the place of a toast that is still leaving.
	s.Advance(time.Second)
	s.Settle()
	before := len(s.Query("text:refused"))
	s.Submit("id:explorer-new-file-input")
	s.WaitUntil(3*time.Second, func() bool { return len(s.Query("text:refused")) > before })
	if !s.Exists("id:explorer-new-file-input") {
		t.Error("the name the host refused is gone")
		name()
	}

	host.hold(protocol.MsgFileEntryCreateReq)
	s.Submit("id:explorer-new-file-input")
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgFileEntryCreateReq) == 2 })
	s.selectWorkspace("x")
	s.state.OpenFiles.Set([]state.OpenFileTab{{Path: "a.go"}, {Path: "notes.md"}})
	s.state.OpenFilePath.Set("a.go")
	host.release(protocol.MsgFileEntryCreateReq, 0, protocol.FileEntryMutationResponse{Path: "notes.md"})
	s.afterAnswers(t)
	if at := s.state.OpenFilePath.GetUntracked(); at != "a.go" {
		t.Errorf("the other workspace turned to %s", at)
	}
}

// TestDeleteAsksOnlyInItsWorkspace leaves the question about deleting a file of one workspace open and chooses another, which has a file of the same path.
func TestDeleteAsksOnlyInItsWorkspace(t *testing.T) {
	s, host := startTwoWorkspaces(t, explorerPage)
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	s.state.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	s.WaitFor("id:explorer-menu-a.go", 3*time.Second)
	s.Press("id:explorer-menu-a.go")
	s.Press("text:Delete")
	s.WaitFor("id:explorer-delete-confirm-run", 3*time.Second)
	s.selectWorkspace("x")
	s.Advance(time.Second)
	if s.Exists("id:explorer-delete-confirm-run") {
		s.Press("id:explorer-delete-confirm-run")
		s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgFileDeleteReq) == 1 })
		t.Fatal("the question about a file of the first workspace deletes the file of the second")
	}
}

// TestFolderInPlaceOfAFile has a session replace a file by a folder of the same name.
func TestFolderInPlaceOfAFile(t *testing.T) {
	s, host := startLive(t, explorerPage)
	list := func(entries ...protocol.FileEntry) {
		host.answer(protocol.MsgFileListReq, func(req json.RawMessage) any {
			if strings.Contains(string(req), `"path":"config"`) {
				return []protocol.FileEntry{{Name: "a.yaml", Path: "config/a.yaml"}}
			}
			return entries
		})
		s.state.WorkspaceFiles.Set(entries)
		s.afterAnswers(t)
	}
	list(protocol.FileEntry{Name: "config", Path: "config"})
	s.WaitFor("id:explorer-file-config", 3*time.Second)
	list(protocol.FileEntry{Name: "config", Path: "config", IsDir: true}, protocol.FileEntry{Name: "go.mod", Path: "go.mod"})
	// The new listing is on screen with its other entry. Until then the row still is the file.
	s.WaitFor("id:explorer-file-go.mod", 5*time.Second)
	s.Press("id:explorer-file-config")
	s.afterAnswers(t)
	if at := s.state.OpenFilePath.GetUntracked(); at != "" {
		t.Errorf("the folder %s is opened as a file", at)
	}
	s.WaitFor("id:explorer-file-a.yaml", 5*time.Second)
}
