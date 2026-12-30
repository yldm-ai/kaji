package client

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func wrapSessionEventWire(b testing.TB, msgType string, data []byte) []byte {
	b.Helper()
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: msgType, Data: data})
	if err != nil {
		b.Fatal(err)
	}
	wire, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		b.Fatal(err)
	}
	return wire
}

func benchReadLoopEvent(b *testing.B, wire []byte, makeHandlers func(onEvent func()) EventHandlers) {
	b.Helper()
	done := make(chan struct{}, 1)
	var count, target int
	cl, tr := connectBenchClient(b, makeHandlers(func() {
		count++
		if count == target {
			done <- struct{}{}
		}
	}))
	defer cl.Close()

	b.SetBytes(int64(len(wire)))
	b.ReportAllocs()
	b.ResetTimer()
	target = b.N
	count = 0
	if b.N > 0 {
		go func() {
			for range b.N {
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: wire}
			}
		}()
		<-done
	}
	b.StopTimer()
}

func BenchmarkPass19ReadLoopDispatch_WorkspaceUpdate(b *testing.B) {
	wire := wrapSessionEventWire(b, protocol.MsgWorkspaceUpdateEvent, samplePass10WorkspaceJSON(b))
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnWorkspaceUpdate: func(w protocol.Workspace) {
				if w.ID == "" {
					b.Fatal("empty workspace id")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19ReadLoopDispatch_SessionUpdate(b *testing.B) {
	wire := wrapSessionEventWire(b, protocol.MsgSessionUpdateEvent, samplePass10SessionSnapshotJSON(b))
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnSessionUpdate: func(s protocol.SessionSnapshot) {
				if s.ID == "" {
					b.Fatal("empty session id")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19ReadLoopDispatch_CheckoutStatus(b *testing.B) {
	wire := wrapSessionEventWire(b, protocol.MsgCheckoutStatusEvent, samplePass10CheckoutStatusEventJSON(b))
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnCheckoutStatus: func(cwd string, _ protocol.CheckoutStatus) {
				if cwd == "" {
					b.Fatal("empty cwd")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19ReadLoopDispatch_TerminalUpdate(b *testing.B) {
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
		CreatedAt:      time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC),
		Activity:       &protocol.TerminalActivity{State: protocol.TerminalActivityWorking, ChangedAt: 1798365600000},
		CommandRunning: true,
		ProfileID:      "prof-default",
	}
	raw, _ := json.Marshal(ti)
	wire := wrapSessionEventWire(b, protocol.MsgTerminalUpdateEvent, raw)
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnTerminalUpdate: func(info protocol.TerminalInfo) {
				if info.ID == "" {
					b.Fatal("empty terminal id")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19ReadLoopDispatch_FileUpdate(b *testing.B) {
	fu := protocol.FileUpdatePayload{
		SubscriptionID: "sub-file-42",
		Version: protocol.FileVersion{
			Status:     protocol.FileVersionReady,
			Cwd:        "/workspace/kaji",
			Path:       "packages/client/client.go",
			Size:       23456,
			ModifiedAt: "2026-12-30T05:00:00Z",
			Revision:   "1798365600:23456:98765",
			Kind:       protocol.FileKindText,
			MimeType:   "text/plain; charset=utf-8",
		},
	}
	raw, _ := json.Marshal(fu)
	wire := wrapSessionEventWire(b, protocol.MsgFileUpdateEvent, raw)
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnFileUpdate: func(ev protocol.FileUpdatePayload) {
				if ev.SubscriptionID == "" {
					b.Fatal("empty sub id")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19ReadLoopDispatch_SessionDeleted(b *testing.B) {
	wire := wrapSessionEventWire(b, protocol.MsgSessionDeletedEvent, []byte(`{"sessionId":"se-deleted-99"}`))
	benchReadLoopEvent(b, wire, func(onEvent func()) EventHandlers {
		return EventHandlers{
			OnSessionDeleted: func(id string) {
				if id == "" {
					b.Fatal("empty session id")
				}
				onEvent()
			},
		}
	})
}

func BenchmarkPass19DispatchBinary_FileChunk256KB(b *testing.B) {
	cl := New(Options{ClientID: "bench-file"}, EventHandlers{})
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 8)}
	cl.fileStreams[7] = fs
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16*1024) // 256 KiB
	frame := protocol.EncodeFileTransferFrame(protocol.FileOpChunk, 7, payload)

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cl.dispatchBinary(frame)
		got := <-fs.ch
		if got.StreamID != 7 || len(got.Payload) != len(payload) {
			b.Fatalf("unexpected frame: sid=%d len=%d", got.StreamID, len(got.Payload))
		}
	}
}

func TestPass19ReadLoopInlineEventsParity(t *testing.T) {
	gotCh := make(chan string, 16)
	tr := newBenchMemTransport(64)
	cl := New(Options{
		ClientID: "test-inline",
		Dialer: func(_ context.Context) (relay.Transport, error) {
			return tr, nil
		},
	}, EventHandlers{
		OnProjectUpdate:   func(p protocol.Project) { gotCh <- "project:" + p.ID },
		OnWorkspaceUpdate: func(w protocol.Workspace) { gotCh <- "ws:" + w.ID },
		OnLabelUpdate:     func(l protocol.WorkspaceLabel) { gotCh <- "lbl:" + l.ID },
		OnSessionUpdate:   func(s protocol.SessionSnapshot) { gotCh <- "sess:" + s.ID },
		OnSessionDeleted:  func(id string) { gotCh <- "del:" + id },
		OnTerminalUpdate:  func(ti protocol.TerminalInfo) { gotCh <- "term:" + ti.ID },
		OnFileUpdate:      func(fu protocol.FileUpdatePayload) { gotCh <- "file:" + fu.SubscriptionID },
		OnCheckoutStatus:  func(cwd string, st protocol.CheckoutStatus) { gotCh <- "co:" + cwd + ":" + st.Branch },
	})
	infoPayload, _ := json.Marshal(protocol.ServerInfoPayload{
		Status:             "server_info",
		ServerID:           "srv-1",
		ProtocolVersion:    protocol.ProtocolVersion,
		MinProtocolVersion: protocol.MinProtocolVersion,
	})
	infoEnv, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: infoPayload})
	go func() {
		<-tr.writeCh
		tr.readCh <- benchFrame{typ: websocket.MessageText, data: infoEnv}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	frames := []struct {
		wire []byte
		want string
	}{
		{wrapSessionEventWire(t, protocol.MsgProjectUpdateEvent, []byte(`{"id":"p-1"}`)), "project:p-1"},
		{wrapSessionEventWire(t, protocol.MsgWorkspaceUpdateEvent, []byte(`{"id":"w-1"}`)), "ws:w-1"},
		{wrapSessionEventWire(t, protocol.MsgLabelUpdateEvent, []byte(`{"id":"l-1"}`)), "lbl:l-1"},
		{wrapSessionEventWire(t, protocol.MsgSessionUpdateEvent, []byte(`{"id":"s-1"}`)), "sess:s-1"},
		{wrapSessionEventWire(t, protocol.MsgSessionDeletedEvent, []byte(`{"sessionId":"s-2"}`)), "del:s-2"},
		{wrapSessionEventWire(t, protocol.MsgTerminalUpdateEvent, []byte(`{"id":"t-1"}`)), "term:t-1"},
		{wrapSessionEventWire(t, protocol.MsgFileUpdateEvent, []byte(`{"subscriptionId":"sub-1"}`)), "file:sub-1"},
		{wrapSessionEventWire(t, protocol.MsgCheckoutStatusEvent, []byte(`{"cwd":"/repo","status":{"branch":"main"}}`)), "co:/repo:main"},
		// Out-of-order JSON keys ("data" before "type") must fall back to dispatchEvent cleanly.
		{[]byte(`{"type":"session","payload":{"data":{"id":"w-2"},"type":"` + protocol.MsgWorkspaceUpdateEvent + `"}}`), "ws:w-2"},
		{[]byte(`{"type":"session","payload":{"data":{"sessionId":"s-3"},"type":"` + protocol.MsgSessionDeletedEvent + `"}}`), "del:s-3"},
	}

	for _, f := range frames {
		tr.readCh <- benchFrame{typ: websocket.MessageText, data: f.wire}
	}
	for _, f := range frames {
		select {
		case got := <-gotCh:
			if got != f.want {
				t.Fatalf("got %q, want %q", got, f.want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q", f.want)
		}
	}
}
