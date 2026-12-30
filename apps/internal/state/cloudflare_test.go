package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startCloudflare(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *AppState) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	}, opts...)
	return app, s
}

func TestCloudflareAccountPersistedAndClearedOnSignOut(t *testing.T) {
	app, s := startCloudflare(t)
	app.Post(func() {
		s.Cloudflare.Show()
		s.Cloudflare.SelectAccount("acct-prod")
	})
	app.Settle()

	if !s.Cloudflare.Showing() {
		t.Fatal("expected Cloudflare page to be showing")
	}
	if got := s.Cloudflare.Account.GetUntracked(); got != "acct-prod" {
		t.Fatalf("selected account = %q, want acct-prod", got)
	}
	if v, _ := app.Storage().GetItem("kaji.cloudflare.account"); v == "" {
		t.Fatal("expected selected Cloudflare account ID to be persisted")
	}

	app.Post(s.Cloudflare.SignOut)
	app.Settle()
	if s.Cloudflare.Account.GetUntracked() != "" || s.Cloudflare.Overview.GetUntracked() != nil {
		t.Fatal("expected SignOut to clear selected account and cached overview")
	}
}

func TestCloudflareDaemonStatusSyncClearsOverviewOnDisconnect(t *testing.T) {
	app, s := startCloudflare(t)
	app.Post(func() {
		s.Cloudflare.Overview.Set(&protocol.CloudflareOverview{
			Connected:           true,
			SelectedAccountID:   "acct-1",
			SelectedAccountName: "Production",
		})
		s.ProviderAuth.ApplyChanged(protocol.ProviderAuthChangedEvent{
			Status: protocol.ProviderAuthStatus{
				Provider:  protocol.ProviderAuthCloudflare,
				Name:      "Cloudflare",
				Connected: false,
			},
		})
	})
	app.Settle()

	if s.Cloudflare.Overview.GetUntracked() != nil {
		t.Fatal("expected disconnecting Cloudflare on the daemon to clear cached overview")
	}
}

// TestCloudflareStaysWhileKajiNavigates verifies background workspace/layout switches do not dismiss the page.
func TestCloudflareStaysWhileKajiNavigates(t *testing.T) {
	app, s := startCloudflare(t)
	app.Post(func() { s.ActiveNav.Set(NavHome); s.Cloudflare.Show() })
	app.Settle()
	for _, change := range []struct {
		name string
		do   func()
	}{
		{"an agent's browser command", func() { s.Browser.revealBrowserPane(BrowserTab{ID: "tab", WorkspaceID: "one"}) }},
		{"a workspace that is ready", func() { s.SelectWorkspace("two") }},
	} {
		app.Post(change.do)
		app.Settle()
		if !s.Cloudflare.Showing() {
			t.Fatalf("%s closed the page", change.name)
		}
	}
	if s.ActiveNav.GetUntracked() != NavWorkspace || s.SelectedWorkspaceID.GetUntracked() != "two" {
		t.Error("the place under the page did not change")
	}
	app.Post(func() { s.SinglePane.Set(true) })
	app.Settle()
	if !s.Cloudflare.Showing() {
		t.Error("another layout closed the page")
	}
}

// TestCloudflareLeaveClosesImmediately verifies Leave closes the native service page and runs its continuation.
func TestCloudflareLeaveClosesImmediately(t *testing.T) {
	app, s := startCloudflare(t)
	left := 0
	app.Post(func() {
		s.Cloudflare.Show()
		s.Cloudflare.Leave(func() { left++ })
	})
	app.Settle()
	if left != 1 || s.Cloudflare.Showing() || s.Cloudflare.Unsaved() {
		t.Fatalf("left=%d showing=%v unsaved=%v", left, s.Cloudflare.Showing(), s.Cloudflare.Unsaved())
	}
}

// TestCloudflareClosesForShare sends what another app shared: its chat comes out from under the page.
func TestCloudflareClosesForShare(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	s.Cloudflare = &CloudflareState{Open: core.NewSignal(s.Scope, true)}
	s.Shares.Receive([]core.SharedItem{{Text: "Triage this report", MIME: "text/plain"}})
	if !s.Cloudflare.Open.GetUntracked() {
		t.Fatal("the share sheet closed the page it shows over")
	}
	s.Shares.Send(s.Shares.Current().ID, ShareTarget{HostID: "local", SessionID: "se-1"}, "Triage this report", nil)
	if s.Cloudflare.Open.GetUntracked() {
		t.Error("the page covers the chat the share went to")
	}
}
