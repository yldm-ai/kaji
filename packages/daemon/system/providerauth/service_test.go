//go:build !js

package providerauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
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

	start, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare})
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

func TestGoogleLinearOAuthAndFallbackTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gh/user":
			if r.Header.Get("Authorization") != "Bearer ghp_manual" {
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
				APIURL: srv.URL + "/gh",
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

	// Google OAuth flow
	gStart, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGoogle})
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

// gitHubService signs in to a GitHub that, as github.com, exchanges a code of the web flow only with the app's secret.
func gitHubService(t *testing.T, gh *githubtest.Server) (*Service, *memStore, chan protocol.ProviderAuthStatus) {
	t.Helper()
	store := newMemStore()
	changed := make(chan protocol.ProviderAuthStatus, 16)
	var svc *Service
	device := githubauth.New(githubauth.Options{
		Store: store, WebURL: gh.URL, APIURL: gh.APIURL(),
		OnChanged: func(signedIn bool) { svc.GitHubChanged(signedIn) },
	})
	svc = New(Options{
		Store: store, GitHub: device,
		Endpoints:    map[string]ProviderEndpoints{protocol.ProviderAuthGitHub: {APIURL: gh.APIURL()}},
		OnDisconnect: func(string) error { return device.Disconnect() },
		OnChanged:    func(st protocol.ProviderAuthStatus) { changed <- st },
	})
	t.Cleanup(func() { device.Cancel() })
	return svc, store, changed
}

func nextStatus(t *testing.T, changed chan protocol.ProviderAuthStatus, ok func(protocol.ProviderAuthStatus) bool) protocol.ProviderAuthStatus {
	t.Helper()
	for end := time.After(20 * time.Second); ; {
		select {
		case st := <-changed:
			if ok(st) {
				return st
			}
		case <-end:
			t.Fatal("the expected status was not reported")
		}
	}
}

func TestGitHubRefusesTheWebFlowWithoutASecret(t *testing.T) {
	gh := githubtest.New(t)
	gh.Approve()
	resp, err := http.PostForm(gh.URL+"/login/oauth/access_token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {githubtest.ClientID}, "code": {"code"}, "code_verifier": {"verifier"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || got.Error != "incorrect_client_credentials" || got.AccessToken != "" {
		t.Fatalf("error %q, token given: %t, %v", got.Error, got.AccessToken != "", err)
	}
}

func TestGitHubSignsInWithADeviceCode(t *testing.T) {
	gh := githubtest.New(t)
	svc, store, changed := gitHubService(t, gh)
	req := protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGitHub, ClientID: githubtest.ClientID, ShowsDeviceCode: true}

	if _, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGitHub, ClientID: githubtest.ClientID}); !errors.Is(err, ErrNoDeviceCode) {
		t.Fatalf("a client that cannot show the code: %v", err)
	}
	if _, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGitHub, ShowsDeviceCode: true}); !errors.Is(err, ErrNoClientID) {
		t.Fatalf("without a client ID: %v", err)
	}

	start, err := svc.Start(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if start.Device == nil || start.Device.UserCode != githubtest.UserCode || start.AuthorizeURL != gh.URL+"/login/device" || start.State != "" {
		t.Fatalf("start: %+v", start)
	}
	if st, err := svc.Status(protocol.ProviderAuthGitHub); err != nil || !st.Pending || st.Device == nil || st.Connected {
		t.Fatalf("while the code waits: %+v, %v", st, err)
	}
	gh.Approve()
	st := nextStatus(t, changed, func(st protocol.ProviderAuthStatus) bool { return st.Connected })
	if st.Account != "@"+githubtest.Login || st.Method != protocol.ProviderAuthMethodOAuth || st.Pending || st.Device != nil {
		t.Fatalf("after the sign-in: %+v", st)
	}

	// Signing in again keeps the account until it is done, and cancelling leaves it.
	gh.Answer("authorization_pending")
	if _, err := svc.Start(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.Status(protocol.ProviderAuthGitHub); !st.Connected || st.Device == nil {
		t.Fatalf("while signing in again: %+v", st)
	}
	svc.Cancel(protocol.ProviderAuthGitHub)
	if st, _ := svc.Status(protocol.ProviderAuthGitHub); !st.Connected || st.Pending || st.Device != nil {
		t.Fatalf("after cancelling: %+v", st)
	}

	gh.Answer("access_denied")
	if _, err := svc.Start(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if st := nextStatus(t, changed, func(st protocol.ProviderAuthStatus) bool { return st.Error != "" }); !st.Connected || !strings.Contains(st.Error, "refused on GitHub") {
		t.Fatalf("after signing in again was refused: %+v", st)
	}

	// A new sign-in takes the place of a pasted token.
	if st, err := svc.SaveToken(t.Context(), protocol.ProviderAuthSaveTokenRequest{Provider: protocol.ProviderAuthGitHub, Token: githubtest.Token}); err != nil || st.Method != protocol.ProviderAuthMethodToken {
		t.Fatalf("pasted: %+v, %v", st, err)
	}
	gh.Approve()
	if _, err := svc.Start(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	nextStatus(t, changed, func(st protocol.ProviderAuthStatus) bool {
		return !st.Pending && st.Method == protocol.ProviderAuthMethodOAuth
	})

	if err := svc.Disconnect(protocol.ProviderAuthGitHub); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.Status(protocol.ProviderAuthGitHub); st.Connected || len(store.data) != 0 {
		t.Fatalf("after disconnecting: %+v, %d secrets left", st, len(store.data))
	}
}

func TestGitHubSignInThatIsRefused(t *testing.T) {
	gh := githubtest.New(t)
	gh.Answer("access_denied")
	svc, _, changed := gitHubService(t, gh)
	if _, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthGitHub, ClientID: githubtest.ClientID, ShowsDeviceCode: true}); err != nil {
		t.Fatal(err)
	}
	if st := nextStatus(t, changed, func(st protocol.ProviderAuthStatus) bool { return st.Error != "" }); st.Connected || st.Pending || !strings.Contains(st.Error, "refused on GitHub") {
		t.Fatalf("%+v", st)
	}
}

// Linear documents a comma between scopes, where OAuth 2.0 has a space.
func TestScopesAreWrittenAsTheProviderReadsThem(t *testing.T) {
	svc := New(Options{Store: newMemStore(), ClientID: func(string) string { return "client" }})
	for provider, want := range map[string]string{
		protocol.ProviderAuthLinear: "read,write",
		protocol.ProviderAuthGoogle: strings.Join(providerDefs[protocol.ProviderAuthGoogle].Scopes, " "),
	} {
		start, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: provider})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(start.AuthorizeURL)
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query().Get("scope"); got != want {
			t.Errorf("%s: scope %q, want %q", provider, got, want)
		}
	}
}

