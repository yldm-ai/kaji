//go:build !js

package modals

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startRefusing mounts a dialog in its form for idiom, on a host that refuses requests of type kind once release has a value for each. asked counts them. listed are the sessions of other apps that the host offers for import.
func startRefusing(t *testing.T, idiom core.Idiom, kind string, dialog func(*core.Scope, *state.AppState) core.Node, listed ...protocol.ProviderSessionSummary) (app *nsgotest.App, st *state.AppState, release chan struct{}, asked *atomic.Int32) {
	t.Helper()
	return startAnswering(t, idiom, kind, protocol.SessionMessage{Type: protocol.MsgRPCError, Error: "the host says no"}, dialog, listed...)
}

// startAnswering is startRefusing on a host that gives those requests answer.
func startAnswering(t *testing.T, idiom core.Idiom, kind string, answer protocol.SessionMessage, dialog func(*core.Scope, *state.AppState) core.Node, listed ...protocol.ProviderSessionSummary) (app *nsgotest.App, st *state.AppState, release chan struct{}, asked *atomic.Int32) {
	t.Helper()
	release, asked = make(chan struct{}, 8), new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(typ protocol.EnvelopeType, payload any) {
			raw, _ := json.Marshal(payload)
			b, _ := json.Marshal(protocol.Envelope{Type: typ, Payload: raw})
			_ = conn.Write(r.Context(), websocket.MessageText, b)
		}
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			var req protocol.SessionMessage
			if json.Unmarshal(raw, &env) != nil {
				continue
			}
			switch env.Type {
			case protocol.EnvelopeHello:
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "refusing-host"})
			case protocol.EnvelopeSession:
				if json.Unmarshal(env.Payload, &req) != nil {
					continue
				}
				if req.Type != kind {
					data := json.RawMessage("null")
					if req.Type == protocol.MsgFetchProviderSessionsReq {
						data, _ = json.Marshal(listed)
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
		if idiom == core.IdiomPhone {
			sheetViews.Provide(cx, sheetui.New())
		}
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{dialog(cx, st)}}
	}, nsgotest.Size(1100, 860), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	app.WaitUntil(10*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
	return app, st, release, asked
}

// pressTwice presses what selector names, and once more if that still takes a press.
func pressTwice(app *nsgotest.App, selector string) {
	app.Press(selector)
	if app.Enabled(selector) {
		app.Press(selector)
	}
}

// TestNewBotGroupKeepsWhatARefusalLeft fills the form, has the host refuse it, and finds the form as it was.
func TestNewBotGroupKeepsWhatARefusalLeft(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, release, asked := startRefusing(t, idiom, protocol.MsgBotGroupUpsertReq, newBotGroupDialog)
			st.Bots.NewBotGroupOpen.Set(true)
			app.WaitFor("id:new-bot-group-name", 3*time.Second)
			app.Type("id:new-bot-group-name", "Reviewers")
			app.Type("id:new-bot-group-desc", "Reads every change")
			pressTwice(app, "id:new-bot-group-submit")
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return !st.Bots.Busy.GetUntracked() && app.Enabled("id:new-bot-group-submit") })
			app.Settle()
			if name, desc := app.Find("id:new-bot-group-name").Text, app.Find("id:new-bot-group-desc").Text; name != "Reviewers" || desc != "Reads every change" {
				t.Errorf("after the refusal the form reads %q and %q", name, desc)
			}
			if n := asked.Load(); n != 1 {
				t.Errorf("two presses asked for %d groups", n)
			}
		})
	}
}

// TestImportListsLocalTimesAndImportsOnce shows a session saved in another time zone, whose time only the desktop spells out, and presses Import twice.
func TestImportListsLocalTimesAndImportsOnce(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			at := time.Date(2026, time.March, 4, 12, 30, 0, 0, time.Local)
			_, offset := at.Zone()
			app, st, release, asked := startRefusing(t, idiom, protocol.MsgCreateSessionReq, importSessionDialog, protocol.ProviderSessionSummary{Provider: "codex", ProviderSessionID: "s", Cwd: "/work", Title: "Fix the login", UpdatedAt: at.In(time.FixedZone("elsewhere", offset-5*3600))})
			st.ImportSessionOpen.Set(true)
			app.WaitFor("text:Fix the login", 3*time.Second)
			if idiom == core.IdiomDesktop {
				app.WaitFor("text:2026-03-04 12:30", 3*time.Second)
			}
			const press = "id:import-session-codex:s"
			pressTwice(app, press)
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return app.Enabled(press) })
			app.Settle()
			if n := asked.Load(); n != 1 {
				t.Errorf("two presses imported the session %d times", n)
			}
		})
	}
}

// TestSearchExcerptFollowsTheQuery finds the same message with a longer query, whose words stand elsewhere in it.
func TestSearchExcerptFollowsTheQuery(t *testing.T) {
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, chatSearchDialog)
	match := protocol.ChatSearchMatch{SessionID: "s", SessionTitle: "Fix the login", Provider: "codex", MatchKind: protocol.SearchKindMessage, Sequence: 4, Snippet: "Please look at the build"}
	st.ChatSearchResults.Set([]state.ChatMatch{{ChatSearchMatch: match}})
	st.ChatSearchOpen.Set(true)
	app.WaitFor("text:Please look at the build", 3*time.Second)
	match.Snippet = "and the page after login stays blank"
	st.ChatSearchResults.Set([]state.ChatMatch{{ChatSearchMatch: match}})
	app.Settle()
	if !app.Exists("text:and the page after login stays blank") || app.Exists("text:Please look at the build") {
		t.Error("the row keeps the excerpt of the earlier query")
	}
}
