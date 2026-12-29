//go:build !js

package thread

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A change of thousands of files builds only the tabs and the rows near the viewport, and the tab of the chosen file comes into view.
func TestLargeChangeOnThePhoneBuildsOnlyTheFilesOnScreen(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	const n = 3000
	files := make([]protocol.CheckoutDiffFile, n)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{Path: fmt.Sprintf("pkg/area_%02d/file_%04d.go", i/100, i), Status: "modified", Additions: 1, Deferred: true, OldBlob: "a", NewBlob: "b"}
	}
	var st *state.AppState
	var c *phoneChanges
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(st)
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		c = newPhoneChanges(cx, st)
		return core.View{Style: phone.Fill, Children: []core.Node{c.render(cx)}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Post(func() { st.DiffFiles.Set(files) })
	app.Settle()
	built := func(id string) (count int) {
		for _, f := range files {
			count += len(app.QueryMounted("id:" + id + f.Path))
		}
		return count
	}
	if got := built("diff-file-"); got == 0 || got > 100 {
		t.Fatalf("%d of %d tabs are built", got, n)
	}

	app.Post(func() { st.SelectedDiffPath.Set(files[2500].Path) })
	app.Settle()
	if !app.Exists("id:diff-file-" + files[2500].Path) {
		t.Fatal("the tab of the chosen file is not on screen")
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in diff-file-strip: %q", out)
	}
	app.Post(func() { c.list.Set(true) })
	app.Settle()
	if got := built("diff-list-"); got == 0 || got > 100 {
		t.Fatalf("%d of %d rows of the list are built", got, n)
	}
	if !app.Exists("id:diff-list-" + files[0].Path) {
		t.Fatal("first file row TestID missing in diff-file-list")
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in diff-file-list: %q", out)
	}
}

// BenchmarkPhoneChangesStripJump3000 measures jumping across 3000 files in the mobile diff-file-strip list.
func BenchmarkPhoneChangesStripJump3000(b *testing.B) {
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
	var st *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(st)
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: "/repo"}})
		st.SelectedWorkspaceID.Set("ws-1")
		st.DiffFiles.Set(files)
		c := newPhoneChanges(cx, st)
		return core.View{Style: phone.Fill, Children: []core.Node{c.render(cx)}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		idx := (i * 137) % n
		app.Post(func() { st.SelectedDiffPath.Set(files[idx].Path) })
		app.Settle()
	}
}
