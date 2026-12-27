package client

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeFetchTimelinePageBytes(rowCount int) []byte {
	now := time.Date(2026, 12, 27, 11, 0, 0, 123456000, time.UTC)
	exitCode := 0
	rows := make([]protocol.TimelineRow, rowCount)
	for i := range rows {
		ts := now.Add(time.Duration(i) * time.Second)
		switch i % 4 {
		case 0:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-page-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:   protocol.TimelineUserMessage,
					ID:     fmt.Sprintf("u-%d", i),
					TurnID: fmt.Sprintf("turn-%d", i/4),
					Text:   "Please inspect the daemon benchmark profile and optimize the hottest path.",
				},
			}
		case 1:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-page-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:   protocol.TimelineReasoning,
					ID:     fmt.Sprintf("r-%d", i),
					TurnID: fmt.Sprintf("turn-%d", i/4),
					Text:   "Checking allocation hotspots across JSON decoding and timeline loading.",
				},
			}
		case 2:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-page-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ID:         fmt.Sprintf("tc-%d", i),
					TurnID:     fmt.Sprintf("turn-%d", i/4),
					CallID:     fmt.Sprintf("call_%d", i),
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:        protocol.ToolDetailShell,
						Command:     "go test -bench=BenchmarkPass9 -benchmem ./packages/client",
						Cwd:         "/workspace/kaji",
						ExitCode:    &exitCode,
						Output:      "PASS\nok  \tgithub.com/yldm-ai/kaji/packages/client\t0.512s\n",
						Description: "Run pass 9 client benchmarks",
					},
				},
			}
		default:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-page-1",
				Epoch:     1,
				Sequence:  int64(i + 1),
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:           protocol.TimelineAssistantMessage,
					ID:             fmt.Sprintf("a-%d", i),
					TurnID:         fmt.Sprintf("turn-%d", i/4),
					Text:           "Completed the timeline fetch decoder pass.\nAll tests pass cleanly.",
					TurnDurationMs: 1420,
					TurnModel:      "claude-opus-4-6",
				},
			}
		}
	}
	resp := protocol.FetchTimelineResponse{
		SessionID:    "se-page-1",
		Epoch:        1,
		Rows:         rows,
		HasMore:      true,
		LastSequence: int64(rowCount),
		Direction:    protocol.TimelineDirectionTail,
		StartCursor:  &protocol.TimelineCursor{Epoch: 1, Seq: 1},
		EndCursor:    &protocol.TimelineCursor{Epoch: 1, Seq: int64(rowCount)},
		HasOlder:     true,
		HasNewer:     false,
	}
	b, err := json.Marshal(resp)
	if err != nil {
		panic(err)
	}
	return b
}

func BenchmarkPass9ClientFetchTimeline_50Rows(b *testing.B) {
	pageData := makeFetchTimelinePageBytes(50)
	cl, tr := connectBenchClient(b, EventHandlers{})
	defer cl.Close()

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case reqFrame := <-tr.writeCh:
				var env struct {
					Payload struct {
						RequestID string `json:"requestId"`
					} `json:"payload"`
				}
				if json.Unmarshal(reqFrame.data, &env) != nil {
					continue
				}
				replyPayload := fmt.Sprintf(`{"type":%q,"requestId":%q,"data":%s}`, protocol.MsgFetchTimelineResp, env.Payload.RequestID, string(pageData))
				wire := fmt.Sprintf(`{"type":"session","payload":%s}`, replyPayload)
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: []byte(wire)}
			}
		}
	}()

	req := protocol.FetchTimelineRequest{SessionID: "se-page-1", Limit: 50, Direction: protocol.TimelineDirectionTail}
	ctx := context.Background()
	b.SetBytes(int64(len(pageData)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cl.FetchTimeline(ctx, req)
		if err != nil || len(res.Rows) != 50 {
			b.Fatalf("FetchTimeline failed: err=%v rows=%d", err, len(res.Rows))
		}
	}
}

func BenchmarkPass9ClientDispatchEvent_TerminalUpdate(b *testing.B) {
	ti := protocol.TerminalInfo{
		ID:             "term-1",
		WorkspaceID:    "ws-1",
		Title:          "zsh — kaji",
		Cwd:            "/workspace/kaji",
		Shell:          "/bin/zsh",
		Rows:           40,
		Cols:           120,
		Slot:           1,
		Active:         true,
		Busy:           true,
		CreatedAt:      time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC),
		Activity:       &protocol.TerminalActivity{State: protocol.TerminalActivityWorking, ChangedAt: 1798365600000},
		CommandRunning: true,
		ProfileID:      "prof-default",
	}
	data, _ := json.Marshal(ti)
	sm := protocol.SessionMessage{Type: protocol.MsgTerminalUpdateEvent, Data: data}
	var got protocol.TerminalInfo
	cl := New(Options{ClientID: "bench"}, EventHandlers{
		OnTerminalUpdate: func(info protocol.TerminalInfo) { got = info },
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchEvent(sm)
	}
	if got.ID != "term-1" {
		b.Fatalf("unexpected terminal: %+v", got)
	}
}

