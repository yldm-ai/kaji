//go:build !js

package workspace

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// recordingHost is a host that writes down what it is asked and refuses it, except for the types with an answer.
type recordingHost struct {
	url string
	mu  sync.Mutex
	// calls are the requests of each type, and answers what a type gets instead of a refusal; a function answers by the request, with nil for a refusal.
	calls   map[string][]json.RawMessage
	answers map[string]any
	// held are the replies kept back for the types in holding, oldest first.
	holding map[string]bool
	held    map[string][]func(answer any)
	// away has the host take no connection, and conns are those it has. files are what a download hands out by its path.
	away  bool
	conns map[*websocket.Conn]bool
	files map[string][]byte
}

// leave ends the connections and takes no other until comeBack.
func (h *recordingHost) leave(s liveScene) {
	h.mu.Lock()
	h.away = true
	for c := range h.conns {
		go c.CloseNow()
	}
	h.mu.Unlock()
	s.WaitUntil(10*time.Second, func() bool { return s.state.ConnStatus.GetUntracked() != "connected" && s.state.Client() == nil })
	s.Settle()
}

func (h *recordingHost) comeBack(s liveScene) {
	h.mu.Lock()
	h.away = false
	h.mu.Unlock()
	s.state.Reconnect()
	s.WaitUntil(10*time.Second, func() bool { return s.state.ConnStatus.GetUntracked() == "connected" })
	s.Settle()
}

// refusal is the late answer that refuses a held request, with the reason given.
type refusal string

// lateRefusal is the reason refuse gives, which no other request gets, so a test that waits for its toast waits for that very answer.
const lateRefusal = "refused after a while"

// downloads is where a recordingHost writes down the files it is asked for, as requests of a type.
const downloads = "download"

func newRecordingHost(t *testing.T) *recordingHost {
	t.Helper()
	h := &recordingHost{calls: map[string][]json.RawMessage{}, answers: map[string]any{}, holding: map[string]bool{}, held: map[string][]func(any){}, conns: map[*websocket.Conn]bool{}, files: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		away := h.away
		h.mu.Unlock()
		if away {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		h.mu.Lock()
		h.conns[conn] = true
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			delete(h.conns, conn)
			h.mu.Unlock()
		}()
		for {
			kind, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				// A download is written down, and refused unless it is of one of the files.
				if f, err := protocol.DecodeFileTransferFrame(data); err == nil && f.Opcode == protocol.FileOpBegin {
					h.mu.Lock()
					h.calls[downloads] = append(h.calls[downloads], json.RawMessage(f.Payload))
					var asked protocol.FileBeginMeta
					_ = json.Unmarshal(f.Payload, &asked)
					file, ok := h.files[asked.Path]
					h.mu.Unlock()
					answer := func(op protocol.FileTransferOpcode, payload []byte) {
						_ = conn.Write(r.Context(), websocket.MessageBinary, protocol.EncodeFileTransferFrame(op, f.StreamID, payload))
					}
					if !ok {
						answer(protocol.FileOpError, []byte("no such file"))
						continue
					}
					if len(file) > 0 {
						answer(protocol.FileOpChunk, file)
					}
					answer(protocol.FileOpEnd, nil)
				}
				continue
			}
			var env protocol.Envelope
			if json.Unmarshal(data, &env) != nil {
				continue
			}
			var out protocol.Envelope
			switch env.Type {
			case protocol.EnvelopeHello:
				out.Type = protocol.EnvelopeStatus
				out.Payload, _ = json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "host"})
			case protocol.EnvelopePing:
				out.Type, out.Timestamp = protocol.EnvelopePong, env.Timestamp
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil || sm.RequestID == "" {
					continue
				}
				reply := protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: sm.RequestID, Error: "refused"}
				h.mu.Lock()
				h.calls[sm.Type] = append(h.calls[sm.Type], sm.Data)
				if h.holding[sm.Type] {
					h.held[sm.Type] = append(h.held[sm.Type], func(answer any) {
						late := protocol.SessionMessage{Type: "answer", RequestID: sm.RequestID}
						if why, no := answer.(refusal); no {
							late.Type, late.Error = protocol.MsgRPCError, string(why)
						} else {
							late.Data, _ = json.Marshal(answer)
						}
						payload, _ := json.Marshal(late)
						b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
						_ = conn.Write(r.Context(), websocket.MessageText, b)
					})
					h.mu.Unlock()
					continue
				}
				a, ok := h.answers[sm.Type]
				if by, isFunc := a.(func(json.RawMessage) any); isFunc {
					a = by(sm.Data)
					ok = a != nil
				}
				if ok {
					reply.Type, reply.Error = "answer", ""
					reply.Data, _ = json.Marshal(a)
				}
				h.mu.Unlock()
				out.Type = protocol.EnvelopeSession
				out.Payload, _ = json.Marshal(reply)
			default:
				continue
			}
			b, _ := json.Marshal(out)
			if conn.Write(r.Context(), websocket.MessageText, b) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	h.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return h
}

func (h *recordingHost) answer(kind string, with any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers[kind] = with
}

// hold keeps back the replies to requests of a type until release gives them.
func (h *recordingHost) hold(kind string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holding[kind] = true
}

// release answers the held request number i of a type, counted from 0.
func (h *recordingHost) release(kind string, i int, with any) {
	h.mu.Lock()
	reply := h.held[kind][i]
	h.mu.Unlock()
	reply(with)
}

// refuse refuses the held request number i of a type, counted from 0.
func (h *recordingHost) refuse(kind string, i int) { h.release(kind, i, refusal(lateRefusal)) }

func (h *recordingHost) count(kind string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls[kind])
}

func (h *recordingHost) total() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		n += len(c)
	}
	return n
}

// liveScene is a part of the desktop's workspace on a recordingHost.
type liveScene struct {
	*nsgotest.App
	state *state.AppState
}

// startLive is page on the workspace w of a recordingHost. prepare gives the host the answers it needs from the first request on.
func startLive(t *testing.T, page func(*core.Scope, *state.AppState) core.Node, prepare ...func(*recordingHost)) (liveScene, *recordingHost) {
	t.Helper()
	h := newRecordingHost(t)
	for _, p := range prepare {
		p(h)
	}
	var s liveScene
	s.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		s.state = state.NewAppState(cx, state.BootOptions{DaemonURL: h.url, SkipFirstRun: true})
		return page(cx, s.state)
	}, nsgotest.Size(900, 844), nsgotest.Environment(core.Environment{Locale: "en"}))
	s.WaitUntil(10*time.Second, func() bool { return s.state.ConnStatus.GetUntracked() == "connected" })
	// What the app loads on connecting replaces what a test puts in its place, so it has to be over first.
	n, since := 0, time.Now()
	s.WaitUntil(20*time.Second, func() bool {
		if now := h.total(); now != n {
			n, since = now, time.Now()
		}
		return n > 0 && time.Since(since) > 300*time.Millisecond
	})
	s.state.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Fix the login", Cwd: "/work"}})
	s.state.SelectedWorkspaceID.Set("w")
	s.Settle()
	return s, h
}
