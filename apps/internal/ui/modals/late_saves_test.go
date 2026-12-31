//go:build !js

package modals

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestALateSaveClosesOnlyItsOwnDialog closes a dialog whose save the host has not answered yet, opens it on something else, types there, and has the host answer then.
func TestALateSaveClosesOnlyItsOwnDialog(t *testing.T) {
	projects := []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}, {ID: "site", Name: "site", Path: "/site"}}
	project := func(id string) func(*state.AppState) {
		return func(s *state.AppState) { s.Projects.Set(projects); s.EditingProjectID.Set(id) }
	}
	prompt := func(name string) func(*state.AppState) {
		return func(s *state.AppState) {
			s.Prompts.OpenEditor(protocol.SavedPrompt{Name: name, Title: name, Body: "Look at " + name + "."})
		}
	}
	for _, c := range []struct {
		name, kind, reads, dialog, field, save string
		page                                   func(*core.Scope, *state.AppState) core.Node
		first, second                          func(*state.AppState)
	}{
		{"prompt", protocol.MsgPromptUpsertReq, protocol.MsgPromptListReq, "id:prompt-editor-dialog", "id:prompt-editor-body", "id:prompt-editor-save", promptEditorDialog, prompt("deploy"), prompt("review-docs")},
		{"project", protocol.MsgProjectUpdateReq, protocol.MsgDirectoryChangesReq, "id:project-edit-dialog", "id:project-edit-dialog >> label:Name", "id:project-edit-dialog >> role:button Save", projectEditDialog, project("kaji"), project("site")},
	} {
		for _, refusal := range []string{"", "the disk is full"} {
			t.Run(c.name+" "+refusal, func(t *testing.T) {
				answer := make(chan struct{})
				r := fakehost.Start(t, func(h *fakehost.Host) {
					h.Answer(c.kind, func(json.RawMessage) (any, string) {
						<-answer
						return map[string]any{"prompt": map[string]any{"name": "deploy"}}, refusal
					})
				}, c.page)
				r.Post(func() { c.first(r.State) })
				r.WaitFor(c.field, 5*time.Second)
				r.Press(c.save)
				r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) == 1 })
				r.Key("escape")
				r.WaitForGone(c.dialog, 5*time.Second)

				r.Post(func() { c.second(r.State) })
				r.WaitFor(c.field, 5*time.Second)
				r.Type(c.field, " typed since")
				r.Settle()
				typed := r.Find(c.field).Text
				if !strings.Contains(typed, "typed since") {
					t.Fatalf("the field reads %q", typed)
				}
				read := len(r.Host.Got(c.reads))
				close(answer)
				if refusal != "" {
					r.WaitFor("text:/"+refusal+"/", 5*time.Second)
				} else {
					// What was saved is read again once the dialog knows of it.
					r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.reads)) > read })
				}
				r.Settle()
				// A closed dialog is there until it has faded.
				r.Advance(time.Second)
				if refusal != "" && r.Exists(c.dialog+" >> text:/"+refusal+"/") {
					t.Error("the second dialog says why the first was not saved")
				}
				if !r.Exists(c.field) {
					t.Fatal("the answer to the first save closed the second dialog")
				}
				if got := r.Find(c.field).Text; got != typed {
					t.Errorf("the field reads %q, before the answer %q", got, typed)
				}
			})
		}
	}
}

// TestALateRenameLeavesTheNextWorkspaceOpen renames a workspace on a slow host and is at the name of the next one when the answer comes.
func TestALateRenameLeavesTheNextWorkspaceOpen(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgRenameWorkspaceReq, func(json.RawMessage) (any, string) {
			<-answer
			return protocol.Workspace{ID: "a", ProjectID: "kaji", Title: "Refresh tokens", Sequence: 9}, ""
		})
	}, workspaceRenameDialog)
	const field = "id:workspace-rename-input"
	r.Post(func() {
		r.State.Workspaces.Set([]protocol.Workspace{{ID: "a", ProjectID: "kaji", Title: "refresh"}, {ID: "b", ProjectID: "kaji", Title: "login"}})
		r.State.RenameWorkspaceID.Set("a")
	})
	r.WaitFor(field, 5*time.Second)
	r.Clear(field)
	r.Type(field, "Refresh tokens")
	r.Press("id:workspace-rename-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgRenameWorkspaceReq)) == 1 })
	r.Key("escape")
	r.WaitForGone("id:workspace-rename-dialog", 5*time.Second)

	r.Post(func() { r.State.RenameWorkspaceID.Set("b") })
	r.WaitFor(field, 5*time.Second)
	r.Clear(field)
	r.Type(field, "Fix the login")
	close(answer)
	r.WaitUntil(5*time.Second, func() bool { return r.State.Workspaces.GetUntracked()[0].Title == "Refresh tokens" })
	r.Settle()
	// A closed dialog is there until it has faded.
	r.Advance(time.Second)
	if !r.Exists(field) {
		t.Fatal("the answer to the first save closed the second dialog")
	}
	if got := r.Find(field).Text; got != "Fix the login" {
		t.Errorf("the field reads %q", got)
	}
}
