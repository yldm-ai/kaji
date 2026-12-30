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
		case "/cf/api/zones":
			if r.Header.Get("Authorization") != "Bearer cf_oauth_secret_token" {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "z-1", "name": "example.com", "status": "active", "plan": map[string]any{"name": "Pro"}},
				},
			})
		case "/cf/api/accounts/acct-42/workers/scripts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "edge-api", "modified_on": "2026-12-29T10:00:00Z"}},
			})
		case "/cf/api/accounts/acct-42/r2/buckets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": map[string]any{
					"buckets": []map[string]any{{"name": "media-assets", "location": "WNAM"}},
				},
			})
		case "/cf/api/accounts/acct-42/d1/database":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"uuid": "d1-1", "name": "app-prod", "num_tables": 6, "file_size": 245760}},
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

	// Fetch the native Cloudflare service overview (account, zones, Workers, R2, D1, agent actions).
	ov, err := cl.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{})
	if err != nil {
		t.Fatalf("CloudflareOverview: %v", err)
	}
	if ov.SelectedAccountID != "acct-42" || ov.SelectedAccountName != "Alex Production" {
		t.Fatalf("unexpected overview account: %+v", ov)
	}
	if len(ov.Zones) != 1 || ov.Zones[0].Name != "example.com" {
		t.Fatalf("unexpected overview zones: %+v", ov.Zones)
	}
	if len(ov.Workers) != 1 || ov.Workers[0].Name != "edge-api" {
		t.Fatalf("unexpected overview workers: %+v", ov.Workers)
	}
	if len(ov.R2Buckets) != 1 || ov.R2Buckets[0].Name != "media-assets" {
		t.Fatalf("unexpected overview R2 buckets: %+v", ov.R2Buckets)
	}
	if len(ov.D1Databases) != 1 || ov.D1Databases[0].Name != "app-prod" {
		t.Fatalf("unexpected overview D1 databases: %+v", ov.D1Databases)
	}
	if len(ov.AgentActions) == 0 {
		t.Fatalf("expected agent actions in overview")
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
