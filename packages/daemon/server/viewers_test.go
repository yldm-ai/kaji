//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const testAccessKey = "ghp_a1B2c3D4e5a1B2c3D4e5a1B2c3D4e5a1B2c3"

// TestViewersSeeKeysMasked lets a person who may only look, and the owner, read the same session.
func TestViewersSeeKeysMasked(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	row, err := d.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: "c-1", CallID: "c-1", ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "cat .env", Output: "TOKEN=" + testAccessKey + "\nPORT=80\n"}})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan protocol.SessionStreamEvent, 8)
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{OnStreamEvent: func(ev protocol.SessionStreamEvent) { events <- ev }})
	if err != nil {
		t.Fatal(err)
	}
	output := func(c *client.Client) string {
		t.Helper()
		tl, err := c.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: ag.ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range tl.Rows {
			if r.Sequence == row.Sequence {
				return r.Item.Detail.Output
			}
		}
		t.Fatal("the row is missing")
		return ""
	}
	marker := protocol.RedactedMarker(protocol.MaskedKey)
	if got := output(cl); got != "TOKEN="+testAccessKey+"\nPORT=80\n" {
		t.Errorf("the owner reads %q", got)
	}
	if got := output(viewer); got != "TOKEN="+marker+"\nPORT=80\n" {
		t.Errorf("a viewer reads %q", got)
	}

	if _, _, err := viewer.SubscribeTimelines(ctx, []string{ag.ID}, nil); err != nil {
		t.Fatal(err)
	}
	whole := "Use " + testAccessKey + " here."
	d.broadcastStreamEvent(&protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: ag.ID, Timestamp: time.Now(), Delta: whole, Row: &protocol.TimelineRow{Sequence: 99, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "m-1", Text: whole, Streaming: true}}})
	for {
		select {
		case ev := <-events:
			if ev.Row == nil || ev.Row.Sequence != 99 {
				continue
			}
			if want := "Use " + marker + " here."; ev.Row.Item.Text != want || ev.Delta != want {
				t.Errorf("a viewer hears %q and %q", ev.Row.Item.Text, ev.Delta)
			}
			return
		case <-ctx.Done():
			t.Fatal("the viewer heard nothing")
		}
	}
}

// TestReaderEventHoldsAKeyBack writes a reply in pieces of every size and puts together what a viewer hears.
func TestReaderEventHoldsAKeyBack(t *testing.T) {
	text := "Set KEY=" + testAccessKey + " and start again, please."
	for size := 1; size <= len(text); size++ {
		heard := ""
		for at := 0; at < len(text); at += size {
			end := min(at+size, len(text))
			ev := readerEvent(&protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Delta: text[at:end], Row: &protocol.TimelineRow{Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: text[:end], Streaming: true}}})
			if ev == nil {
				continue
			}
			heard += ev.Delta
			if strings.Contains(heard+ev.Row.Item.Text, "a1B2c") {
				t.Fatalf("in pieces of %d a viewer sees %q", size, ev.Row.Item.Text)
			}
		}
		// The first letters of a key can have gone out before it was known as one.
		if !strings.Contains(heard, protocol.RedactedMarker(protocol.MaskedKey)+" and start again, please.") {
			t.Errorf("in pieces of %d a viewer hears %q", size, heard)
		}
	}
	running := &protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &protocol.TimelineRow{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Output: "TOKEN=ghp_a1B2c3"}}}}
	if got := readerEvent(running).Row.Item.Detail.Output; got != "TOKEN=" || running.Row.Item.Detail.Output != "TOKEN=ghp_a1B2c3" {
		t.Errorf("the output of a running tool: %q", got)
	}
}

func TestOnlyConversationsAreMasked(t *testing.T) {
	for name, want := range map[string]bool{protocol.MsgFetchTimelineResp: true, protocol.MsgSessionStreamEvent: true, protocol.MsgSessionUpdateEvent: true, protocol.MsgSwarmEventsResp: true, protocol.MsgSessionSearchResp: true, protocol.MsgFileReadResp: false, protocol.MsgCheckoutDiffResp: false} {
		frame, err := marshalSessionReply(name, "r-1", "", "", true, map[string]string{"a": "b"})
		if err != nil {
			t.Fatal(err)
		}
		if got := fromConversation(frame); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
