//go:build !js

package workspace

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A change of thousands of files builds only the diffs near the viewport, and choosing a file, the Review keys and hiding the tests still reach all of them.
func TestLargeChangeBuildsOnlyTheFilesOnScreen(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	const n, far = 3000, 2500
	files := make([]protocol.CheckoutDiffFile, n)
	for i := range files {
		end := ".go"
		if i%10 == 1 {
			end = "_test.go"
		}
		files[i] = protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/area_%02d/file_%04d%s", i/100, i, end), Status: "modified", Additions: 1, Deferred: true, OldBlob: "a", NewBlob: "b"}
	}
	// Only the first file and one far below have changes the Review keys can go to.
	for _, i := range []int{0, far} {
		files[i].Deferred, files[i].OldContent, files[i].NewContent = false, "package a\n", "package a\n// changed\n"
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() { st.DiffFiles.Set(files) })
	app.Settle()
	// Without a file selected, the next one is the first.
	app.Post(func() { st.DiffReview.RunKey("review.file.next") })
	app.Settle()
	if got := st.SelectedDiffPath.GetUntracked(); got != files[0].Path {
		t.Fatalf("the first file by key is %q", got)
	}
	app.Post(func() { st.SelectedDiffPath.Set("") })
	app.Settle()
	mounted := func(i int) bool { return len(app.QueryMounted("id:diff-file-"+files[i].Path)) > 0 }
	built := func() (count int) {
		for i := range files {
			if mounted(i) {
				count++
			}
		}
		return count
	}
	if got := built(); !mounted(0) || got > 100 {
		t.Fatalf("%d of %d diffs are built, the first one: %v", got, n, mounted(0))
	}

	app.Post(func() { st.DiffReview.RunKey("review.hunk.next") })
	app.Settle()
	if got := st.SelectedDiffPath.GetUntracked(); got != files[0].Path {
		t.Fatalf("the first change by key is in %q", got)
	}
	// The next one is not built yet: the stack goes to its file, where the key then finds it.
	for range 2 {
		app.Post(func() { st.DiffReview.RunKey("review.hunk.next") })
		app.Settle()
	}
	if got := st.SelectedDiffPath.GetUntracked(); got != files[far].Path || !app.Exists("id:diff-file-"+files[far].Path) {
		t.Fatalf("the next change by key is in %q, its file is on screen: %v", got, app.Exists("id:diff-file-"+files[far].Path))
	}
	if !app.Exists("id:diff-file-toggle-"+files[far].Path) || !app.Exists("id:diff-file-copy-"+files[far].Path) || !app.Exists("id:diff-file-viewed-"+files[far].Path) {
		t.Fatalf("recycled row action TestIDs missing for %s", files[far].Path)
	}
	if got := built(); got > 100 {
		t.Fatalf("%d diffs are built after going to a file far below", got)
	}

	app.Post(func() { st.DiffReview.RunKey("review.file.next") })
	app.Settle()
	if !app.Exists("id:diff-file-" + files[far+1].Path) {
		t.Fatal("the next file by key is not on screen")
	}
	if !app.Exists("id:diff-file-load-" + files[far+1].Path) {
		t.Fatalf("recycled deferred load TestID missing for %s", files[far+1].Path)
	}
	app.Press("id:diff-hide-tests")
	app.Settle()
	if mounted(far + 1) {
		t.Fatal("a hidden test file is still in the stack")
	}
	app.Press("id:diff-path-picker")
	app.Type("label:Search", "area_12/file_120")
	if app.Exists("id:diff-path-" + files[1201].Path) {
		t.Fatal("a hidden test file appeared in search")
	}
	app.Press("id:diff-path-" + files[1202].Path)
	app.Settle()
	if st.SelectedDiffPath.GetUntracked() != files[1202].Path || !mounted(1202) || built() > 100 {
		t.Fatal("search did not reveal the selected file in the windowed stack")
	}
	if out := logBuf.String(); strings.Contains(out, "diff-file-stack") && strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in diff-file-stack: %q", out)
	}
}

// A row of a long list goes on to other files, which start at the left although the file before was scrolled sideways.
func TestLargeChangeStartsEachFileAtTheLeft(t *testing.T) {
	files := make([]protocol.CheckoutDiffFile, 400)
	for i := range files {
		line := fmt.Sprintf("// %d", i) + strings.Repeat(" word", 300) + "\n"
		files[i] = protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/file_%04d.go", i), Status: "modified", Additions: 1, OldContent: "package a\n", NewContent: "package a\n" + line}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		st.DiffFiles.Set(files)
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	app.Scroll("id:diff-file-"+files[0].Path+" >> id:diff-rows >> nth=0", 200)
	app.Settle()
	if x := app.Query("id:diff-file-" + files[0].Path + " >> id:diff-rows")[0].Parent.Offset.X; x != 200 {
		t.Fatalf("the first file is scrolled to %v, want 200", x)
	}
	for y := core.Points(1500); y <= 15000; y += 1500 {
		app.ScrollTo("id:diff-file-stack", core.Point{Y: y})
		app.Settle()
		if app.Exists("id:diff-file-" + files[0].Path) {
			t.Fatalf("the first file is still on screen at %v", y)
		}
		rows := app.Query("id:diff-rows")
		if len(rows) == 0 {
			t.Fatalf("no file is on screen at %v", y)
		}
		for _, r := range rows {
			if x := r.Parent.Offset.X; x != 0 {
				t.Fatalf("at %v a file opens scrolled sideways to %v", y, x)
			}
		}
	}
}

// BenchmarkDiffFileStackScroll3000 measures scrolling a 3000-file diff-file-stack virtualized list across pages.
func BenchmarkDiffFileStackScroll3000(b *testing.B) {
	const n = 3000
	files := make([]protocol.CheckoutDiffFile, n)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{
			Path:      fmt.Sprintf("pkg/area_%02d/file_%04d.go", i/100, i),
			Status:    "modified",
			Additions: 1,
			Deferred:  true,
			OldBlob:   "a",
			NewBlob:   "b",
		}
	}
	files[0].Deferred, files[0].OldContent, files[0].NewContent = false, "package a\n", "package a\n// changed\n"
	var st *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		st.DiffFiles.Set(files)
		return diffPane(cx, st)
	}, nsgotest.Size(1200, 800), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		app.ScrollTo("id:diff-file-stack", core.Point{Y: core.Points((i%40)*600 + 200)})
		app.Settle()
	}
}
