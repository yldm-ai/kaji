//go:build !js

package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass12ForReader_CleanFrame(b *testing.B) {
	perms := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	c := &wsClient{
		authenticated: true,
		perms:         perms,
	}
	c.authFlag.Store(true)
	c.permBits.Store(uint32(perms))
	ev := protocol.SessionStreamEvent{
		SessionID: "se-pass12-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Finished checking lock ordering across eventHooks.",
		Row: &protocol.TimelineRow{
			Sequence: 12,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				ID:        "msg-12",
				Text:      strings.Repeat("Normal assistant output with zero secrets or keys. ", 10),
				Streaming: true,
			},
		},
	}
	frame, err := marshalSessionEvent(protocol.MsgSessionStreamEvent, ev)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := c.forReader(websocket.MessageText, frame)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass12ForReader_CleanFrame_StringRoundTripRef(b *testing.B) {
	perms := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	c := &wsClient{
		authenticated: true,
		perms:         perms,
	}
	c.authFlag.Store(true)
	c.permBits.Store(uint32(perms))
	ev := protocol.SessionStreamEvent{
		SessionID: "se-pass12-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Finished checking lock ordering across eventHooks.",
		Row: &protocol.TimelineRow{
			Sequence: 12,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				ID:        "msg-12",
				Text:      strings.Repeat("Normal assistant output with zero secrets or keys. ", 10),
				Streaming: true,
			},
		},
	}
	frame, err := marshalSessionEvent(protocol.MsgSessionStreamEvent, ev)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !c.onlyReads() || !fromConversation(frame) {
			b.Fatal("unexpected")
		}
		out := []byte(protocol.MaskKeys(string(frame)))
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestPass12ForReaderZeroAllocAndMaskParity(t *testing.T) {
	perms := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	c := &wsClient{authenticated: true, perms: perms}
	c.authFlag.Store(true)
	c.permBits.Store(uint32(perms))

	cleanFrame, err := marshalSessionEvent(protocol.MsgSessionStreamEvent, protocol.SessionStreamEvent{
		SessionID: "se-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Normal text without secrets.",
	})
	if err != nil {
		t.Fatal(err)
	}
	gotClean := c.forReader(websocket.MessageText, cleanFrame)
	if !bytes.Equal(gotClean, cleanFrame) || &gotClean[0] != &cleanFrame[0] {
		t.Fatalf("clean frame should be returned without copying")
	}

	secret := "sk-proj-" + strings.Repeat("a1B2c3D4e5", 4)
	secretFrame, err := marshalSessionEvent(protocol.MsgSessionStreamEvent, protocol.SessionStreamEvent{
		SessionID: "se-1",
		Type:      protocol.StreamTimeline,
		Delta:     "TOKEN=" + secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotMasked := c.forReader(websocket.MessageText, secretFrame)
	if bytes.Contains(gotMasked, []byte(secret)) {
		t.Fatalf("secret was not masked: %s", gotMasked)
	}
	if !bytes.Contains(gotMasked, []byte(protocol.RedactedMarker(protocol.MaskedKey))) {
		t.Fatalf("missing redacted marker: %s", gotMasked)
	}
}