func BenchmarkPass9ClientDispatchEvent_FileUpdate(b *testing.B) {
	fu := protocol.FileUpdatePayload{
		SubscriptionID: "sub-file-42",
		Version: protocol.FileVersion{
			Status:     protocol.FileVersionReady,
			Cwd:        "/workspace/kaji",
			Path:       "packages/daemon/server/watcher.go",
			Size:       23456,
			ModifiedAt: "2026-12-27T11:00:00.123456789Z",
			Revision:   "1798365600123456789:23456:98765",
			Kind:       protocol.FileKindText,
			MimeType:   "text/plain; charset=utf-8",
		},
	}
	data, _ := json.Marshal(fu)
	sm := protocol.SessionMessage{Type: protocol.MsgFileUpdateEvent, Data: data}
	var got protocol.FileUpdatePayload
	cl := New(Options{ClientID: "bench"}, EventHandlers{
		OnFileUpdate: func(ev protocol.FileUpdatePayload) { got = ev },
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchEvent(sm)
	}
	if got.SubscriptionID != "sub-file-42" {
		b.Fatalf("unexpected file update: %+v", got)
	}
}

func BenchmarkPass9ClientDispatchEvent_SessionDeleted(b *testing.B) {
	data := []byte(`{"sessionId":"se-deleted-99"}`)
	sm := protocol.SessionMessage{Type: protocol.MsgSessionDeletedEvent, Data: data}
	var got string
	cl := New(Options{ClientID: "bench"}, EventHandlers{
		OnSessionDeleted: func(id string) { got = id },
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchEvent(sm)
	}
	if got != "se-deleted-99" {
		b.Fatalf("unexpected id: %q", got)
	}
}

func TestPass9ClientFastDecodersParity(t *testing.T) {
	// 1. FetchTimelineResponse parity across rich page, empty rows, retired sequences, and escapes.
	for _, raw := range [][]byte{
		makeFetchTimelinePageBytes(12),
		[]byte(`{"sessionId":"se-empty","epoch":2,"rows":[],"hasMore":false,"lastSequence":0,"retiredSequences":[3,5,8],"foundSequence":4}`),
		[]byte(`{"sessionId":"se-null","epoch":1,"rows":null,"hasMore":false,"lastSequence":0,"startCursor":null,"endCursor":null}`),
		[]byte(`{"sessionId":"se-esc","epoch":1,"rows":[{"sessionId":"se-esc","epoch":1,"sequence":1,"timestamp":"2026-12-27T11:00:00Z","item":{"type":"assistant_message","text":"line1\n\"quoted\"\t\\slash"}}],"hasMore":false,"lastSequence":1}`),
	} {
		var want, got protocol.FetchTimelineResponse
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		if !parseFastFetchTimelineResponse(raw, &got) {
			t.Fatalf("parseFastFetchTimelineResponse returned false for %s", raw)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FetchTimelineResponse mismatch:\n got=%+v\nwant=%+v", got, want)
		}
	}
	// Fallback cases (unicode escape / unknown field) must return false cleanly.
	var fb protocol.FetchTimelineResponse
	if parseFastFetchTimelineResponse([]byte(`{"sessionId":"se-\u0031","epoch":1,"rows":[]}`), &fb) {
		t.Fatal("expected fallback on \\uXXXX escape")
	}

	// 2. TerminalInfo parity.
	exit0 := 0
	for _, ti := range []protocol.TerminalInfo{
		{
			ID: "term-1", WorkspaceID: "ws-1", Title: "zsh \"main\"\n", Cwd: "/repo/kaji", Shell: "/bin/zsh",
			Rows: 40, Cols: 120, Slot: 2, Active: true, Busy: true, ExitCode: &exit0,
			CreatedAt:      time.Date(2026, 12, 27, 9, 0, 0, 500000000, time.UTC),
			Activity:       &protocol.TerminalActivity{State: protocol.TerminalActivityIdle, AttentionReason: protocol.TerminalAttentionNeedsInput, ChangedAt: 1798365600000},
			CommandRunning: true, ProfileID: "prof-1", Named: true,
		},
		{ID: "term-2", WorkspaceID: "ws-2", CreatedAt: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)},
	} {
		raw, _ := json.Marshal(ti)
		var want, got protocol.TerminalInfo
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !parseFastTerminalInfo(raw, &got) {
			t.Fatalf("parseFastTerminalInfo returned false for %s", raw)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("TerminalInfo mismatch:\n got=%+v\nwant=%+v", got, want)
		}
	}

	// 3. FileUpdatePayload parity.
	for _, fu := range []protocol.FileUpdatePayload{
		{
			SubscriptionID: "sub-1",
			Version: protocol.FileVersion{
				Status: protocol.FileVersionReady, Cwd: "/repo/kaji", Path: "a/b/c.go",
				Size: 4096, ModifiedAt: "2026-12-27T11:00:00Z", Revision: "rev-1",
				Kind: protocol.FileKindText, MimeType: "text/plain; charset=utf-8",
			},
		},
		{
			SubscriptionID: "sub-2",
			Version:        protocol.FileVersion{Status: protocol.FileVersionError, Cwd: "/repo", Path: "x", Error: "permission denied"},
		},
	} {
		raw, _ := json.Marshal(fu)
		var want, got protocol.FileUpdatePayload
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !parseFastFileUpdate(raw, &got) {
			t.Fatalf("parseFastFileUpdate returned false for %s", raw)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("FileUpdatePayload mismatch:\n got=%+v\nwant=%+v", got, want)
		}
	}

	// 4. SessionDeleted parity (including case-insensitive key fallback).
	if id, ok := parseFastSessionDeleted([]byte(`{"sessionId":"se-42"}`)); !ok || id != "se-42" {
		t.Fatalf("parseFastSessionDeleted = %q, %v", id, ok)
	}
	if _, ok := parseFastSessionDeleted([]byte(`{"SessionID":"se-42"}`)); ok {
		t.Fatal("expected fallback on non-canonical casing")
	}
}
