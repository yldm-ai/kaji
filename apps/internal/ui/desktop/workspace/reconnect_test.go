//go:build !js

package workspace

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/pictures"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func tinyPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (h *recordingHost) put(path string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[path] = data
}

// TestConversationReadsItsPicturesOnceTheHostIsBack opens a conversation with each kind of picture while the host is away.
func TestConversationReadsItsPicturesOnceTheHostIsBack(t *testing.T) {
	s, host := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node {
		conversation := workspace.NewSessionConversation(cx, app, app.SplitSessionID.Get, chat.NewConversationState(cx))
		return core.View{Style: core.Style{Height: core.Pt(1600)}, Children: []core.Node{
			conversation.Viewport(cx, "conversation", 600, func(*core.Scope) core.Node { return nil }, func() bool { return false }),
		}}
	})
	_ = s.state.Chat.Display.Set(string(chatview.DisplayFull))
	for _, name := range []string{".kaji/sent.png", "docs/plan.png", ""} {
		host.put(name, tinyPicture(t))
	}
	host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Content: "<p>Sales</p>"})
	host.leave(s)
	s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "far", WorkspaceID: "x", Cwd: "/other", Status: protocol.SessionStatusIdle}})
	row := func(seq int64, item protocol.TimelineItem) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "far", Sequence: seq, Item: item}
	}
	s.state.TimelineSignal("far").Set([]protocol.TimelineRow{
		row(1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Look", Attachments: []protocol.SessionAttachment{{Type: "image", Name: "sent.png", MimeType: "image/png", Path: "/other/.kaji/sent.png"}}}),
		row(2, protocol.TimelineItem{Type: protocol.TimelineVisual, VisualID: "chart", Title: "Chart"}),
		row(3, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "shot", CallID: "c", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Pictures: []protocol.ToolPicture{{ID: "p1"}}}}),
		row(4, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "![Plan](docs/plan.png)"}),
	})
	s.state.TimelineView("far").Loaded.Set(true)
	s.state.SplitSessionID.Set("far")
	s.Settle()
	if n := host.count(downloads); n != 0 {
		t.Fatalf("%d downloads without a connection", n)
	}

	host.comeBack(s)
	// The app asks from goroutines of its own, so a request made here can overtake them.
	s.WaitUntil(10*time.Second, func() bool { return host.count(downloads) >= 3 && host.count(protocol.MsgFileReadReq) > 0 })
	s.afterAnswers(t)
	asked := func(kind string) string {
		host.mu.Lock()
		defer host.mu.Unlock()
		return string(bytes.Join(func() (all [][]byte) {
			for _, c := range host.calls[kind] {
				all = append(all, c)
			}
			return all
		}(), []byte("\n")))
	}
	for what, want := range map[string]string{"the sent picture": `".kaji/sent.png"`, "the linked picture": `"docs/plan.png"`, "the tool's picture": `"p1"`} {
		if got := asked(downloads); !strings.Contains(got, want) {
			t.Errorf("%s is not read after the reconnect", what)
		}
	}
	if got := asked(protocol.MsgFileReadReq); !strings.Contains(got, "chart.html") {
		t.Error("the visual is not read after the reconnect")
	}
	// What arrived is not read again.
	reads := host.count(downloads)
	host.leave(s)
	host.comeBack(s)
	s.afterAnswers(t)
	if n := host.count(downloads); n != reads {
		t.Errorf("%d more downloads after the next reconnect", n-reads)
	}
}

// TestDiffReadsItsPicturesOnceTheHostIsBack unfolds a changed picture while the host is away.
func TestDiffReadsItsPicturesOnceTheHostIsBack(t *testing.T) {
	var show func()
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		on := core.NewSignal(cx, false)
		show = func() { on.Set(true) }
		file := protocol.CheckoutDiffFile{Path: "logo.png", Status: "added", Binary: true, NewBlob: "b"}
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{core.Show{When: on.Get, Then: func(cx *core.Scope) core.Node {
			return workspace.DiffImages(cx, app, func() protocol.CheckoutDiffFile { return file }, false)
		}}}}
	})
	host.put("logo.png", tinyPicture(t))
	host.leave(s)
	s.Post(show)
	s.Settle()
	host.comeBack(s)
	s.WaitFor("id:diff-image-single", 3*time.Second)
}

// TestPictureTabAndViewerReadOnceTheHostIsBack has the host refuse a picture, which it hands out after a reconnect.
func TestPictureTabAndViewerReadOnceTheHostIsBack(t *testing.T) {
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneEditor), pictures.Viewer(cx, app)}}
	})
	host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Path: "plan.png", Binary: true, Kind: protocol.FileKindImage})
	s.state.OpenFile("plan.png")
	s.WaitFor("id:picture-unreadable", 5*time.Second)
	s.state.OpenPictures([]state.Picture{{Name: "Other", Path: "other.png", Cwd: "/work"}}, 0)
	s.WaitFor("id:picture-viewer >> id:picture-unreadable", 5*time.Second)
	host.leave(s)
	host.put("plan.png", tinyPicture(t))
	host.put("other.png", tinyPicture(t))
	host.comeBack(s)
	s.WaitFor("id:picture-viewer >> id:picture", 5*time.Second)
	s.state.PictureShow.Set(nil)
	s.Settle()
	s.WaitFor("id:picture", 5*time.Second)
}

// TestFileFilterSearchesOnceTheHostIsBack types a filter while the host is away.
func TestFileFilterSearchesOnceTheHostIsBack(t *testing.T) {
	s, host := startLive(t, explorerPage)
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "a.go", Path: "a.go"}})
	host.leave(s)
	s.Type("id:explorer-filter-input", "login")
	s.Advance(time.Second)
	host.comeBack(s)
	s.WaitUntil(5*time.Second, func() bool { return host.count(protocol.MsgFileSearchReq) > 0 })
	host.mu.Lock()
	defer host.mu.Unlock()
	if got := string(host.calls[protocol.MsgFileSearchReq][0]); !strings.Contains(got, `"login"`) {
		t.Errorf("searched %s", got)
	}
}

// TestCommitFileLoadsBesideThatOfAnotherCommit loads a file of one commit while the same file of the one shown before is still on its way.
func TestCommitFileLoadsBesideThatOfAnotherCommit(t *testing.T) {
	var selection *ui.Selection
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		selection = ui.NewSelection(cx, false)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{workspace.NewGitOps(cx, app, func() {}, selection).CommitDiffPanel(cx, new(core.Ref), selection)}}
	})
	host.answer(protocol.MsgCheckoutCommitDiffReq, func(req json.RawMessage) any {
		var r struct{ Cwd, Sha string }
		_ = json.Unmarshal(req, &r)
		return protocol.CommitDiffResponse{Cwd: r.Cwd, Sha: r.Sha, Subject: "Commit " + r.Sha, Files: []protocol.CheckoutDiffFile{{Path: "big.go", Status: "modified", Deferred: true}}}
	})
	host.hold(protocol.MsgCheckoutCommitFileDiffReq)
	load := func(sha string, n int) {
		t.Helper()
		s.Post(func() { selection.Set(sha) })
		s.WaitFor("text:Commit "+sha, 3*time.Second)
		s.WaitFor("id:diff-file-load-big.go", 3*time.Second)
		s.Press("id:diff-file-load-big.go")
		s.WaitUntil(5*time.Second, func() bool { return host.count(protocol.MsgCheckoutCommitFileDiffReq) == n })
	}
	load("one", 1)
	load("two", 2)
}
