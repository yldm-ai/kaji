//go:build !js

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass20PullCountsAndControlEmployeeIndexParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.SinglePane.Set(true)
	now := cx.Now()
	yes, no := true, false
	app.Pulls.Items.Set([]PullRequest{
		{Repository: "a/1", Info: protocol.PullRequestInfo{Number: 1, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now}},
		{Repository: "a/2", Info: protocol.PullRequestInfo{Number: 2, State: "open", Mergeable: &no, MergeStateStatus: "DIRTY", UpdatedAt: now.Add(-10 * 24 * time.Hour)}},
		{Repository: "a/3", Opened: true, Info: protocol.PullRequestInfo{Number: 3, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now}},
	})
	counts := app.Pulls.Counts()
	for _, f := range PullFilters {
		if got, want := counts.For(f), app.Pulls.Count(f); got != want {
			t.Errorf("Counts().For(%s) = %d, want %d", f, got, want)
		}
	}
	// Verify LocalRowForEmployee matches linear scan semantics.
	rows := []ControlRow{
		{Key: "r1", HostID: "remote-1", Staff: protocol.StudioEmployee{ID: "emp-1"}, Kind: AttentionPermission},
		{Key: "r2", Staff: protocol.StudioEmployee{ID: "emp-1"}, Kind: AttentionWorking},
		{Key: "r3", Bot: protocol.Bot{ID: "bot-1"}, Kind: AttentionPermission},
		{Key: "r4", Staff: protocol.StudioEmployee{ID: "emp-1"}, Kind: AttentionReady},
	}
	ix := buildControlRowIndex(rows)
	if got := ix.byLocalStaff["emp-1"]; got != 3 {
		t.Fatalf("byLocalStaff[emp-1] = %d, want 3 (AttentionReady < AttentionWorking)", got)
	}
	if got := ix.byLocalBot["bot-1"]; got != 2 {
		t.Fatalf("byLocalBot[bot-1] = %d, want 2", got)
	}
}

func TestPass20TimelinePageCounter(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	r1 := protocol.TimelineRow{SessionID: "se-1", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hi"}}
	r2 := protocol.TimelineRow{SessionID: "se-1", Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "chunk 1", Streaming: true}}
	app.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &r1})
	app.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &r2})
	rows := app.TimelineSignal("se-1").GetUntracked()
	a1, p1, ok := app.TimelinePageCounter("se-1", rows)
	if !ok {
		t.Fatal("expected valid counter")
	}
	r2.Item.Text = "chunk 2"
	app.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &r2})
	rows = app.TimelineSignal("se-1").GetUntracked()
	a2, p2, ok := app.TimelinePageCounter("se-1", rows)
	if !ok || a2 <= a1 || p2 != p1 {
		t.Fatalf("streaming assistant text should advance applySeq without changing pageSeq: (%d,%d) -> (%d,%d) ok=%v", a1, p1, a2, p2, ok)
	}
	r3 := protocol.TimelineRow{SessionID: "se-1", Sequence: 3, Item: protocol.TimelineItem{
		Type: protocol.TimelineToolCall, ToolName: "WebFetch", ToolStatus: protocol.ToolCallCompleted,
		Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: "https://example.com"},
	}}
	app.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &r3})
	rows = app.TimelineSignal("se-1").GetUntracked()
	a3, p3, ok := app.TimelinePageCounter("se-1", rows)
	if !ok || a3 <= a2 || p3 == p2 {
		t.Fatalf("WebFetch tool call should increment pageSeq: (%d,%d) -> (%d,%d) ok=%v", a2, p2, a3, p3, ok)
	}
}