// refreshing is a service whose access token has run out, at a provider that answers the refresh once release is closed.
func refreshing(t *testing.T) (svc *Service, asked, release chan struct{}) {
	t.Helper()
	asked, release = make(chan struct{}), make(chan struct{})
	used := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			answerAccount(w, r)
			return
		}
		if used {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		used = true
		close(asked)
		<-release
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-2", "refresh_token": "refresh-2", "expires_in": 3600})
	}))
	t.Cleanup(srv.Close)
	svc = New(Options{Store: newMemStore(), ClientID: func(string) string { return "client" }, HTTPClient: srv.Client(), Endpoints: map[string]ProviderEndpoints{
		protocol.ProviderAuthCloudflare: {TokenURL: srv.URL + "/token", APIURL: srv.URL},
	}})
	if err := svc.save(storedCredential{Provider: protocol.ProviderAuthCloudflare, Method: protocol.ProviderAuthMethodOAuth, AccessToken: "access-1", RefreshToken: "refresh-1", ExpiresAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return svc, asked, release
}

// answerAccount answers what is asked to check a token of Cloudflare.
func answerAccount(w http.ResponseWriter, r *http.Request) {
	var result any = map[string]any{"email": "owner@example.com", "status": "active"}
	if r.URL.Path == "/accounts" {
		result = []map[string]any{{"id": "one", "name": "One"}}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
}

func TestRefreshKeepsWhatHappenedMeanwhile(t *testing.T) {
	type answer struct {
		token string
		err   error
	}
	for _, c := range []struct {
		name      string
		meanwhile func(*Service) error
		token     string
		err       error
	}{
		{"disconnected", func(s *Service) error { return s.Disconnect(protocol.ProviderAuthCloudflare) }, "", ErrNotConnected},
		{"another token", func(s *Service) error {
			_, err := s.SaveToken(context.Background(), protocol.ProviderAuthSaveTokenRequest{Provider: protocol.ProviderAuthCloudflare, Token: "pasted"})
			return err
		}, "pasted", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, asked, release := refreshing(t)
			got := make(chan answer, 1)
			go func() {
				token, err := svc.Token(context.Background(), protocol.ProviderAuthCloudflare)
				got <- answer{token, err}
			}()
			<-asked
			err := c.meanwhile(svc)
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if a := <-got; a.token != c.token || !errors.Is(a.err, c.err) {
				t.Errorf("the refresh returned %q, %v; want %q, %v", a.token, a.err, c.token, c.err)
			}
			if token, err := svc.Token(context.Background(), protocol.ProviderAuthCloudflare); token != c.token || !errors.Is(err, c.err) {
				t.Errorf("after the refresh: %q, %v; want %q, %v", token, err, c.token, c.err)
			}
		})
	}
}

func TestRefreshOutlivesItsCaller(t *testing.T) {
	svc, asked, release := refreshing(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = svc.Token(ctx, protocol.ProviderAuthCloudflare)
	}()
	<-asked
	cancel()
	// Time for a request that ends with its caller to do so.
	time.Sleep(100 * time.Millisecond)
	close(release)
	<-done
	if token, err := svc.Token(context.Background(), protocol.ProviderAuthCloudflare); token != "access-2" || err != nil {
		t.Fatalf("the next caller gets %q, %v: the provider took the refresh token, and its answer is lost", token, err)
	}
}

// A provider may leave out how long its token is good for, and the time the old one ran out says nothing about the new one.
func TestARefreshWithoutALifetimeIsNotRepeated(t *testing.T) {
	refreshes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refreshes++
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprint("access-", refreshes)})
	}))
	t.Cleanup(srv.Close)
	now := time.Now()
	svc := New(Options{Store: newMemStore(), ClientID: func(string) string { return "client" }, HTTPClient: srv.Client(), Now: func() time.Time { return now }, Endpoints: map[string]ProviderEndpoints{
		protocol.ProviderAuthCloudflare: {TokenURL: srv.URL, APIURL: srv.URL},
	}})
	if err := svc.save(storedCredential{Provider: protocol.ProviderAuthCloudflare, Method: protocol.ProviderAuthMethodOAuth, AccessToken: "access-0", RefreshToken: "refresh", ExpiresAt: now}); err != nil {
		t.Fatal(err)
	}
	ask := func(want string) {
		t.Helper()
		if token, err := svc.Token(t.Context(), protocol.ProviderAuthCloudflare); token != want || err != nil {
			t.Fatalf("token %q, %v; want %q", token, err, want)
		}
	}
	ask("access-1")
	ask("access-1")
	now = now.Add(assumedLifetime)
	ask("access-2")
}

