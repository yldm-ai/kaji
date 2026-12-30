//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonProviderOAuthFlowAndProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cf/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "cf_oauth_secret_token",
				"refresh_token": "cf_oauth_refresh",
				"expires_in":    3600,
			})
		case "/cf/api/user":
			if r.Header.Get("Authorization") != "Bearer cf_oauth_secret_token" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  map[string]any{"email": "alex@cloudflare.test"},
			})
		case "/cf/api/accounts":
			if r.Header.Get("Authorization") != "Bearer cf_oauth_secret_token" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "acct-42", "name": "Alex Production"}},
			})
		case "/gh/user":
			if r.Header.Get("Authorization") != "Bearer ghp_fallback_token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alexdev"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
		ProviderAuth: &server.ProviderAuthOptions{
			HTTPClient: srv.Client(),
			Endpoints: map[string]providerauth.ProviderEndpoints{
				protocol.ProviderAuthCloudflare: {
					AuthURL:  srv.URL + "/cf/auth",
					TokenURL: srv.URL + "/cf/token",
					APIURL:   srv.URL + "/cf/api",
				},
				protocol.ProviderAuthGitHub: {
					AuthURL:  srv.URL + "/gh/auth",
					TokenURL: srv.URL + "/gh/token",
					APIURL:   srv.URL + "/gh",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	defer d.Close()

	changedCh := make(chan protocol.ProviderAuthChangedEvent, 8)
	cl := client.New(client.Options{
		URL:      d.WSURL(),
		ClientID: "phone-oauth-test",
	}, client.EventHandlers{
		OnProviderAuthChanged: func(ev protocol.ProviderAuthChangedEvent) {
			changedCh <- ev
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer cl.Close()

	if !cl.ServerInfo().Features.ProviderOAuth {
		t.Fatal("expected ServerInfo.Features.ProviderOAuth to be true")
	}

	// List all supported providers.
	list, err := cl.ProviderAuthList(ctx)
	if err != nil {
		t.Fatalf("ProviderAuthList: %v", err)
	}
	if len(list) != len(protocol.ProviderAuthOrder) {
		t.Fatalf("len(list) = %d, want %d", len(list), len(protocol.ProviderAuthOrder))
	}

	// Start Cloudflare OAuth with deep-link callback.
	start, err := cl.ProviderAuthStart(ctx, protocol.ProviderAuthStartRequest{
		Provider:    protocol.ProviderAuthCloudflare,
		RedirectURI: protocol.ProviderAuthCallbackURI,
		ClientID:    "kaji-cf-client",
	})
	if err != nil {
		t.Fatalf("ProviderAuthStart: %v", err)
	}
	if !strings.Contains(start.AuthorizeURL, "code_challenge_method=S256") {
		t.Fatalf("AuthorizeURL missing PKCE S256: %s", start.AuthorizeURL)
	}

	// Complete Cloudflare OAuth from deep link parameters.
	st, err := cl.ProviderAuthComplete(ctx, protocol.ProviderAuthCompleteRequest{
		Provider: protocol.ProviderAuthCloudflare,
		State:    start.State,
		Code:     "auth-code-99",
	})
	if err != nil {
		t.Fatalf("ProviderAuthComplete: %v", err)
	}
	if !st.Connected || st.Account != "alex@cloudflare.test" || st.Method != protocol.ProviderAuthMethodOAuth {
		t.Fatalf("unexpected Cloudflare status: %+v", st)
	}

	// Proxy a Cloudflare API request using the daemon's sealed token.
	proxied, err := cl.ProviderAuthProxy(ctx, protocol.ProviderAuthProxyRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Method:   http.MethodGet,
		Path:     "accounts",
	})
	if err != nil {
		t.Fatalf("ProviderAuthProxy: %v", err)
	}
	if proxied.Status != http.StatusOK || !strings.Contains(string(proxied.Body), "Alex Production") {
		t.Fatalf("unexpected proxy result: status=%d body=%s", proxied.Status, string(proxied.Body))
	}

	// Advanced fallback: save a GitHub token directly and verify daemon stores it without returning it.
	ghStatus, err := cl.ProviderAuthSaveToken(ctx, protocol.ProviderAuthGitHub, "ghp_fallback_token")
	if err != nil {
		t.Fatalf("ProviderAuthSaveToken: %v", err)
	}
	if !ghStatus.Connected || ghStatus.Account != "@alexdev" || ghStatus.Method != protocol.ProviderAuthMethodToken {
		t.Fatalf("unexpected GitHub status: %+v", ghStatus)
	}

	// Ensure a change event was pushed.
	select {
	case ev := <-changedCh:
		if ev.Status.Provider == "" {
			t.Fatalf("empty provider in changed event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected provider_auth.changed push event")
	}

	// Disconnect Cloudflare and verify proxy now fails cleanly.
	if err := cl.ProviderAuthDisconnect(ctx, protocol.ProviderAuthCloudflare); err != nil {
		t.Fatalf("ProviderAuthDisconnect: %v", err)
	}
	if _, err := cl.ProviderAuthProxy(ctx, protocol.ProviderAuthProxyRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Method:   http.MethodGet,
		Path:     "accounts",
	}); err == nil {
		t.Fatal("expected Cloudflare proxy to fail after disconnect")
	}
}
