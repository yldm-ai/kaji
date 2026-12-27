//go:build !js

package thread

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// longTurn is one prompt answered with steps tool calls, with a line of text after every lineEvery of them (none for 0), and the piece that streams at the end.
func longTurn(steps, lineEvery int, streamsStep bool) []protocol.TimelineRow {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	var rows []protocol.TimelineRow
	add := func(it protocol.TimelineItem) {
		rows = append(rows, protocol.TimelineRow{SessionID: "se-1", Epoch: 1, Sequence: int64(len(rows) + 1), Timestamp: at.Add(time.Duration(len(rows)) * time.Second), Item: it})
	}
	add(protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Tidy up the workspace package."})
	for i := range steps {
		add(protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "shell", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: fmt.Sprintf("go test ./pkg%d", i), Output: strings.Repeat("ok\n", 40)}})
		if lineEvery > 0 && i%lineEvery == lineEvery-1 {
			add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Package %d is fine.", i)})
		}
	}
	if streamsStep {
		add(protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "shell", ToolStatus: protocol.ToolCallRunning})
	} else {
		add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true})
	}
	stream(rows, 0)
	return rows
}

// stream changes the last row in place, as a piece from the host does.
func stream(rows []protocol.TimelineRow, piece int) {
	it := &rows[len(rows)-1].Item
	if it.Type == protocol.TimelineToolCall {
		it.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go vet ./...", Output: fmt.Sprintf("line %d", piece)}
		return
	}
	it.Text = fmt.Sprintf("Reply piece %d.", piece)
}

func startLongTurn(tb testing.TB, rows []protocol.TimelineRow, display string) (*nsgotest.App, func(int)) {
	var s *state.AppState
	app := nsgotest.Start(tb, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		navigation.Mount(s)
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Provider: "claude", Status: protocol.SessionStatusRunning}})
		s.SelectedWorkspaceID.Set("ws-1")
		s.SelectedSessionID.Set("se-1")
		s.Chat.Display.Set(display)
		s.TimelineSignal("se-1").Set(rows)
		return PhoneView(cx, s)
	}, nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, func(piece int) {
		app.Post(func() {
			stream(rows, piece)
			s.TimelineSignal("se-1").Set(rows)
		})
		app.Settle()
	}
}

func BenchmarkLongTurnPiece(b *testing.B) {
	for _, shape := range []struct {
		name    string
		every   int
		step    bool
		display string
	}{{"reply", 0, false, "collapseTurns"}, {"lines", 5, false, "collapseTurns"}, {"step", 0, true, "collapseTurns"}, {"full", 5, false, "full"}} {
		for _, steps := range []int{5, 30, 300} {
			b.Run(fmt.Sprintf("%s/steps=%d", shape.name, steps), func(b *testing.B) {
				_, piece := startLongTurn(b, longTurn(steps, shape.every, shape.step), shape.display)
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					piece(i + 1)
				}
			})
		}
	}
}

func BenchmarkLongTurnIdleFrame(b *testing.B) {
	for _, steps := range []int{5, 30, 300} {
		b.Run(fmt.Sprintf("steps=%d", steps), func(b *testing.B) {
			app, _ := startLongTurn(b, longTurn(steps, 0, true), "collapseTurns")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				app.Advance(16 * time.Millisecond)
			}
		})
	}
}

// The phone lists the steps of the turn that runs from rows it keeps. The result of a step that comes after later steps and a step that is edited still reach the open list.
func TestTheOpenStepsOfALongTurnShowWhatChangesLate(t *testing.T) {
	const sheet = "id:thread-steps-sheet >> "
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 2000}, nil, PhoneView)
	rows := longTurn(12, 0, true)
	for i := range rows {
		rows[i].SessionID = "a"
	}
	pieces := 0
	// The app changes rows in place and sets the same list again.
	piece := func(change func()) {
		t.Helper()
		pieces++
		s.Post(func() {
			change()
			stream(rows, pieces)
			s.state.TimelineSignal("a").Set(rows)
		})
		s.Settle()
	}
	s.Post(func() {
		s.state.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusRunning}})
	})
	piece(func() {})
	s.Press("id:thread-working")
	s.Settle()
	piece(func() {})
	if !s.Exists(sheet + "text:go test ./pkg4") {
		t.Fatalf("the steps are not listed: %q", s.Texts())
	}
	piece(func() {
		edited := *rows[5].Item.Detail
		edited.Command = "go test ./edited"
		rows[5].Item.Detail = &edited
	})
	if !s.Exists(sheet+"text:go test ./edited") || s.Exists(sheet+"text:go test ./pkg4") {
		t.Errorf("the edited step is not shown: %q", s.Texts())
	}
	piece(func() {
		failed := *rows[7].Item.Detail
		failed.Output = "it failed late"
		rows[7].Item.ToolStatus, rows[7].Item.Detail = protocol.ToolCallFailed, &failed
	})
	if !s.Exists(sheet + "id:thread-step-output >> text:it failed late") {
		t.Errorf("the late result is not shown: %q", s.Texts())
	}
}
