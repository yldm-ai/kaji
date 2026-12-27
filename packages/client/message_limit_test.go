//go:build !js

package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon ends a connection that brings a message above its limit, and everything else under way on it would fail too.
func TestARequestAboveTheLimitLeavesTheConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(16 << 20)
		send := func(kind protocol.EnvelopeType, payload any) {
			raw, _ := json.Marshal(payload)
			frame, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
			_ = conn.Write(r.Context(), websocket.MessageText, frame)
		}
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var in struct {
				Type    protocol.EnvelopeType
				Payload struct{ RequestID string }
			}
			_ = json.Unmarshal(data, &in)
			switch in.Type {
			case protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion})
			case protocol.EnvelopeSession:
				send(protocol.EnvelopeSession, protocol.SessionMessage{Type: "done", RequestID: in.Payload.RequestID})
			}
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := New(Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, EventHandlers{})
	defer cl.Close()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	// 12 MiB of a recording are 16 MiB as base64, and the rest of the message comes on top.
	req := protocol.SpeechTranscribeRequest{AudioBase64: strings.Repeat("A", 16<<20)}
	if err := cl.Call(ctx, protocol.MsgSpeechTranscribeReq, req, nil); err == nil || !strings.Contains(err.Error(), "at most 16") {
		t.Errorf("a request above the limit = %v", err)
	} else if errors.Is(err, ErrConnectionLost) {
		t.Errorf("a request above the limit counts as a lost connection, after which callers send it again: %v", err)
	}
	req.AudioBase64 = strings.Repeat("A", 15<<20)
	if err := cl.Call(ctx, protocol.MsgSpeechTranscribeReq, req, nil); err != nil {
		t.Errorf("the next request, within the limit = %v", err)
	}
}
