package workspace

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReplyShowsTheFinalNumberWhenStreamingEnds(t *testing.T) {
	reply := protocol.TimelineRow{SessionID: "s", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "m", Text: "712", Streaming: true}}
	var row *core.Signal[protocol.TimelineRow]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		row = core.NewSignalFunc(cx, reply, nil)
		always := func() bool { return true }
		return replyNode(cx, st, func() string { return "s" }, row.Get, always, always)
	}, nsgotest.Size(1000, 800), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	reply.Item.Streaming = false
	row.Set(reply)
	app.Settle()
	if !app.Exists("text:712") {
		t.Fatal("the completed answer is still hidden as a possible list marker")
	}
}

// TestReplyListsThePagesItsTurnRead shows nothing until the turn is over, and then the pages, each of which opens at the address it shows.
func TestReplyListsThePagesItsTurnRead(t *testing.T) {
	const first, second = "https://go.dev/doc/", "https://example.com/a?b=c"
	page := func(seq int64, url string) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "s", Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: "t", ToolName: "WebFetch", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: url}}}
	}
	reply := protocol.TimelineRow{SessionID: "s", Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: "t", ID: "m", Text: "Done"}}
	var st *state.AppState
	var row *core.Signal[protocol.TimelineRow]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		row = core.NewSignalFunc(cx, reply, nil)
		always := func() bool { return true }
		return core.View{Style: core.Style{Width: core.Pt(760)}, Children: []core.Node{replyNode(cx, st, func() string { return "s" }, row.Get, always, always)}}
	}, nsgotest.Size(1000, 800), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	st.TimelineSignal("s").Set([]protocol.TimelineRow{page(1, first), page(2, second), reply})
	app.Settle()
	if app.Exists("id:reply-pages") {
		t.Fatal("a turn that goes on lists its pages")
	}
	reply.Item.TurnDurationMs = 900
	st.TimelineSignal("s").Set([]protocol.TimelineRow{page(1, first), page(2, second), reply})
	row.Set(reply)
	app.Settle()
	if got := app.Find("id:reply-pages").Props.Label; got != "Read 2 pages" {
		t.Fatalf("the line says %q", got)
	}
	if app.Exists("id:reply-pages-list") {
		t.Fatal("the list is open at first")
	}
	app.Press("id:reply-pages")
	if !app.Exists("id:reply-pages-list >> text:" + first) {
		t.Fatal("the list does not show the first page's address")
	}
	app.Press("id:reply-pages-list >> label:" + second)
	app.Settle()
	if !slices.Equal(app.OpenedURLs, []string{second}) {
		t.Fatalf("opened %q", app.OpenedURLs)
	}
}
