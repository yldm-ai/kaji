//go:build !js

package session

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func fileDetail(content string) *protocol.ToolCallDetail {
	return &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "main.go", Content: content}
}

// storedCall is the only row of a tool call the database has.
func (p *streamProbe) storedCall() protocol.TimelineRow {
	p.t.Helper()
	rows, _, _, err := p.mgr.store.FetchTimeline(p.sink.sessionID, 0, 100, false)
	if err != nil {
		p.t.Fatal(err)
	}
	var calls []protocol.TimelineRow
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineToolCall {
			calls = append(calls, r)
		}
	}
	if len(calls) != 1 {
		p.t.Fatalf("%d rows for one call: %+v", len(calls), calls)
	}
	return calls[0]
}

// writing is what the clients were told last about the text of the call.
func (p *streamProbe) writing() protocol.ToolWriting {
	p.t.Helper()
	row := p.events[len(p.events)-1].Row
	if row == nil || row.Item.Detail == nil || row.Item.Detail.Writing == nil {
		p.t.Fatalf("the last event is not a call being written: %+v", p.events[len(p.events)-1])
	}
	return *row.Item.Detail.Writing
}

func TestFileIsShownWhileTheModelWritesIt(t *testing.T) {
	p := newStreamProbe(t)
	p.sink.OnAssistantDelta("I write the file.")
	p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
	if got := p.writing(); got != (protocol.ToolWriting{Tail: "package main\n", Lines: 1}) {
		t.Fatalf("after one line the clients have %+v", got)
	}
	first := p.events[len(p.events)-1].Row
	for i := range 40 {
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), fmt.Sprintf("\n// line %d", i))
	}
	got := p.writing()
	if lines := strings.Split(got.Tail, "\n"); got.Lines != 42 || len(lines) != writtenTailLines+1 && len(lines) != writtenTailLines || lines[len(lines)-1] != "// line 39" {
		t.Fatalf("after 42 lines the clients have %+v", got)
	}
	if first.Item.Detail.Writing.Lines != 1 {
		t.Fatal("a row that was sent already changed")
	}
	if row := p.storedCall(); row.Item.ToolStatus != protocol.ToolCallRunning || row.Item.Detail.Writing == nil || row.Item.Detail.Writing.Tail != "" {
		t.Fatalf("the database has %+v while the file is being written", row.Item.Detail)
	}

	p.sink.OnToolCallStart("call-1", "Write", fileDetail("the whole file"))
	if row := p.events[len(p.events)-1].Row; row == nil || row.Sequence != first.Sequence || row.Item.Detail.Writing != nil || row.Item.Detail.Content != "the whole file" {
		t.Fatalf("the finished call reached the clients as %+v", row)
	}
	p.sink.OnToolCallUpdate("call-1", protocol.ToolCallCompleted, nil)
	if row := p.storedCall(); row.Item.ToolStatus != protocol.ToolCallCompleted || row.Item.Detail.Writing != nil || row.Item.Detail.Content != "the whole file" {
		t.Fatalf("the database has %+v of the finished call", row.Item)
	}
	before := len(p.events)
	p.sink.OnToolInput("call-1", "Write", fileDetail(""), "late")
	if len(p.events) != before {
		t.Fatal("text after the end of the call reached the clients")
	}
}

func TestLongLineOfAWrittenFileIsCut(t *testing.T) {
	p := newStreamProbe(t)
	for range 100 {
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), strings.Repeat("水", 100))
	}
	got := p.writing()
	if got.Lines != 1 || len(got.Tail) > writtenTailBytes || len(got.Tail) < writtenTailBytes-3 || strings.Trim(got.Tail, "水") != "" {
		t.Fatalf("the clients have %d lines and %d bytes that end %q", got.Lines, len(got.Tail), got.Tail[max(0, len(got.Tail)-9):])
	}
}

func TestWrittenFileMasksSecrets(t *testing.T) {
	const value = "tok-9b1e57c3d2"
	p := newStreamProbe(t)
	p.sink.red = secrets.NewRedactor(map[string]string{"API_TOKEN": value})
	for _, piece := range []string{"token = \"", value[:5], value[5:], "\"\nport = 80\n"} {
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), piece)
	}
	for _, ev := range p.events {
		if ev.Row != nil && ev.Row.Item.Detail != nil && strings.Contains(ev.Row.Item.Detail.Writing.Tail, value[:5]) {
			t.Fatalf("the clients were sent %q", ev.Row.Item.Detail.Writing.Tail)
		}
	}
	if got := p.writing().Tail; !strings.Contains(got, protocol.RedactedMarker("API_TOKEN")) || !strings.Contains(got, "port = 80") {
		t.Fatalf("the clients have %q", got)
	}
}

func TestCallTheModelNeverFinishedHasNoText(t *testing.T) {
	t.Run("dropped", func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		p.sink.OnToolCallUpdate("call-1", protocol.ToolCallCanceled, nil)
		if row := p.storedCall(); row.Item.ToolStatus != protocol.ToolCallCanceled || row.Item.Detail.Writing != nil {
			t.Fatalf("the database has %+v", row.Item)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		p.mgr.settleOpenRows(p.sink.sessionID, "turn-1")
		if row := p.storedCall(); row.Item.ToolStatus != protocol.ToolCallCanceled || row.Item.Detail.Writing != nil {
			t.Fatalf("the database has %+v", row.Item)
		}
	})
}

// After a restart of the daemon the worker sends the events of the turn again.
func TestWrittenFileSurvivesARestart(t *testing.T) {
	again := func(p *streamProbe) {
		rows, _, _, err := p.mgr.store.FetchTimeline(p.sink.sessionID, 0, 100, false)
		if err != nil {
			p.t.Fatal(err)
		}
		p.sink = p.mgr.newSink(p.sink.la, protocol.SessionSnapshot{ID: p.sink.sessionID, Epoch: p.sink.epoch}, "turn-1")
		p.sink.resume(rows)
	}
	t.Run("while it is written", func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		again(p)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "// more")
		if got := p.writing(); got != (protocol.ToolWriting{Tail: "package main\n// more", Lines: 2}) {
			t.Fatalf("the clients have %+v", got)
		}
		p.sink.OnToolCallStart("call-1", "Write", fileDetail("the whole file"))
		if row := p.storedCall(); row.Item.Detail.Writing != nil || row.Item.Detail.Content != "the whole file" {
			t.Fatalf("the database has %+v", row.Item.Detail)
		}
	})
	t.Run("after it was written", func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		p.sink.OnToolCallStart("call-1", "Write", fileDetail("the whole file"))
		again(p)
		before := len(p.events)
		p.sink.OnToolInput("call-1", "Write", fileDetail(""), "package main\n")
		for _, ev := range p.events[before:] {
			if ev.Row != nil {
				t.Fatalf("the clients were sent the call without its text: %+v", ev.Row.Item.Detail)
			}
		}
		p.sink.OnToolCallStart("call-1", "Write", fileDetail("the whole file"))
		if row := p.storedCall(); row.Item.Detail.Content != "the whole file" {
			t.Fatalf("the database has %+v", row.Item.Detail)
		}
	})
}
