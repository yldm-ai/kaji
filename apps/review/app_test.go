//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/review/internal/shell"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedReview(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	const wait = 15 * time.Second
	if err := os.WriteFile(filepath.Join(a.Workspace.Cwd, "README.md"), []byte("# Payments\n\nVerify the build before release.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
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
	a.Screenshot("changes")
	a.WaitFor("id:review-pulls", wait)
	a.Press("id:review-pulls")
	a.WaitFor("id:screen-pull-requests", wait)
	a.Screenshot("review")
	a.Press("id:review-local")
	a.WaitFor("id:review-choose", wait)
	a.Press("id:review-choose")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
}
