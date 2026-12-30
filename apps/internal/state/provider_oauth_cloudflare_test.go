//go:build !js

package state

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startWithCloudflare starts the app with a daemon whose Cloudflare has two accounts. slow runs before the domains of an account are listed.
func startWithCloudflare(t *testing.T, slow func(account string)) (*nsgotest.App, *AppState) {
	t.Helper()
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = []any{}
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok"})
			return
		case "/user":
			result = map[string]any{"email": "owner@example.com"}
		case "/accounts":
			result = []map[string]any{{"id": "one", "name": "One"}, {"id": "two", "name": "Two"}}
		case "/zones":
			slow(r.URL.Query().Get("account.id"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	t.Cleanup(cf.Close)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", ProviderAuth: &server.ProviderAuthOptions{
		HTTPClient: cf.Client(),
		Endpoints:  map[string]providerauth.ProviderEndpoints{protocol.ProviderAuthCloudflare: {AuthURL: cf.URL + "/auth", TokenURL: cf.URL + "/token", APIURL: cf.URL}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return core.View{}
	})
	app.WaitUntil(30*time.Second, func() bool { return s.Client() != nil && s.ServerInfo.GetUntracked().Features.ProviderOAuth })
	return app, s
}

// TestCloudflareAccountThatAnswersLate switches the account while the daemon still reads the one before.
func TestCloudflareAccountThatAnswersLate(t *testing.T) {
	asked, release := make(chan struct{}, 16), make(chan struct{})
	app, s := startWithCloudflare(t, func(account string) {
		if account == "one" {
			asked <- struct{}{}
			<-release
		}
	})
	if _, err := s.Client().ProviderAuthSaveToken(t.Context(), protocol.ProviderAuthCloudflare, "tok"); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { s.Cloudflare.Account.Set("one"); s.Cloudflare.Refresh() })
	app.WaitUntil(20*time.Second, func() bool { return len(asked) > 0 })
	shown := func() string {
		if ov := s.Cloudflare.Overview.GetUntracked(); ov != nil {
			return ov.SelectedAccountID
		}
		return ""
	}
	app.Post(func() { s.Cloudflare.SelectAccount("two") })
	app.WaitUntil(20*time.Second, func() bool { return shown() == "two" })
	close(release)
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		app.Settle()
	}
	if shown() != "two" || s.Cloudflare.Account.GetUntracked() != "two" || s.Cloudflare.Loading.GetUntracked() {
		t.Fatalf("the late answer won: showing %q, selected %q, loading %v", shown(), s.Cloudflare.Account.GetUntracked(), s.Cloudflare.Loading.GetUntracked())
	}
}

// TestSignInAnswerOverADeadConnection comes back from the browser to an app whose connection died meanwhile, as a phone does.
func TestSignInAnswerOverADeadConnection(t *testing.T) {
	app, s := startWithCloudflare(t, func(string) {})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start, err := s.Client().ProviderAuthStart(ctx, protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare, ClientID: "client"})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		s.Client().Drop()
		s.ProviderAuth.CompleteOAuthCallback(OAuthCallbackLink{Provider: protocol.ProviderAuthCloudflare, State: start.State, Code: "code"})
	})
	connected := func() bool {
		for _, st := range s.ProviderAuth.Providers.GetUntracked() {
			if st.Provider == protocol.ProviderAuthCloudflare {
				return st.Connected
			}
		}
		return false
	}
	app.WaitUntil(40*time.Second, connected)
	if msg := s.ProviderAuth.Errors.GetUntracked()[protocol.ProviderAuthCloudflare]; msg != "" {
		t.Errorf("connected, and still shows %q", msg)
	}
}
