package workspace

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file with tens of thousands of new lines shows at once, with only the lines that fit the pane, and the pane scrolls through all of it to the file under it.
func TestAVeryLongFileShowsAtOnce(t *testing.T) {
	const lines = 50_000
	var content, patch strings.Builder
	fmt.Fprintf(&patch, "--- /dev/null\n+++ b/long.txt\n@@ -0,0 +1,%d @@\n", lines)
	for i := range lines {
		fmt.Fprintf(&content, "line %d\n", i+1)
		fmt.Fprintf(&patch, "+line %d\n", i+1)
	}
	for name, long := range map[string]protocol.CheckoutDiffFile{
		"diff-viewer":       {Path: "long.txt", Status: "untracked", Additions: lines, NewContent: content.String()},
		"diff-viewer-patch": {Path: "long.txt", Status: "untracked", Additions: lines, Patch: patch.String(), TooLarge: true},
	} {
		t.Run(name, func(t *testing.T) {
			var stack core.Ref
			started := time.Now()
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				s.DiffFiles.Set([]protocol.CheckoutDiffFile{long, {Path: "short.txt", Status: "untracked", Additions: 1, NewContent: "the last line\n"}})
				loads := NewGeneratedLoads(cx)
				hooks := DiffStackHooks{
					Nav:      &DiffNav{Stack: &stack, Hunks: map[*DiffFileHunks]bool{}},
					Scrolled: core.NewSignal(cx, false),
					Top:      &core.Ref{},
					Load:     func(f protocol.CheckoutDiffFile) { loads.Load(s, f) },
					Loading:  func(f protocol.CheckoutDiffFile) bool { return loads.IsLoading(s, f) },
				}
				if long.TooLarge {
					hooks.commit = newCommitStack(cx)
				}
				return DiffFilesView(cx, s, VisibleDiffFiles(cx, s, loads).Get, nil, DiffNoteHooks{}, hooks)
			}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
			app.WaitFor("id:diff-file-long.txt >> id:"+name+" >> text:/^line 1$/", 10*time.Second)
			if took := time.Since(started); took > 10*time.Second {
				t.Errorf("the file showed after %v", took)
			}
			if n := len(app.QueryMounted("id:diff-file-long.txt >> text:/^line \\d+$/")); n > 200 {
				t.Errorf("%d of its lines are built, more than the pane shows", n)
			}
			app.Post(func() { stack.ScrollToEnd(false) })
			app.WaitFor(fmt.Sprintf("id:diff-file-long.txt >> text:/^line %d$/", lines), 10*time.Second)
			app.WaitFor("id:diff-file-short.txt >> text:the last line", 3*time.Second)
		})
	}
}
