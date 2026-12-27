//go:build (darwin && !ios) || windows || (linux && !android)

package office

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeGoogleDaemonState struct {
	mu          sync.Mutex
	features    protocol.ServerFeatures
	status      protocol.GoogleWorkStatusResponse
	statusCalls atomic.Int32
	// answer, when set, is asked for the reply to every other request. It may wait, and an error is a refusal.
	answer func(kind string) any
	// hold, when set, keeps the status back until it is closed.
	hold chan struct{}
}

func startFakeGoogleDaemon(t *testing.T, st *fakeGoogleDaemonState) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		sendEnv := func(env protocol.Envelope) {
			b, _ := json.Marshal(env)
			_ = conn.Write(ctx, websocket.MessageText, b)
		}
		sendReply := func(respType, reqID string, data any, code, errMsg string) {
			sm := protocol.SessionMessage{Type: respType, RequestID: reqID, Code: code, Error: errMsg}
			if errMsg != "" {
				sm.Type = protocol.MsgRPCError
			}
			if data != nil {
				sm.Data, _ = protocol.MarshalSessionPayload(data)
			}
			raw, _ := json.Marshal(sm)
			sendEnv(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: raw})
		}
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(raw, &env) != nil {
				continue
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				st.mu.Lock()
				feats := st.features
				st.mu.Unlock()
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake-google", Features: feats})
				sendEnv(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
			case protocol.EnvelopePing:
				sendEnv(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
			case protocol.EnvelopeSession:
				var sm protocol.SessionMessage
				if json.Unmarshal(env.Payload, &sm) != nil {
					continue
				}
				switch sm.Type {
				case protocol.MsgGoogleWorkStatusReq:
					st.statusCalls.Add(1)
					if st.hold != nil {
						<-st.hold
					}
					st.mu.Lock()
					resp := st.status
					st.mu.Unlock()
					sendReply(protocol.MsgGoogleWorkStatusResp, sm.RequestID, resp, "", "")
				default:
					go func() {
						var out any = map[string]any{}
						if st.answer != nil {
							out = st.answer(sm.Type)
						}
						if err, refused := out.(error); refused {
							sendReply("", sm.RequestID, nil, protocol.GoogleWorkErrFailed, err.Error())
							return
						}
						sendReply(strings.TrimSuffix(sm.Type, ".request")+".response", sm.RequestID, out, "", "")
					}()
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// startGooglePanel mounts the Google panel on a computer whose client is imported.
func startGooglePanel(t *testing.T, st *fakeGoogleDaemonState) (*nsgotest.App, *state.AppState) {
	t.Helper()
	st.features.GoogleWork = true
	st.status = protocol.GoogleWorkStatusResponse{ClientID: "client"}
	url := startFakeGoogleDaemon(t, st)
	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{googleWorkspace(cx, appState, func() {})}}
	}, nsgotest.Size(540, 700), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitFor("id:google-connect", 5*time.Second)
	return app, appState
}

// TestGoogleConnectionGivenUpOpensNoPage stops connecting before the host names the page to open.
func TestGoogleConnectionGivenUpOpensNoPage(t *testing.T) {
	started, release, canceled := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
	app, _ := startGooglePanel(t, &fakeGoogleDaemonState{answer: func(kind string) any {
		switch kind {
		case protocol.MsgGoogleWorkConnectStartReq:
			started <- struct{}{}
			<-release
			return protocol.GoogleWorkConnectStartResponse{FlowID: "flow", AuthURL: "https://accounts.example.org/start"}
		case protocol.MsgGoogleWorkConnectCancelReq:
			canceled <- struct{}{}
		}
		return map[string]any{}
	}})
	app.Press("id:google-connect")
	<-started
	app.Press("id:google-stop")
	app.WaitFor("id:google-connect", 5*time.Second)
	close(release)
	told := false
	for deadline := time.Now().Add(5 * time.Second); !told && len(app.OpenedURLs) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		app.Settle()
		select {
		case <-canceled:
			told = true
		default:
		}
	}
	if len(app.OpenedURLs) > 0 {
		t.Fatalf("opened %v after the user gave up", app.OpenedURLs)
	}
	if !told {
		t.Error("the host was not told that nobody waits for the connection")
	}
}

// TestGooglePanelCanBeLeftOffline loses the computer while the panel reads the account from it.
func TestGooglePanelCanBeLeftOffline(t *testing.T) {
	app, appState := startGooglePanel(t, &fakeGoogleDaemonState{})
	slow := &fakeGoogleDaemonState{features: protocol.ServerFeatures{GoogleWork: true}, hold: make(chan struct{})}
	url := startFakeGoogleDaemon(t, slow)
	t.Cleanup(func() { close(slow.hold) })
	appState.ConnectHost(state.HostEntry{ID: "slow", Name: "Slow", URL: url})
	app.WaitUntil(5*time.Second, func() bool { return slow.statusCalls.Load() > 0 })
	appState.ConnectHost(state.HostEntry{ID: "gone", Name: "Gone", URL: "ws://127.0.0.1:1/ws"})
	app.WaitFor("id:google-back", 5*time.Second)
}

// TestRefusedMailKeepsItsDraft sends a mail that the host refuses first and takes then.
func TestRefusedMailKeepsItsDraft(t *testing.T) {
	var refuse atomic.Bool
	refuse.Store(true)
	var sends atomic.Int32
	st := &fakeGoogleDaemonState{answer: func(kind string) any {
		switch kind {
		case protocol.MsgGoogleWorkRecentReq:
			return protocol.GoogleWorkRecentResponse{}
		case protocol.MsgGoogleWorkMailDraftReq:
			return protocol.GoogleWorkMailDraftResponse{Draft: protocol.GoogleWorkDraft{ID: "d", Version: "1", Account: "ceo@example.org", To: "team@example.org", Subject: "Progress", Body: "All rooms are open"}}
		case protocol.MsgGoogleWorkMailReviewReq:
			return protocol.GoogleWorkMailReviewResponse{OK: true}
		case protocol.MsgGoogleWorkMailSendReq:
			sends.Add(1)
			if refuse.Load() {
				return errors.New("no answer from Google")
			}
			return protocol.GoogleWorkMailSendResponse{Sent: true}
		}
		return map[string]any{}
	}}
	app, appState := startGooglePanel(t, st)
	st.mu.Lock()
	st.status = protocol.GoogleWorkStatusResponse{Connected: true, Email: "ceo@example.org", Access: protocol.GoogleWorkAccess{Mail: true}}
	st.mu.Unlock()
	appState.Scope.Post(func() { appState.ConnGen.Set(appState.ConnGen.GetUntracked() + 1) })
	app.WaitFor("id:google-Gmail", 5*time.Second)
	app.Press("id:google-Gmail")
	app.WaitFor("id:google-new", 5*time.Second)
	app.Press("id:google-new")
	app.Type("id:google-to", "team@example.org")
	app.Type("id:google-subject", "Progress")
	app.Type("id:google-body", "All rooms are open")
	app.Press("id:google-save")
	app.WaitFor("id:google-review", 5*time.Second)
	app.Press("id:google-review")
	app.WaitFor("id:google-send", 5*time.Second)
	app.Press("id:google-send")
	app.WaitFor("id:google-new", 5*time.Second)
	if !app.Exists("id:google-review") {
		t.Fatal("the mail is gone although the host refused to send it")
	}
	if app.Exists("id:google-send") {
		t.Fatal("the mail can be sent again before the host has checked its draft")
	}
	refuse.Store(false)
	app.Press("id:google-review")
	app.WaitFor("id:google-send", 5*time.Second)
	if !app.Exists("text:All rooms are open") {
		t.Fatal("the draft lost its text")
	}
	app.Press("id:google-send")
	app.WaitFor("text:Email sent", 5*time.Second)
	if app.Exists("id:google-review") {
		t.Error("the sent mail can be sent once more")
	}
	if n := sends.Load(); n != 2 {
		t.Errorf("the host was asked to send %d times, want 2", n)
	}
}

func TestStudioGoogleCapabilityAndConnGenRefresh(t *testing.T) {
	// 1. Daemon without Features.GoogleWork shows unavailable state and fires 0 googlework.status RPCs.
	legacy := &fakeGoogleDaemonState{features: protocol.ServerFeatures{GoogleWork: false}}
	legacyURL := startFakeGoogleDaemon(t, legacy)

	modern := &fakeGoogleDaemonState{
		features: protocol.ServerFeatures{GoogleWork: true},
		status: protocol.GoogleWorkStatusResponse{
			Connected: true,
			Email:     "ceo@example.org",
			Access:    protocol.GoogleWorkAccess{Files: true},
		},
	}
	modernURL := startFakeGoogleDaemon(t, modern)

	var appState *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		appState = state.NewAppState(cx, state.BootOptions{DaemonURL: legacyURL, SkipFirstRun: true})
		return core.View{
			Style:    core.Style{FlexGrow: 1, Padding: core.All(18), Background: core.RGB(0x13263d)},
			Children: []core.Node{googleWorkspace(cx, appState, func() {})},
		}
	}, nsgotest.Size(540, 460), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))

	app.WaitFor("id:google-unsupported", 5*time.Second)
	if got := legacy.statusCalls.Load(); got != 0 {
		t.Fatalf("expected 0 googlework.status RPCs against unsupported daemon, got %d", got)
	}

	// 2. Switching to a capable daemon triggers GoogleWorkStatus immediately and shows the account.
	appState.ConnectHost(state.HostEntry{ID: "local", Name: "Local", URL: modernURL, IsLocal: true})
	app.WaitFor("text:ceo@example.org", 5*time.Second)
	before := modern.statusCalls.Load()
	if before < 1 {
		t.Fatal("expected googlework.status RPC after connecting to capable daemon")
	}

	// 3. A fast hot-swap (ConnGen bump while ConnStatus stays "connected") re-queries GoogleWorkStatus immediately.
	modern.mu.Lock()
	modern.status = protocol.GoogleWorkStatusResponse{
		Connected: true,
		Email:     "ops@example.org",
		Access:    protocol.GoogleWorkAccess{Files: true, Mail: true},
	}
	modern.mu.Unlock()
	appState.Scope.Post(func() {
		appState.ConnGen.Set(appState.ConnGen.GetUntracked() + 1)
	})
	app.WaitFor("text:ops@example.org", 5*time.Second)
	if modern.statusCalls.Load() <= before {
		t.Fatalf("expected GoogleWorkStatus re-query on ConnGen bump: before=%d after=%d", before, modern.statusCalls.Load())
	}
}
