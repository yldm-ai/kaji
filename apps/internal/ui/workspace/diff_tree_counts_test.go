package workspace

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The row of a file that is staged in part counts both of its changes, also when only the unstaged one goes on.
func TestTheTreeCountsStagedAndUnstagedLines(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "pkg/a.go", Status: "added", Staged: true, Additions: 20, NewContent: "a\n"},
		{Path: "pkg/b.go", Status: "modified", Additions: 100, OldContent: "b\n", NewContent: "c\n"},
		{Path: "pkg/a.go", Status: "modified", Additions: 3, OldContent: "a\n", NewContent: "d\n"},
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.DiffFiles.Set(files)
		return DiffFilesView(cx, s, s.DiffFiles.Get, nil, DiffNoteHooks{}, DiffStackHooks{
			Nav:      &DiffNav{Stack: &core.Ref{}, Hunks: map[*DiffFileHunks]bool{}},
			Scrolled: core.NewSignal(cx, false),
			Top:      &core.Ref{},
		})
	}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:diff-file-tree >> text:+23", 3*time.Second)
	app.WaitFor("id:diff-file-tree >> text:+123", 3*time.Second)

	files = slices.Clone(files)
	files[2].Additions, files[2].NewContent = 9, "e\n"
	app.Post(func() { s.DiffFiles.Set(files) })
	app.WaitFor("id:diff-file-tree >> text:+29", 3*time.Second)
	app.WaitFor("id:diff-file-tree >> text:+129", 3*time.Second)
}