// signingIn returns a service that exchanges the code of a sign-in for a caller that has just gone away. The provider answers once release is closed, and done closes with the end of the request.
func signingIn(t *testing.T) (svc *Service, release, done chan struct{}) {
	t.Helper()
	asked := make(chan struct{})
	release, done = make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			answerAccount(w, r)
			return
		}
		close(asked)
		<-release
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1"})
	}))
	t.Cleanup(srv.Close)
	svc = New(Options{Store: newMemStore(), HTTPClient: srv.Client(), Endpoints: map[string]ProviderEndpoints{
		protocol.ProviderAuthCloudflare: {AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token", APIURL: srv.URL},
	}})
	start, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare, ClientID: "client"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		defer close(done)
		_, _ = svc.Complete(ctx, protocol.ProviderAuthCompleteRequest{State: start.State, Code: "code"})
	}()
	<-asked
	cancel()
	// Time for a request that ends with its caller to do so.
	time.Sleep(100 * time.Millisecond)
	return svc, release, done
}

func TestSignInOutlivesItsCaller(t *testing.T) {
	svc, release, done := signingIn(t)
	close(release)
	<-done
	if st, err := svc.Status(protocol.ProviderAuthCloudflare); err != nil || !st.Connected {
		t.Fatalf("after the caller went away: %+v, %v", st, err)
	}
}

func TestSignInEndsWithTheService(t *testing.T) {
	svc, release, done := signingIn(t)
	defer close(release)
	select {
	case <-done:
		t.Fatal("the exchange ended with its caller")
	default:
	}
	svc.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the exchange goes on after the service was closed")
	}
	if st, err := svc.Status(protocol.ProviderAuthCloudflare); err != nil || st.Connected {
		t.Fatalf("after the service was closed: %+v, %v", st, err)
	}
}

func TestTypedClientIDIsKeptOnceItWorked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			answerAccount(w, r)
		} else if r.FormValue("client_id") != "right" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		} else {
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1"})
		}
	}))
	t.Cleanup(srv.Close)
	kept := ""
	svc := New(Options{Store: newMemStore(), HTTPClient: srv.Client(),
		ClientID:     func(string) string { return kept },
		SaveClientID: func(_, id string) error { kept = id; return nil },
		Endpoints:    map[string]ProviderEndpoints{protocol.ProviderAuthCloudflare: {AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token", APIURL: srv.URL}},
	})
	for _, c := range []struct{ typed, kept string }{{"mistyped", ""}, {"right", "right"}} {
		start, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare, ClientID: c.typed})
		if err != nil {
			t.Fatal(err)
		}
		if kept != "" {
			t.Errorf("%s: kept %q before the provider saw it", c.typed, kept)
		}
		_, err = svc.Complete(t.Context(), protocol.ProviderAuthCompleteRequest{State: start.State, Code: "code"})
		if (err == nil) != (c.kept != "") || kept != c.kept {
			t.Errorf("%s: kept %q, %v; want %q", c.typed, kept, err, c.kept)
		}
		if st, _ := svc.Status(protocol.ProviderAuthCloudflare); st.OAuthReady != (c.kept != "") {
			t.Errorf("%s: the field for the client ID is hidden: %v", c.typed, st.OAuthReady)
		}
		if c.kept == "" {
			kept = ""
		}
	}
}

