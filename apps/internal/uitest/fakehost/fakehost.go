//go:build !js

// Package fakehost is a computer whose answers a test writes, for the pages that ask one.
package fakehost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Host answers each type of request with what the test wrote for it. What it has no answer for gets an empty one.
type Host struct {
	mu      sync.Mutex
	answers map[string]func(json.RawMessage) (any, string)
	asked   map[string][]json.RawMessage
	pushes  []func(protocol.Envelope)
}

// App is a page connected to a Host.
type App struct {
	*nsgotest.App
	State *state.AppState
	Host  *Host
}

// Code is the code of an error, returned beside its text in place of a value.
type Code string

// Answer has the host answer requests of type kind with what f returns, a value or an error. f may wait, which does not hold the other answers up.
func (h *Host) Answer(kind string, f func(json.RawMessage) (any, string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers[kind] = f
}

// Always has the host answer requests of type kind with v.
func (h *Host) Always(kind string, v any) {
	h.Answer(kind, func(json.RawMessage) (any, string) { return v, "" })
}

// Got are the requests of type kind the host was sent.
func (h *Host) Got(kind string) []json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked[kind])
}

// Push sends v to the app as a message of type kind that nothing asked for.
func (h *Host) Push(kind string, v any) {
	data, _ := protocol.MarshalSessionPayload(v)
	payload, _ := json.Marshal(protocol.SessionMessage{Type: kind, Data: data})
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, send := range h.pushes {
		send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
	}
}

func (h *Host) serve(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	send := func(env protocol.Envelope) {
		b, _ := json.Marshal(env)
		_ = conn.Write(r.Context(), websocket.MessageText, b)
	}
	h.mu.Lock()
	h.pushes = append(h.pushes, send)
	h.mu.Unlock()
	for {
		_, raw, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var env protocol.Envelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		switch env.Type {
		case protocol.EnvelopeHello:
			h.mu.Lock()
			hasIcons := h.answers[protocol.MsgProjectIconReq] != nil
			h.mu.Unlock()
			info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake-host", Features: protocol.ServerFeatures{ProjectIcons: hasIcons}})
			send(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
		case protocol.EnvelopePing:
			send(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
		case protocol.EnvelopeSession:
			var req protocol.SessionMessage
			if json.Unmarshal(env.Payload, &req) != nil {
				continue
			}
			h.mu.Lock()
			h.asked[req.Type] = append(h.asked[req.Type], req.Data)
			f := h.answers[req.Type]
			h.mu.Unlock()
			go func() {
				out, fail := any(map[string]any{}), ""
				if f != nil {
					out, fail = f(req.Data)
				}
				resp := protocol.SessionMessage{Type: strings.TrimSuffix(req.Type, "request") + "response", RequestID: req.RequestID}
				if fail != "" {
					resp.Type, resp.Error = protocol.MsgRPCError, fail
					if code, ok := out.(Code); ok {
						resp.Code = string(code)
					}
				} else {
					resp.Data, _ = protocol.MarshalSessionPayload(out)
				}
				payload, _ := json.Marshal(resp)
				send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
			}()
		}
	}
}

// Start mounts page and the app's messages in a wide window, on a host with one project, "kaji", that answers as ready says, which may be nil.
func Start(t *testing.T, ready func(*Host), page func(*core.Scope, *state.AppState) core.Node, opts ...nsgotest.Option) *App {
	t.Helper()
	h := &Host{answers: map[string]func(json.RawMessage) (any, string){}, asked: map[string][]json.RawMessage{}}
	h.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}}})
	h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{})
	h.Always(protocol.MsgProvidersListReq, []protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady}})
	h.Always(protocol.MsgStudioStaffReq, []protocol.StudioEmployee{})
	if ready != nil {
		ready(h)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(srv.Close)
	a := &App{Host: h}
	a.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.State = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{page(cx, a.State)}},
			ui.Toasts{Toaster: a.State.Toasts},
		}}
	}, append([]nsgotest.Option{nsgotest.Size(1100, 2400), nsgotest.Environment(core.Environment{Locale: "en"})}, opts...)...)
	// What the app reads on connecting replaces what a test puts in its place, so it has to be there first.
	a.WaitUntil(10*time.Second, func() bool {
		return a.State.ConnStatus.GetUntracked() == "connected" && len(a.State.Projects.GetUntracked()) == 1 && len(a.State.Providers.GetUntracked()) == 1
	})
	a.Settle()
	return a
}

// RealTime starts the app's clock at the time it is.
func RealTime() nsgotest.Option { return nsgotest.Clock(core.NewManualClock(time.Now())) }

// SetClock puts the host's clock ahead of this computer's, which the app learns from a session that changes there. The app needs the real time for it, which RealTime gives.
func (a *App) SetClock(ahead time.Duration) {
	change := func(sequence int64) {
		a.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "clock", Sequence: sequence, UpdatedAt: time.Now().Add(ahead)})
	}
	change(1)
	a.WaitUntil(5*time.Second, func() bool {
		return core.Untracked(a.State.Scope, func() bool { return a.State.Session("clock") != nil })
	})
	change(2)
	a.WaitUntil(5*time.Second, func() bool {
		now := time.Now()
		return core.Untracked(a.State.Scope, func() time.Time { return a.State.HostTime(now) }).Sub(now).Round(time.Minute) == ahead
	})
}
