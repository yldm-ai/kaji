//go:build !js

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

func TestLargeTextIsOfferedAndOnlyRead(t *testing.T) {
	app, st := startEditor(t,
		state.OpenFileTab{Path: "server.log", Kind: protocol.FileKindText, Binary: true, Size: 5 << 20},
		state.OpenFileTab{Path: "huge.log", Kind: protocol.FileKindText, Binary: true, Size: 40 << 20},
		state.OpenFileTab{Path: "tool", Kind: protocol.FileKindBinary, Binary: true, Size: 5 << 20},
		state.OpenFileTab{Path: "read.log", Kind: protocol.FileKindText, Binary: true, Whole: true, Size: 5 << 20, Content: "alpha\nbeta\n", DiskState: state.DiskChanged},
	)
	app.WaitFor("id:editor-large-notice >> text:5.0 MB", 3*time.Second)
	app.Find("id:editor-large-show")

	st.SwitchOpenFile("huge.log")
	app.WaitFor("id:editor-large-notice >> text:40.0 MB", 3*time.Second)
	if app.Exists("id:editor-large-show") {
		t.Error("a file over the limit of a download can be shown")
	}
	st.SwitchOpenFile("tool")
	app.WaitFor("id:editor-binary-notice", 3*time.Second)

	st.SwitchOpenFile("read.log")
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Find("id:editor-conflict-reload")
	if app.Exists("id:editor-conflict-overwrite") {
		t.Error("a text that cannot be edited can be written over the one on disk")
	}
	app.Find("id:code-editor >> text:beta")
	if takesInput(app.Find("id:code-editor")) {
		t.Error("a text that is too large to edit takes input")
	}
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-input", 3*time.Second)
	if app.Exists("id:editor-replace-all") {
		t.Error("find offers to replace in a text that cannot be edited")
	}
}

// takesInput reports whether a field in v can be typed into.
func takesInput(v *nsgotest.View) bool {
	return v.Kind == nsgotest.KindInput && !v.Input.Disabled && !v.Input.Readonly || slices.ContainsFunc(v.Children, takesInput)
}

// TestLargeTextsOpenOneByOne reads one large text and goes on to another before the host has sent the first.
func TestLargeTextsOpenOneByOne(t *testing.T) {
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{editorPane(cx, app)}}
	})
	host.hold(protocol.MsgFileReadReq)
	s.Post(func() {
		s.state.OpenFiles.Set([]state.OpenFileTab{
			{Path: "server.log", Kind: protocol.FileKindText, Binary: true, Size: 5 << 20},
			{Path: "client.log", Kind: protocol.FileKindText, Binary: true, Size: 6 << 20},
		})
		s.state.SwitchOpenFile("server.log")
	})
	const show = "id:editor-large-show"
	busy := func() bool { return s.Find(show).Props.Busy }
	s.WaitFor("id:editor-large-notice >> text:5.0 MB", 3*time.Second)
	s.Press(show)
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgFileReadReq) == 1 && busy() })
	s.state.SwitchOpenFile("client.log")
	s.WaitFor("id:editor-large-notice >> text:6.0 MB", 3*time.Second)
	if busy() {
		t.Fatal("the second file waits for the first")
	}
	s.Press(show)
	s.WaitUntil(3*time.Second, func() bool { return host.count(protocol.MsgFileReadReq) == 2 })
	s.state.SwitchOpenFile("server.log")
	s.WaitFor("id:editor-large-notice >> text:5.0 MB", 3*time.Second)
	if !busy() {
		t.Error("the first file no longer says that it is on its way")
	}
}