// A browser can come back without a code or an error. Clients other than the one that signs in learn only from the status that the sign-in is over.
func TestASignInWithoutACodeIsTold(t *testing.T) {
	changed := make(chan protocol.ProviderAuthStatus, 16)
	svc := New(Options{Store: newMemStore(), OnChanged: func(st protocol.ProviderAuthStatus) { changed <- st }})
	start, err := svc.Start(t.Context(), protocol.ProviderAuthStartRequest{Provider: protocol.ProviderAuthCloudflare, ClientID: "client"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Complete(t.Context(), protocol.ProviderAuthCompleteRequest{State: start.State}); err == nil {
		t.Fatal("signed in without a code")
	}
	for {
		select {
		case st := <-changed:
			if !st.Pending && st.Error != "" {
				return
			}
		default:
			t.Fatal("nobody was told that the sign-in failed")
		}
	}
}

func TestResolveProxyURLRejectsEncodedTraversal(t *testing.T) {
	for _, bad := range []string{
		"/%2e%2e/admin",
		"/%2E%2E/secret",
		"/zones/%2e%2e/tokens",
		"/zones/a%2fb",
		`/zones/a\b`,
		"/zones/%252e%252e/admin",
	} {
		if got, err := resolveProxyURL("https://api.cloudflare.com/client/v4", bad); err == nil {
			t.Errorf("resolveProxyURL(%q) = %q, want error", bad, got)
		}
	}
}

func TestExpiredTokenWithoutRefreshIsRejected(t *testing.T) {
	st := newMemStore()
	svc := New(Options{Store: st})
	if err := svc.save(storedCredential{
		Provider:    protocol.ProviderAuthCloudflare,
		Method:      protocol.ProviderAuthMethodOAuth,
		AccessToken: "expired-access",
		ExpiresAt:   time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if tok, err := svc.Token(t.Context(), protocol.ProviderAuthCloudflare); err == nil || tok != "" {
		t.Fatalf("Token() = %q, %v; want error for expired token without refresh token", tok, err)
	}
}

func TestMaskAllIncludesClientSecret(t *testing.T) {
	st := newMemStore()
	masked := map[string]string{}
	svc := New(Options{
		Store: st,
		ClientSecret: func(id string) string {
			if id == protocol.ProviderAuthGoogle {
				return "cli-secret"
			}
			return ""
		},
		Mask: func(name, val string) { masked[name] = val },
	})
	if err := svc.save(storedCredential{
		Provider:     protocol.ProviderAuthGoogle,
		Method:       protocol.ProviderAuthMethodOAuth,
		AccessToken:  "acc-secret",
		RefreshToken: "ref-secret",
	}); err != nil {
		t.Fatal(err)
	}
	clear(masked)
	svc.MaskAll()
	if masked["PROVIDER_GOOGLE_CLIENT_SECRET"] != "cli-secret" {
		t.Fatalf("MaskAll did not mask client secret: %v", masked)
	}
}

func TestDisconnectBlocksConcurrentSaveTokenResurrection(t *testing.T) {
	verifying := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(verifying)
		<-release
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"viewer": map[string]any{"email": "u@example.com"}}})
	}))
	t.Cleanup(srv.Close)

	svc := New(Options{
		Store:      newMemStore(),
		HTTPClient: srv.Client(),
		Endpoints:  map[string]ProviderEndpoints{protocol.ProviderAuthLinear: {APIURL: srv.URL}},
	})
	done := make(chan error, 1)
	go func() {
		_, err := svc.SaveToken(t.Context(), protocol.ProviderAuthSaveTokenRequest{
			Provider: protocol.ProviderAuthLinear,
			Token:    "lin_secret_token",
		})
		done <- err
	}()
	<-verifying
	if err := svc.Disconnect(protocol.ProviderAuthLinear); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("SaveToken succeeded despite concurrent Disconnect")
	}
	if st, err := svc.Status(protocol.ProviderAuthLinear); err != nil || st.Connected {
		t.Fatalf("disconnected provider was resurrected: %+v, %v", st, err)
	}
}
