package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file with more new lines than the diff view can build in a moment waits for the reader, who gets it without asking the daemon again. Its content still says what was viewed.
func TestAVeryLongFileWaitsUntilItIsOpened(t *testing.T) {
	const lines = largeDiffLines + 1
	files := []protocol.CheckoutDiffFile{
		{Path: "long.txt", Status: "untracked", Additions: lines, NewContent: strings.Repeat("a line\n", lines)},
		{Path: "short.txt", Status: "untracked", Additions: 1, NewContent: "a line\n"},
	}
	var s *state.AppState
	var loads *GeneratedLoads
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.DiffFiles.Set(files)
		loads = NewGeneratedLoads(cx)
		return DiffFilesView(cx, s, VisibleDiffFiles(cx, s, loads).Get, nil, DiffNoteHooks{}, DiffStackHooks{
			Nav:      &DiffNav{Stack: &core.Ref{}, Hunks: map[*DiffFileHunks]bool{}},
			Scrolled: core.NewSignal(cx, false),
			Top:      &core.Ref{},
			Load:     func(f protocol.CheckoutDiffFile) { loads.Load(s, f) },
			Loading:  func(f protocol.CheckoutDiffFile) bool { return loads.IsLoading(s, f) },
		})
	}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:diff-file-long.txt >> text:Too many changes; this file was not loaded", 3*time.Second)
	app.WaitFor("id:diff-file-short.txt >> id:diff-viewer", 3*time.Second)
	if app.Exists("id:diff-file-long.txt >> id:diff-viewer") {
		t.Fatal("the long file is built before anybody asked for it")
	}
	deferred := files[0]
	deferred.Deferred = true
	if state.DiffFileFingerprint(deferred) != state.DiffFileFingerprint(files[0]) {
		t.Error("the long file has another fingerprint while it waits, so a viewed one would open again")
	}
	app.Press("id:diff-file-load-long.txt")
	app.WaitFor("id:diff-file-long.txt >> id:diff-viewer", 10*time.Second)
}
