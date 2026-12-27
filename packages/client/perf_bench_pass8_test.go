package client

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeToolCallDetailStreamEventWire() ([]byte, []byte) {
	exitCode := 0
	ev := protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: "se-1",
		TurnID:    "turn-42",
		Timestamp: time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC),
		Row: &protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  205,
			Timestamp: time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC),
			Item: protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         "tc-205",
				TurnID:     "turn-42",
				CallID:     "call_abc123",
				ToolName:   "Bash",
				ToolStatus: protocol.ToolCallCompleted,
				Detail: &protocol.ToolCallDetail{
					Type:        protocol.ToolDetailShell,
					Command:     "go test -race ./packages/client",
					Cwd:         "/workspace/kaji",
					ExitCode:    &exitCode,
					Output:      "ok  \tgithub.com/yldm-ai/kaji/packages/client\t0.421s\n",
					Description: "Run client package unit tests",
				},
			},
		},
	}
	evData, _ := json.Marshal(ev)
	smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent, Data: evData})
	wire, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	return evData, wire
}

func BenchmarkPass8ParseStreamEvent_ToolCallDetail(b *testing.B) {
	evData, _ := makeToolCallDetailStreamEventWire()
	var ev protocol.SessionStreamEvent
	b.SetBytes(int64(len(evData)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !parseFastStreamEvent(evData, &ev) {
			if err := json.Unmarshal(evData, &ev); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkPass8ClientEventDispatch_ToolCallDetail(b *testing.B) {
	_, wire := makeToolCallDetailStreamEventWire()
	done := make(chan struct{}, 1)
	var count int
	target := 0
	cl, tr := connectBenchClient(b, EventHandlers{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			count++
			if count == target {
				done <- struct{}{}
			}
		},
	})
	defer cl.Close()

	b.ReportAllocs()
	b.ResetTimer()
	target = b.N
	count = 0
	if b.N > 0 {
		go func() {
			for i := 0; i < b.N; i++ {
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: wire}
			}
		}()
		<-done
	}
	b.StopTimer()
}

func TestPass8ParseFastStreamEventToolCallDetailParity(t *testing.T) {
	ts := time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC)
	exitZero := 0
	exitErr := 137
	cases := []protocol.SessionStreamEvent{
		{
			Type:      protocol.StreamTimeline,
			SessionID: "se-1",
			TurnID:    "turn-1",
			Timestamp: ts,
			Row: &protocol.TimelineRow{
				SessionID: "se-1",
				Sequence:  10,
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ID:         "tc-10",
					CallID:     "c-10",
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:        protocol.ToolDetailShell,
						Command:     "echo \"hi\"\nexit 137",
						Cwd:         "/tmp/work",
						ExitCode:    &exitErr,
						Output:      "hi\nline\\two\t\"end\"",
						Description: "Run shell command",
					},
				},
			},
		},
		{
			Type:      protocol.StreamTimeline,
			SessionID: "se-2",
			Timestamp: ts,
			Row: &protocol.TimelineRow{
				SessionID: "se-2",
				Sequence:  11,
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Edit",
					ToolStatus: protocol.ToolCallRunning,
					Detail: &protocol.ToolCallDetail{
						Type:       protocol.ToolDetailEdit,
						FilePath:   "packages/client/stream_codec.go",
						OldString:  "old\nline",
						NewString:  "new\nline",
						Content:    "full content",
						Query:      "pattern",
						URL:        "https://example.com",
						SubAgentID: "sub-1",
						ExitCode:   &exitZero,
					},
				},
			},
		},
		{
			Type:      protocol.StreamTimeline,
			SessionID: "se-3",
			Timestamp: ts,
			Row: &protocol.TimelineRow{
				SessionID: "se-3",
				Sequence:  12,
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:   protocol.ToolDetailShell,
						Output: string(make([]byte, 700)), // > 512 bytes exercises packedToolCallRowLarge
					},
				},
			},
		},
	}
	// Replace NUL bytes in case 2 with valid printable ASCII so JSON has no \u0000 escapes.
	longBuf := make([]byte, 700)
	for i := range longBuf {
		longBuf[i] = 'a' + byte(i%26)
	}
	cases[2].Row.Item.Detail.Output = string(longBuf)

	for i, tc := range cases {
		raw, err := json.Marshal(tc)
		if err != nil {
			t.Fatal(err)
		}
		var got, want protocol.SessionStreamEvent
		if !parseFastStreamEvent(raw, &got) {
			t.Fatalf("case %d: expected fast path hit for %s", i, raw)
		}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("case %d mismatch:\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}

	// Verify RawInput and Pictures fall back cleanly to encoding/json.
	var ev protocol.SessionStreamEvent
	withRaw := []byte(`{"type":"timeline","sessionId":"s","row":{"sequence":1,"item":{"type":"tool_call","detail":{"type":"unknown","rawInput":{"k":"v"}}}}}`)
	if parseFastStreamEvent(withRaw, &ev) {
		t.Fatal("expected non-null rawInput to fall back to encoding/json")
	}
	withPics := []byte(`{"type":"timeline","sessionId":"s","row":{"sequence":1,"item":{"type":"tool_call","detail":{"type":"shell","pictures":[{"id":"p1","width":100,"height":50}]}}}}`)
	if parseFastStreamEvent(withPics, &ev) {
		t.Fatal("expected non-empty pictures to fall back to encoding/json")
	}
	// Verify null detail and null exitCode stay on fast path.
	withNulls := []byte(`{"type":"timeline","sessionId":"s","row":{"sequence":1,"item":{"type":"tool_call","detail":{"type":"shell","exitCode":null,"rawInput":null}}}}`)
	if !parseFastStreamEvent(withNulls, &ev) || ev.Row == nil || ev.Row.Item.Detail == nil || ev.Row.Item.Detail.ExitCode != nil {
		t.Fatalf("expected null exitCode/rawInput fast path, got %+v", ev.Row)
	}
}
