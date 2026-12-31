//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Home's reply box holds what was written for the session of the selected row, so it is not sent to the next one.
func TestHomeReplyStaysWithItsSession(t *testing.T) {
	var row *core.Signal[state.HomeRow]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		row = core.NewSignalFunc(cx, state.HomeRow{Session: protocol.SessionSnapshot{ID: "one"}}, nil)
		return homeReply(cx, s, row.Get)
	})
	app.Type("id:home-reply", "Ship it")
	row.Set(state.HomeRow{Session: protocol.SessionSnapshot{ID: "two"}})
	app.Settle()
	if got := app.Find("id:home-reply").Text; got != "" {
		t.Errorf("the next session's reply reads %q", got)
	}
	row.Set(state.HomeRow{Session: protocol.SessionSnapshot{ID: "one"}})
	app.Settle()
	if got := app.Find("id:home-reply").Text; got != "Ship it" {
		t.Errorf("the reply reads %q", got)
	}
}

// The options of a question ran out of the row, and out of the page beside an open sidebar.
func TestHomeAnswersStayInTheirRow(t *testing.T) {
	const width = 420
	long := "Keep the orders of last night in a table of their own and copy them over once the warehouse has confirmed each of them"
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		card := state.SlotCard{Kind: state.SlotQuestion, Key: "q", Question: protocol.SessionQuestionRequest{ID: "q", SessionID: "a", Kind: "question", Questions: []protocol.SessionQuestionItem{{Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: long}, {Label: "PostgreSQL on the computer of the warehouse"}}}}}}
		row := state.HomeRow{Key: "w", Workspace: protocol.Workspace{ID: "w", Title: "Choose the storage"}, Session: protocol.SessionSnapshot{ID: "a"}, Card: card, HasCard: true}
		return core.View{TestID: "page", Children: []core.Node{homeRow(cx, s, func() state.HomeRow { return row }, func() map[string]string { return nil }, func(string) bool { return false }, func(string) bool { return false })}}
	}, nsgotest.Size(width, 800), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	for _, id := range []string{"home-option-w-1", "home-option-w-2", "home-option-w-3"} {
		if f := app.Find("id:" + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
			t.Errorf("%s reaches from %v to %v in a page of %v", id, f.Origin.X, f.Origin.X+f.Size.Width, width)
		}
	}
}
