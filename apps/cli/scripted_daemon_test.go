//go:build !js

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scriptedReply answers a request by what it asks for.
type scriptedReply func(req json.RawMessage) (any, error)

// noReply ends the connection without an answer, as a daemon that crashed while it worked on the request does.
type noReply struct{}

// eventsFirst sends events before the answer. The connection ends a while after it, so that a command that still waits for an event fails.
type eventsFirst struct {
	events []protocol.SessionMessage
	reply  any
}

// noNextDaemon has commands that would go on with the next daemon give up soon.
func noNextDaemon(t *testing.T) {
	patient := cmdutil.DaemonReturn
	cmdutil.DaemonReturn = 1500 * time.Millisecond
	t.Cleanup(func() { cmdutil.DaemonReturn = patient })
}

// startScriptedDaemon answers each request type with a fixed reply or a scriptedReply, as often as it is asked, and drops the connection right after it answered the request named last, as a daemon that crashed does.
func startScriptedDaemon(t *testing.T, last string, replies map[string]any) string {
	t.Helper()
	for _, name := range []string{"KAJI_HOST", "KAJI_HOME", "KAJI_SESSION_ID", "KAJI_WORKSPACE_ID"} {
		t.Setenv(name, "")
	}
	noNextDaemon(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(typ protocol.EnvelopeType, payload any) {
			data, err := json.Marshal(payload)
			if err != nil {
				t.Error(err)
				return
			}
			frame, _ := json.Marshal(protocol.Envelope{Type: typ, Payload: data})
			_ = conn.Write(r.Context(), websocket.MessageText, frame)
		}
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			if err := json.Unmarshal(data, &env); err != nil {
				t.Error(err)
				return
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion, Features: protocol.ServerFeatures{ControlCenter: true, Loops: true, SwarmStatus: true, SwarmMessages: true, BotChats: true, SideChatMessageID: true, TaskLedger: true, TaskBoard: true}})
			case protocol.EnvelopeSession:
				var req protocol.SessionMessage
				if err := json.Unmarshal(env.Payload, &req); err != nil {
					t.Error(err)
					return
				}
				res := protocol.SessionMessage{Type: strings.TrimSuffix(req.Type, "request") + "response", RequestID: req.RequestID}
				reply, ok := replies[req.Type]
				var err error
				if answer, isFunc := reply.(scriptedReply); isFunc {
					reply, err = answer(req.Data)
				}
				if _, gone := reply.(noReply); gone {
					return
				}
				if first, isFirst := reply.(eventsFirst); isFirst {
					for _, ev := range first.events {
						send(protocol.EnvelopeSession, ev)
					}
					reply = first.reply
					time.AfterFunc(5*time.Second, func() { _ = conn.CloseNow() })
				}
				if err != nil {
					res.Type, res.Error = protocol.MsgRPCError, err.Error()
				} else if ok {
					res.Data, _ = json.Marshal(reply)
				} else {
					res.Type, res.Error = protocol.MsgRPCError, "unexpected request "+req.Type
				}
				send(protocol.EnvelopeSession, res)
				if req.Type == last {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}
