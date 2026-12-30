//go:build !js

package providerauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type memStore struct {
	mu   sync.Mutex
	data map[string]string
}

func newMemStore() *memStore { return &memStore{data: make(map[string]string)} }

func (m *memStore) Get(key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	return v, ok, nil
}

func (m *memStore) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}

func (m *memStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

func TestCloudflareOAuthPKCEAndProxy(t *testing.T) {
	var (
		seenChallenge string
		seenRefresh   bool
		currentToken  = "cf-access-1"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				verifier := r.Form.Get("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				if base64.RawURLEncoding.EncodeToString(sum[:]) != seenChallenge {
					http.Error(w, `{"error":"invalid_grant","error_description":"PKCE mismatch"}`, http.StatusBadRequest)
					return
				}
				if r.Form.Get("redirect_uri") != protocol.ProviderAuthCallbackURI {
					http.Error(w, `{"error":"invalid_grant","error_description":"redirect mismatch"}`, http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "cf-access-1",
					"refresh_token": "cf-refresh-1",
					"token_type":    "Bearer",
					"expires_in":    180,
				})
			case "refresh_token":
				if r.Form.Get("refresh_token") != "cf-refresh-1" {
					http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
					return
				}
				seenRefresh = true
				currentToken = "cf-access-2"
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "cf-access-2",
					"refresh_token": "cf-refresh-2",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
			default:
				http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
			}
		case "/client/v4/user":
			if r.Header.Get("Authorization") != "Bearer "+currentToken {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  map[string]any{"email": "owner@example.com"},
			})
		case "/client/v4/accounts":
			if r.Header.Get("Authorization") != "Bearer "+currentToken {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "acct-1", "name": "Owner Cloudflare"}},
			})
		case "/client/v4/zones":
			if r.Header.Get("Authorization") != "Bearer "+currentToken {
				http.Error(w, `{"success":false}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("CF-Ray", "ray-123")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "zone-1", "name": "example.com"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	store := newMemStore()
	masked := map[string]string{}

	svc := New(Options{
		Store: store,
		Mask:  func(name, value string) { masked[name] = value },
		ClientID: func(provider string) string {
			if provider == protocol.ProviderAuthCloudflare {
				return "cf-public-client"
			}
			return ""
		},
		Endpoints: map[string]ProviderEndpoints{
			protocol.ProviderAuthCloudflare: {
				AuthURL:  srv.URL + "/oauth2/auth",
				TokenURL: srv.URL + "/oauth2/token",
				APIURL:   srv.URL + "/client/v4",
			},
		},
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	})

	start, err := svc.Start(protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	u, err := url.Parse(start.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse AuthorizeURL: %v", err)
	}
	seenChallenge = u.Query().Get("code_challenge")
	if u.Query().Get("code_challenge_method") != "S256" || seenChallenge == "" {
		t.Fatalf("missing PKCE S256 challenge in %s", start.AuthorizeURL)
	}
	if u.Query().Get("redirect_uri") != protocol.ProviderAuthCallbackURI {
		t.Fatalf("redirect_uri = %q, want %q", u.Query().Get("redirect_uri"), protocol.ProviderAuthCallbackURI)
	}

	// Wrong state must be rejected.
	if _, err := svc.Complete(context.Background(), protocol.ProviderAuthCompleteRequest{
		Provider: protocol.ProviderAuthCloudflare,
		State:    "wrong-state",
		Code:     "code-123",
	}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("wrong state error = %v, want ErrInvalidState", err)
	}

	// Valid callback completes flow and stores token securely.
	st, err := svc.Complete(context.Background(), protocol.ProviderAuthCompleteRequest{
		State: start.State,
		Code:  "code-123",
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if !st.Connected || st.Method != protocol.ProviderAuthMethodOAuth || st.Account != "owner@example.com" || !st.HasRefresh {
		t.Fatalf("unexpected status: %+v", st)
	}
	if masked["PROVIDER_CLOUDFLARE_TOKEN"] != "cf-access-1" || masked["PROVIDER_CLOUDFLARE_REFRESH_TOKEN"] != "cf-refresh-1" {
		t.Fatalf("tokens were not masked: %+v", masked)
	}

	// Replay of the same state must fail.
	if _, err := svc.Complete(context.Background(), protocol.ProviderAuthCompleteRequest{
		State: start.State,
		Code:  "code-123",
	}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("replayed state error = %v, want ErrInvalidState", err)
	}

	// Advance past refresh margin so Proxy triggers automatic token refresh.
	now = now.Add(2 * time.Minute)
	proxyResp, err := svc.Proxy(context.Background(), protocol.ProviderAuthProxyRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Method:   http.MethodGet,
		Path:     "zones",
		Headers:  map[string]string{"Authorization": "Bearer attacker-override", "Accept": "application/json"},
	})
	if err != nil {
		t.Fatalf("Proxy: %v", err)
	}
	if !seenRefresh {
		t.Fatal("expected Proxy to refresh expiring OAuth access token")
	}
	if proxyResp.Status != http.StatusOK || !strings.Contains(string(proxyResp.Body), "example.com") {
		t.Fatalf("unexpected proxy response: status=%d body=%s", proxyResp.Status, string(proxyResp.Body))
	}

	// Path traversal in proxy must be rejected.
	if _, err := svc.Proxy(context.Background(), protocol.ProviderAuthProxyRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Method:   http.MethodGet,
		Path:     "../oauth2/token",
	}); !errors.Is(err, ErrInvalidProxy) {
		t.Fatalf("traversal proxy error = %v, want ErrInvalidProxy", err)
	}

	// Disconnect removes stored credential.
	if err := svc.Disconnect(protocol.ProviderAuthCloudflare); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	after, err := svc.Status(protocol.ProviderAuthCloudflare)
	if err != nil || after.Connected {
		t.Fatalf("after disconnect: status=%+v err=%v", after, err)
	}
}

func TestGitHubGoogleLinearOAuthAndFallbackTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gh/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gho_valid", "token_type": "bearer"})
		case "/gh/user":
			if r.Header.Get("Authorization") != "Bearer gho_valid" && r.Header.Get("Authorization") != "Bearer ghp_manual" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "octocat"})
		case "/google/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ya29.valid", "refresh_token": "1//refresh", "expires_in": 3600})
		case "/google/userinfo":
			if r.Header.Get("Authorization") != "Bearer ya29.valid" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "me@gmail.com"})
		case "/linear/graphql":
			if r.Header.Get("Authorization") != "lin_api_secret123" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"viewer": map[string]any{"email": "dev@linear.app"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := New(Options{
		Store: newMemStore(),
		ClientID: func(provider string) string {
			return "client-" + provider
		},
		Endpoints: map[string]ProviderEndpoints{
			protocol.ProviderAuthGitHub: {
				AuthURL:  srv.URL + "/gh/auth",
				TokenURL: srv.URL + "/gh/token",
				APIURL:   srv.URL + "/gh",
			},
			protocol.ProviderAuthGoogle: {
				AuthURL:     srv.URL + "/google/auth",
				TokenURL:    srv.URL + "/google/token",
				UserInfoURL: srv.URL + "/google/userinfo",
			},
			protocol.ProviderAuthLinear: {
				AuthURL:  srv.URL + "/linear/auth",
				TokenURL: srv.URL + "/linear/token",
				APIURL:   srv.URL + "/linear/graphql",
			},
		},
		HTTPClient: srv.Client(),
	})

	// GitHub OAuth flow
	ghStart, err := svc.Start(protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGitHub})
	if err != nil {
		t.Fatalf("GitHub Start: %v", err)
	}
	ghStatus, err := svc.Complete(context.Background(), protocol.ProviderAuthCompleteRequest{State: ghStart.State, Code: "gh-code"})
	if err != nil || !ghStatus.Connected || ghStatus.Account != "@octocat" {
		t.Fatalf("GitHub Complete: status=%+v err=%v", ghStatus, err)
	}

	// Google OAuth flow
	gStart, err := svc.Start(protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGoogle})
	if err != nil {
		t.Fatalf("Google Start: %v", err)
	}
	gStatus, err := svc.Complete(context.Background(), protocol.ProviderAuthCompleteRequest{State: gStart.State, Code: "g-code"})
	if err != nil || !gStatus.Connected || gStatus.Account != "me@gmail.com" || !gStatus.HasRefresh {
		t.Fatalf("Google Complete: status=%+v err=%v", gStatus, err)
	}

	// Linear manual fallback token (advanced collapsed section)
	lStatus, err := svc.SaveToken(context.Background(), protocol.ProviderAuthSaveTokenRequest{
		Provider: protocol.ProviderAuthLinear,
		Token:    "lin_api_secret123",
	})
	if err != nil || !lStatus.Connected || lStatus.Method != protocol.ProviderAuthMethodToken || lStatus.Account != "dev@linear.app" {
		t.Fatalf("Linear SaveToken: status=%+v err=%v", lStatus, err)
	}

	// Invalid fallback token must be rejected without saving.
	if _, err := svc.SaveToken(context.Background(), protocol.ProviderAuthSaveTokenRequest{
		Provider: protocol.ProviderAuthGitHub,
		Token:    "bad-token",
	}); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("invalid token error = %v, want ErrInvalidToken", err)
	}
}
