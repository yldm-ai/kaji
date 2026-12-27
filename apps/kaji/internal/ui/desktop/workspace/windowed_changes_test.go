//go:build !js

package workspace

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A stack that leaves out the diffs away from its viewport still goes through every change by key, one press each, also past a built diff far below.
func TestWindowedStackReachesEveryChangeByKey(t *testing.T) {
	const n = 40
	files := make([]protocol.CheckoutDiffFile, n)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/file_%03d.go", i), Status: "modified", Additions: 1, OldContent: "package a\n", NewContent: "package a\n// changed\n"}
	}
	// These have nothing to show, so the next change is far outside of what is built.
	for i := 10; i < 35; i++ {
		files[i].Deferred, files[i].OldContent, files[i].NewContent, files[i].OldBlob, files[i].NewBlob = true, "", "", "a", "b"
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 500), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() { st.DiffFiles.Set(files) })
	app.Settle()
	if len(app.QueryMounted("id:diff-file-"+files[n-2].Path+" >> id:diff-viewer")) > 0 {
		t.Fatal("a diff far below is built")
	}
	press := func(key string, want int) {
		t.Helper()
		app.Post(func() { st.DiffReview.RunKey(key) })
		app.Settle()
		if got := st.SelectedDiffPath.GetUntracked(); got != files[want].Path {
			t.Fatalf("%s went to %q, want %q", key, got, files[want].Path)
		}
	}
	for i := range files {
		if i == 35 {
			// The chosen file's diff is built wherever the stack is, and the key does not pass over the ones before it.
			app.Post(func() { st.SelectedDiffPath.Set(files[n-1].Path) })
			app.Settle()
		}
		if i < 10 || i >= 35 {
			press("review.hunk.next", i)
		}
		// The stack cannot scroll its last files to the top, so the way down ends here.
		if i == 35 {
			break
		}
	}
	for i := 9; i >= 0; i-- {
		press("review.hunk.prev", i)
	}
}
