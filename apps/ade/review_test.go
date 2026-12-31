//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFocusedReview(t *testing.T) {
	a := focused.Start(t, desktop.ADE, "review", false)

	if err := os.WriteFile(filepath.Join(a.Workspace.Cwd, "README.md"), []byte("# Payments\n\nVerify the build before release.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Workspace.Cwd, "VERSION"), []byte("1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	checkNote(t, a, false)
}

func TestLiveReviewChange(t *testing.T) {
	a := focused.Live(t, desktop.ADE, "review")
	a.StartTask(t, "Document supported versions", "In README.md append one line containing exactly: Supported versions: 4 and 5. Only edit this file. Do not commit. Reply with Versions updated after editing.")
	a.WaitForReply(t, "Versions updated")
	data, err := os.ReadFile(filepath.Join(a.Workspace.Cwd, "README.md"))
	if err != nil || !strings.Contains(string(data), "Supported versions: 4 and 5.") {
		t.Fatal("the requested change is absent")
	}
	checkNote(t, a, true)
}

func checkNote(t *testing.T, a *focused.Team, live bool) {
	t.Helper()
	const wait = 30 * time.Second
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	a.Type("id:focus-search", "payments")
	a.Press("id:focus-workspace-" + a.Workspace.ID)
	a.WaitFor("id:diff-file-README.md >> id:diff-viewer", wait)
	a.Key("c")
	a.WaitFor("id:diff-comment-input", wait)
	a.Type("id:diff-comment-input", "Add the supported versions here.")
	a.Press("id:diff-comment-save")
	a.WaitUntil(wait, func() bool {
		reply, err := a.Client.ListReviewNotes(t.Context(), a.Workspace.ID)
		return err == nil && len(reply.Notes) == 1 && reply.Notes[0].File == "README.md"
	})
	if !live {
		a.WaitForGone("id:diff-comment-input", wait)
		a.Settle()
		a.Screenshot("changes")
		a.Press("id:diff-path-picker")
		a.Type("label:Search", "vers")
		a.Press("id:diff-path-VERSION")
		a.WaitForGone("id:diff-path-VERSION", wait)
		a.Settle()
		a.Key("c")
		a.WaitFor("id:diff-comment-input", wait)
		a.Type("id:diff-comment-input", "Confirm the version.")
		a.Press("id:diff-comment-save")
		a.WaitUntil(wait, func() bool {
			reply, err := a.Client.ListReviewNotes(t.Context(), a.Workspace.ID)
			if err != nil {
				return false
			}
			for _, note := range reply.Notes {
				if note.Body == "Confirm the version." {
					return note.File == "VERSION"
				}
			}
			return false
		})
	}
	a.WaitFor("id:review-pulls", wait)
	a.Press("id:review-pulls")
	a.WaitFor("id:screen-pull-requests", wait)
	if !live {
		a.Screenshot("review")
	}
	a.Press("id:review-local")
	a.WaitFor("id:review-choose", wait)
	a.WaitFor("id:review-choose >> text:payments", wait)
	a.Press("id:review-choose")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	if !live {
		a.Settle()
		a.Screenshot("review-return")
	}
	if a.Find("id:focus-search").Text != "payments" {
		t.Fatal("review lost the workspace filter")
	}
}
