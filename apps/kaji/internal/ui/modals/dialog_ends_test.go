//go:build !js

package modals

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/palette"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// holdToasts keeps a toast on the screen of st, so that those after it wait and can be counted.
func holdToasts(app *nsgotest.App, st *state.AppState) {
	app.Post(func() {
		st.Toasts.Limit = 1
		st.Toasts.Show(ui.ToastContent{Title: "before", Duration: -1})
	})
}

// TestARefusedLabelKeepsItsName creates and renames labels on a host that refuses it, and creates one with no host at all.
func TestARefusedLabelKeepsItsName(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, release, asked := startRefusing(t, idiom, protocol.MsgLabelUpdateReq, labelManagerDialog)
			holdToasts(app, st)
			app.Post(func() {
				st.LabelManagerOpen.Set(true)
			})
			app.WaitFor("id:label-name-input", 3*time.Second)
			app.Type("id:label-name-input", "customer")
			pressTwice(app, "id:label-create-btn")
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return core.Untracked(st.Scope, st.Toasts.Waiting) > 0 })
			if n := asked.Load(); n != 1 {
				t.Errorf("two presses sent %d labels", n)
			}
			if got := app.Find("id:label-name-input").Text; got != "customer" {
				t.Errorf("the field reads %q after the refusal", got)
			}
			if idiom != core.IdiomPhone {
				return
			}
			before := asked.Load()
			// The host listed its labels when it connected.
			app.Post(func() { st.Labels.Set([]protocol.WorkspaceLabel{{ID: "l1", Name: "backend", Color: "blue"}}) })
			app.WaitFor("id:label-row-backend", 3*time.Second)
			app.Press("id:label-row-backend")
			app.WaitFor("id:label-edit-name", 3*time.Second)
			app.Clear("id:label-edit-name")
			app.Type("id:label-edit-name", "server")
			app.Press("id:label-edit-save")
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > before })
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:label-edit-save") && app.Enabled("id:label-edit-save") })
			if got := app.Find("id:label-edit-name").Text; got != "server" {
				t.Errorf("the label's field reads %q after the refusal", got)
			}
		})
	}
	t.Run("offline", func(t *testing.T) {
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
			return labelManagerDialog(cx, st)
		}, nsgotest.Size(1100, 860), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
		app.Post(func() { st.LabelManagerOpen.Set(true) })
		app.WaitFor("id:label-name-input", 3*time.Second)
		app.Type("id:label-name-input", "customer")
		app.Press("id:label-create-btn")
		app.Settle()
		if got := app.Find("id:label-name-input").Text; got != "customer" {
			t.Errorf("the field reads %q without a host", got)
		}
	})
}

// TestAClosedSheetDropsTheComputerThatRefuses closes the sheet while the computer is dialed, which then does not take the code.
func TestAClosedSheetDropsTheComputerThatRefuses(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	owner := client.New(client.Options{URL: d.WSURL(), ClientID: "dialog-ends-test"}, client.EventHandlers{})
	if err := owner.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	if err := owner.RevokeInvitation(ctx, inv.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	// The computer answers once the sheet is closed.
	at, err := url.Parse("http" + strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws"), "/ws"))
	if err != nil {
		t.Fatal(err)
	}
	dialed, answer := make(chan struct{}, 8), make(chan struct{})
	forward := httputil.NewSingleHostReverseProxy(at)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dialed <- struct{}{}
		select {
		case <-answer:
			forward.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	offer, err := relay.DecodePairingURL(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	offer.DirectURL, offer.TailnetURL, offer.Addresses = "ws"+strings.TrimPrefix(slow.URL, "http")+"/ws", "", ""
	link, err := relay.EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sheetViews.Provide(cx, sheetui.New())
		cx.SetTheme(palette.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return addHostDialog(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en"}))
	holdToasts(app, st)
	app.Post(func() { st.AddHostOpen.Set(true) })
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-url", link)
	app.Press("id:add-host-submit")
	app.WaitFor("id:settings-pair-joining", 5*time.Second)
	select {
	case <-dialed:
	case <-time.After(10 * time.Second):
		t.Fatal("the computer was not dialed")
	}
	if len(st.Hosts.GetUntracked()) != 1 {
		t.Fatalf("hosts = %d while the computer is dialed", len(st.Hosts.GetUntracked()))
	}
	app.Post(func() { st.AddHostOpen.Set(false) })
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	close(answer)
	app.WaitUntil(10*time.Second, func() bool { return len(st.Hosts.GetUntracked()) == 0 })
	if core.Untracked(st.Scope, st.Toasts.Waiting) == 0 {
		t.Error("nothing says why the computer is gone")
	}
}

// TestGitHubStatusCanBeAskedAgain has the host fail to say how its sign-in stands, which leaves nothing else on the tab.
func TestGitHubStatusCanBeAskedAgain(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, release, asked := startRefusing(t, idiom, protocol.MsgGitHubStatusReq, addProjectDialog)
			app.Post(func() {
				info := st.ServerInfo.GetUntracked()
				info.Features.ProjectImport = true
				st.ServerInfo.Set(info)
				st.Shell.AddProjectTab.Set(state.AddProjectGitHub)
				st.Shell.AddProjectOpen.Set(true)
			})
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			app.WaitFor("text:/the host says no/", 5*time.Second)
			before := asked.Load()
			app.WaitFor("id:add-project-github-retry", 3*time.Second)
			app.Press("id:add-project-github-retry")
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > before })
			app.WaitForGone("text:/the host says no/", 3*time.Second)
		})
	}
}

// TestAnEarlierSignInDoesNotShowInANewDialog closes the dialog while it signs in a client and opens it again before the host answers.
func TestAnEarlierSignInDoesNotShowInANewDialog(t *testing.T) {
	data, err := json.Marshal(protocol.CreateMCPClientResponse{URL: "http://127.0.0.1:1/mcp", Token: "first", Commands: protocol.MCPClientCommands{Claude: "claude first"}})
	if err != nil {
		t.Fatal(err)
	}
	app, st, release, asked := startAnswering(t, core.IdiomDesktop, protocol.MsgAccessMCPClientCreateReq, protocol.SessionMessage{Type: protocol.MsgAccessMCPClientCreateResp, Data: data}, mcpClientDialog)
	app.Post(func() { st.MCPClientDialogOpen.Set(true) })
	app.WaitFor("id:mcp-client-create", 3*time.Second)
	app.Press("id:mcp-client-create")
	app.WaitUntil(5*time.Second, func() bool { return asked.Load() == 1 })
	app.Key("Escape")
	app.WaitForGone("id:mcp-client-dialog", 3*time.Second)
	app.Post(func() { st.MCPClientDialogOpen.Set(true) })
	app.WaitFor("id:mcp-client-name", 3*time.Second)
	app.Type("id:mcp-client-name", "second")
	release <- struct{}{}
	for end := time.Now().Add(time.Second); time.Now().Before(end) && !app.Exists("id:mcp-client-result"); {
		app.Settle()
		time.Sleep(20 * time.Millisecond)
	}
	if app.Exists("id:mcp-client-result") {
		t.Fatal("the sign-in asked for before shows in the new dialog")
	}
	// The new dialog still signs in its own.
	app.Press("id:mcp-client-create")
	app.WaitUntil(5*time.Second, func() bool { return asked.Load() == 2 })
	release <- struct{}{}
	app.WaitFor("id:mcp-client-result", 5*time.Second)
}
