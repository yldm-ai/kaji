//go:build !js

// Package modalstest starts the hosts that the tests of the dialogs and of their phone sheets both need.
package modalstest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mount builds the dialogs that a test is about, in the form it wants.
type Mount func(cx *core.Scope, app *state.AppState) core.Node

// StartRefusing mounts a dialog in its form for idiom, on a host that refuses requests of type kind once release has a value for each. asked counts them. listed are the sessions of other apps that the host offers for import.
func StartRefusing(t *testing.T, idiom core.Idiom, kind string, dialog Mount, listed ...protocol.ProviderSessionSummary) (app *nsgotest.App, st *state.AppState, release chan struct{}, asked *atomic.Int32) {
	t.Helper()
	return StartAnswering(t, idiom, kind, protocol.SessionMessage{Type: protocol.MsgRPCError, Error: "the host says no"}, dialog, listed...)
}

// StartAnswering is StartRefusing on a host that gives those requests answer.
func StartAnswering(t *testing.T, idiom core.Idiom, kind string, answer protocol.SessionMessage, dialog Mount, listed ...protocol.ProviderSessionSummary) (app *nsgotest.App, st *state.AppState, release chan struct{}, asked *atomic.Int32) {
	t.Helper()
	release, asked = make(chan struct{}, 8), new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(typ protocol.EnvelopeType, payload any) {
			raw, _ := jsonv2.Marshal(payload, jsonv1.DefaultOptionsV1())
			b, _ := jsonv2.Marshal(protocol.Envelope{Type: typ, Payload: raw}, jsonv1.DefaultOptionsV1())
			_ = conn.Write(r.Context(), websocket.MessageText, b)
		}
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			var req protocol.SessionMessage
			if jsonv2.Unmarshal(raw, &env, jsonv1.DefaultOptionsV1()) != nil {
				continue
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "refusing-host"})
			case protocol.EnvelopeSession:
				if jsonv2.Unmarshal(env.Payload, &req, jsonv1.DefaultOptionsV1()) != nil {
					continue
				}
				if req.Type != kind {
					data := []byte("null")
					if req.Type == protocol.MsgFetchProviderSessionsReq {
						data, _ = jsonv2.Marshal(listed, jsonv1.DefaultOptionsV1())
					}
					send(protocol.EnvelopeSession, protocol.SessionMessage{Type: strings.TrimSuffix(req.Type, "request") + "response", RequestID: req.RequestID, Data: data})
					continue
				}
				asked.Add(1)
				go func() {
					select {
					case <-release:
						reply := answer
						reply.RequestID = req.RequestID
						send(protocol.EnvelopeSession, reply)
					case <-r.Context().Done():
					}
				}()
			}
		}
	}))
	t.Cleanup(srv.Close)
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{dialog(cx, st)}}
	}, nsgotest.Size(1100, 860), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	// What the app reads on connecting replaces what a test puts in its place, so it has to be there first.
	app.WaitUntil(10*time.Second, func() (read bool) {
		st.Scope.Untrack(func() { read = st.ConnStatus.Get() == "connected" && st.ConfigKnown() })
		return read
	})
	return app, st, release, asked
}
