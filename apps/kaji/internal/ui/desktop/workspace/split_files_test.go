//go:build !js

package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSplitReadsFilesOfItsOwnWorkspace shows a session of the workspace x beside w, both of which have files of the same names.
func TestSplitReadsFilesOfItsOwnWorkspace(t *testing.T) {
	s, host := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node {
		conversation := workspace.NewSessionConversation(cx, app, app.SplitSessionID.Get, chat.NewConversationState(cx))
		return core.View{Style: core.Style{Height: core.Pt(800)}, Children: []core.Node{
			conversation.Viewport(cx, "conversation", 600, func(*core.Scope) core.Node { return nil }, func() bool { return false }),
		}}
	})
	s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "far", WorkspaceID: "x", Cwd: "/other", Status: protocol.SessionStatusIdle}})
	row := func(seq int64, item protocol.TimelineItem) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "far", Sequence: seq, Item: item}
	}
	s.state.TimelineSignal("far").Set([]protocol.TimelineRow{
		row(1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Look", Attachments: []protocol.SessionAttachment{{Type: "image", Name: "sent.png", MimeType: "image/png", Path: ".kaji/sent.png"}}}),
		row(2, protocol.TimelineItem{Type: protocol.TimelineVisual, VisualID: "chart", Title: "Chart"}),
		row(3, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "![Plan](docs/plan.png)\n\nI changed `src/main.go`."}),
	})
	s.state.TimelineView("far").Loaded.Set(true)
	s.state.SplitSessionID.Set("far")
	s.Settle()

	s.WaitUntil(5*time.Second, func() bool { return host.count(downloads) >= 2 && host.count(protocol.MsgFileReadReq) >= 1 })
	host.mu.Lock()
	asked := append(append([]json.RawMessage(nil), host.calls[downloads]...), host.calls[protocol.MsgFileReadReq]...)
	host.mu.Unlock()
	for _, req := range asked {
		var file struct{ Cwd, Path string }
		if err := json.Unmarshal(req, &file); err != nil {
			t.Fatal(err)
		}
		if file.Cwd != "/other" {
			t.Errorf("%s is read in %s", file.Path, file.Cwd)
		}
	}

	host.answer(protocol.MsgFileReadReq, func(req json.RawMessage) any {
		var file struct{ Path string }
		_ = json.Unmarshal(req, &file)
		return protocol.FileReadResponse{Path: file.Path, Content: "package main"}
	})
	s.WaitFor("id:reply-file-src/main.go", 3*time.Second)
	s.Press("id:reply-file-src/main.go")
	s.WaitUntil(3*time.Second, func() bool { return s.state.OpenFilePath.GetUntracked() != "" })
	if at := s.state.OpenFilePath.GetUntracked(); at != "/other/src/main.go" {
		t.Errorf("the reply's file opens %q", at)
	}
}

// TestPictureThatCannotBeReadSaysSo opens a picture file the host does not hand out, and one without anything in it.
func TestPictureThatCannotBeReadSaysSo(t *testing.T) {
	s, host := startLive(t, func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{toolPane(cx, app, state.PaneEditor)}}
	})
	host.files["empty.png"] = nil
	for i, name := range []string{"plan.png", "empty.png"} {
		host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Path: name, Binary: true, Kind: protocol.FileKindImage})
		s.state.OpenFile(name)
		s.WaitUntil(5*time.Second, func() bool { return host.count(downloads) > i })
		s.WaitFor("id:picture-unreadable", 3*time.Second)
	}
}
