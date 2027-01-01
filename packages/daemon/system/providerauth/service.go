//go:build !js

// Package providerauth manages system-browser OAuth 2.0 + PKCE sign-in,
// encrypted token storage in the daemon's internal secret store, token refresh,
// and optional advanced API-token fallback for external providers such as
// Cloudflare, GitHub, Google, and Linear.
package providerauth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Default OAuth public client IDs. They are no secrets and belong here once Kaji's apps are registered;
// DaemonConfig.ProviderOAuth and environment variables override them. GitHub's is githubauth.DefaultClientID.
var (
	DefaultCloudflareClientID = ""
	DefaultGoogleClientID     = ""
	DefaultLinearClientID     = ""
)

const (
	secretKeyPrefix = "provider_oauth:"
	flowTTL         = 10 * time.Minute
	refreshMargin   = 2 * time.Minute
	// assumedLifetime is how long a refreshed token is taken to be good for when the provider does not say.
	assumedLifetime = time.Hour
	httpTimeout     = 30 * time.Second
	maxProxyBody    = 8 << 20 // 8 MiB
)

var (
	ErrUnknownProvider = errors.New("unsupported provider")
	ErrNotConnected    = errors.New("provider is not connected")
	ErrNoClientID      = errors.New("OAuth app client ID is not configured for this provider")
	ErrInvalidState    = errors.New("sign-in session expired or did not match; start connecting again")
	ErrInvalidToken    = errors.New("the token was not accepted by the provider")
	ErrInvalidProxy    = errors.New("invalid provider proxy request")
	ErrNoDeviceCode    = errors.New("this version of the Kaji app cannot show the code that GitHub asks for: update the app, or sign in to GitHub from Add project")
)

// Store persists encrypted JSON blobs in the daemon's internal secret store.
type Store interface {
	Get(key string) (string, bool, error)
	Set(key, value string) error
	Delete(key string) error
}

// ProviderEndpoints overrides upstream URLs for tests or self-hosted deployments.
type ProviderEndpoints struct {
	AuthURL     string
	TokenURL    string
	APIURL      string
	UserInfoURL string
}

// DeviceSignIn signs in to GitHub with a device code and keeps the token itself. GitHub's web flow is no
// alternative: it refuses to exchange a code without the app's secret, also with PKCE, and a released app has none.
type DeviceSignIn interface {
	StartWith(ctx context.Context, clientID string) (protocol.GitHubDeviceCode, error)
	Cancel() bool
	Status() (protocol.GitHubStatus, error)
}

// Options configures the daemon's provider OAuth service.
type Options struct {
	Store Store
	// GitHub is the daemon's one GitHub sign-in. Whoever makes it calls GitHubChanged when it changes.
	GitHub DeviceSignIn
	// Mask registers stored secrets with the daemon's log/output redactor.
	Mask func(name, value string)
	// ClientID returns the configured non-secret OAuth client ID for provider.
	ClientID func(provider string) string
	// ClientSecret optionally returns a confidential OAuth client secret (for example, an imported Google Desktop client).
	ClientSecret func(provider string) string
	// SaveClientID persists a non-secret client ID supplied during Start when none was configured yet.
	SaveClientID func(provider, clientID string) error
	// ExternalStatus optionally reports an existing legacy daemon connection (for example googlework).
	ExternalStatus func(provider string) (connected bool, account string, method string)
	// OnDisconnect optionally clears legacy daemon credentials when the user disconnects a provider.
	OnDisconnect func(provider string) error
	// OnChanged is called after a provider's connection state changes.
	OnChanged func(protocol.ProviderAuthStatus)
	// Endpoints optionally overrides provider URLs (tests).
	Endpoints map[string]ProviderEndpoints
	// HTTPClient overrides the outbound HTTP client (tests).
	HTTPClient *http.Client
	Log        *slog.Logger
	Now        func() time.Time
}

type providerDef struct {
	ID          string
	Name        string
	AuthURL     string
	TokenURL    string
	APIURL      string
	UserInfoURL string
	Scopes      []string
	// ScopeSep goes between the scopes, "" for the space of OAuth 2.0.
	ScopeSep     string
	ExtraAuth    map[string]string
	TokenHelpURL string
	EnvClientID  string
	DefaultCID   *string
}

var providerDefs = map[string]providerDef{
	protocol.ProviderAuthCloudflare: {
		ID:           protocol.ProviderAuthCloudflare,
		Name:         "Cloudflare",
		AuthURL:      "https://dash.cloudflare.com/oauth2/auth",
		TokenURL:     "https://dash.cloudflare.com/oauth2/token",
		APIURL:       "https://api.cloudflare.com/client/v4",
		Scopes:       []string{"account:read", "user:read", "workers:write", "workers_kv:write", "workers_routes:write", "workers_scripts:write", "workers_tail:read", "d1:write", "pages:write", "zone:read", "dns_records:edit", "offline_access"},
		TokenHelpURL: "https://dash.cloudflare.com/profile/api-tokens",
		EnvClientID:  "KAJI_CLOUDFLARE_CLIENT_ID",
		DefaultCID:   &DefaultCloudflareClientID,
	},
	protocol.ProviderAuthGitHub: {
		ID:           protocol.ProviderAuthGitHub,
		Name:         "GitHub",
		APIURL:       "https://api.github.com",
		TokenHelpURL: "https://github.com/settings/tokens",
	},
	protocol.ProviderAuthGoogle: {
		ID:           protocol.ProviderAuthGoogle,
		Name:         "Google",
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		UserInfoURL:  "https://www.googleapis.com/oauth2/v2/userinfo",
		Scopes:       []string{"openid", "email", "profile", "https://www.googleapis.com/auth/drive.file", "https://www.googleapis.com/auth/gmail.compose", "https://www.googleapis.com/auth/calendar.events"},
		ExtraAuth:    map[string]string{"access_type": "offline", "prompt": "consent"},
		TokenHelpURL: "https://developers.google.com/oauthplayground/",
		EnvClientID:  "KAJI_GOOGLE_CLIENT_ID",
		DefaultCID:   &DefaultGoogleClientID,
	},
	protocol.ProviderAuthLinear: {
		ID:           protocol.ProviderAuthLinear,
		Name:         "Linear",
		AuthURL:      "https://linear.app/oauth/authorize",
		TokenURL:     "https://api.linear.app/oauth/token",
		APIURL:       "https://api.linear.app/graphql",
		Scopes:       []string{"read", "write"},
		ScopeSep:     ",",
		TokenHelpURL: "https://linear.app/settings/api",
		EnvClientID:  "KAJI_LINEAR_CLIENT_ID",
		DefaultCID:   &DefaultLinearClientID,
	},
}

type storedCredential struct {
	Provider     string    `json:"provider"`
	Method       string    `json:"method"`
	Account      string    `json:"account,omitempty"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	TokenType    string    `json:"tokenType,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	ConnectedAt  time.Time `json:"connectedAt"`
	ClientID     string    `json:"clientId,omitempty"`
}

func (c storedCredential) String() string { return "provider credential (" + c.Provider + ")" }
func (c storedCredential) LogValue() slog.Value {
	return slog.StringValue("provider credential (" + c.Provider + ")")
}

type pendingFlow struct {
	Provider    string
	State       string
	Verifier    string
	RedirectURI string
	ClientID    string
	// Typed says that the user gave the client ID with this sign-in, so it is kept once the provider took it.
	Typed     bool
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Service owns browser OAuth flows and daemon-stored credentials for supported providers.
type Service struct {
	opts Options

	mu      sync.Mutex
	pending map[string]*pendingFlow // keyed by provider
	lastErr map[string]string       // keyed by provider

	// life ends with Close, and with it what goes on without its caller.
	life context.Context
	end  context.CancelFunc

	defaultHTTP *http.Client

	// credMu guards credential writes, per-provider mutation epochs, and refreshLocks.
	credMu       sync.Mutex
	epoch        map[string]uint64
	refreshLocks map[string]*sync.Mutex
}

// New creates a provider OAuth service and registers any existing tokens with the secret redactor.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	s := &Service{
		opts:         opts,
		pending:      make(map[string]*pendingFlow),
		lastErr:      make(map[string]string),
		epoch:        make(map[string]uint64),
		refreshLocks: make(map[string]*sync.Mutex),
		defaultHTTP: &http.Client{
			Timeout: httpTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	s.life, s.end = context.WithCancel(context.Background())
	s.MaskAll()
	return s
}

func (s *Service) refreshLock(provider string) *sync.Mutex {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	mu := s.refreshLocks[provider]
	if mu == nil {
		mu = &sync.Mutex{}
		s.refreshLocks[provider] = mu
	}
	return mu
}

func (s *Service) bumpEpoch(provider string) uint64 {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	s.epoch[provider]++
	return s.epoch[provider]
}

func (s *Service) currentEpoch(provider string) uint64 {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	return s.epoch[provider]
}

// MaskAll registers all currently stored provider tokens with Options.Mask so they are redacted from output.
func (s *Service) MaskAll() {
	if s.opts.Mask == nil {
		return
	}
	for _, id := range protocol.ProviderAuthOrder {
		if s.opts.ClientSecret != nil {
			if sec := strings.TrimSpace(s.opts.ClientSecret(id)); sec != "" {
				s.opts.Mask("PROVIDER_"+strings.ToUpper(id)+"_CLIENT_SECRET", sec)
			}
		}
		if s.opts.Store == nil {
			continue
		}
		cred, ok, err := s.load(id)
		if err != nil || !ok {
			continue
		}
		s.maskCredential(cred)
	}
}

func (s *Service) maskCredential(c storedCredential) {
	if s.opts.Mask == nil {
		return
	}
	upper := strings.ToUpper(c.Provider)
	if c.AccessToken != "" {
		s.opts.Mask("PROVIDER_"+upper+"_TOKEN", c.AccessToken)
	}
	if c.RefreshToken != "" {
		s.opts.Mask("PROVIDER_"+upper+"_REFRESH_TOKEN", c.RefreshToken)
	}
}

func (s *Service) httpClient() *http.Client {
	if s.opts.HTTPClient != nil {
		return s.opts.HTTPClient
	}
	return s.defaultHTTP
}

func (s *Service) defFor(provider string) (providerDef, error) {
	id := strings.TrimSpace(strings.ToLower(provider))
	def, ok := providerDefs[id]
	if !ok {
		return providerDef{}, fmt.Errorf("%w: %s", ErrUnknownProvider, provider)
	}
	if ep, ok := s.opts.Endpoints[id]; ok {
		if ep.AuthURL != "" {
			def.AuthURL = ep.AuthURL
		}
		if ep.TokenURL != "" {
			def.TokenURL = ep.TokenURL
		}
		if ep.APIURL != "" {
			def.APIURL = ep.APIURL
		}
		if ep.UserInfoURL != "" {
			def.UserInfoURL = ep.UserInfoURL
		}
	}
	return def, nil
}

func (s *Service) resolveClientID(def providerDef, override string) string {
	if cid := strings.TrimSpace(override); cid != "" {
		return cid
	}
	if s.opts.ClientID != nil {
		if cid := strings.TrimSpace(s.opts.ClientID(def.ID)); cid != "" {
			return cid
		}
	}
	if def.EnvClientID != "" {
		if cid := strings.TrimSpace(os.Getenv(def.EnvClientID)); cid != "" {
			return cid
		}
	}
	if def.DefaultCID != nil {
		if cid := strings.TrimSpace(*def.DefaultCID); cid != "" {
			return cid
		}
	}
	return ""
}

func (s *Service) load(provider string) (storedCredential, bool, error) {
	if s.opts.Store == nil {
		return storedCredential{}, false, nil
	}
	raw, ok, err := s.opts.Store.Get(secretKeyPrefix + provider)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return storedCredential{}, false, err
	}
	var c storedCredential
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return storedCredential{}, false, fmt.Errorf("read stored %s credential: %w", provider, err)
	}
	if strings.TrimSpace(c.AccessToken) == "" {
		return storedCredential{}, false, nil
	}
	if c.Provider == "" {
		c.Provider = provider
	}
	return c, true, nil
}

func (s *Service) save(c storedCredential) error {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	return s.saveLocked(c)
}

func (s *Service) forget(provider string) error {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	return s.opts.Store.Delete(secretKeyPrefix + provider)
}

func (s *Service) saveLocked(c storedCredential) error {
	if s.opts.Store == nil {
		return errors.New("daemon secret store is unavailable")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := s.opts.Store.Set(secretKeyPrefix+c.Provider, string(b)); err != nil {
		return err
	}
	s.maskCredential(c)
	return nil
}

// List returns the status of every supported provider in stable order.
func (s *Service) List() ([]protocol.ProviderAuthStatus, error) {
	out := make([]protocol.ProviderAuthStatus, 0, len(protocol.ProviderAuthOrder))
	for _, id := range protocol.ProviderAuthOrder {
		st, err := s.Status(id)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// Status returns one provider's connection state without exposing any secret.
func (s *Service) Status(provider string) (protocol.ProviderAuthStatus, error) {
	def, err := s.defFor(provider)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	cid := s.resolveClientID(def, "")
	st := protocol.ProviderAuthStatus{
		Provider:     def.ID,
		Name:         def.Name,
		OAuthReady:   cid != "",
		ClientID:     cid,
		TokenHelpURL: def.TokenHelpURL,
	}

	s.mu.Lock()
	now := s.opts.Now()
	if pf, ok := s.pending[def.ID]; ok {
		if now.After(pf.ExpiresAt) {
			delete(s.pending, def.ID)
		} else {
			st.Pending = true
		}
	}
	st.Error = s.lastErr[def.ID]
	s.mu.Unlock()

	var github protocol.GitHubStatus
	if def.ID == protocol.ProviderAuthGitHub && s.opts.GitHub != nil {
		if github, err = s.opts.GitHub.Status(); err != nil {
			return protocol.ProviderAuthStatus{}, err
		}
		st.Pending, st.Device = github.Pending != nil, github.Pending
		if st.Error == "" {
			st.Error = github.Error
		}
	}

	cred, ok, err := s.load(def.ID)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	if ok {
		st.Connected = true
		st.Method = cred.Method
		st.Account = cred.Account
		st.HasRefresh = cred.RefreshToken != ""
		st.ExpiresAt = cred.ExpiresAt
		st.ConnectedAt = cred.ConnectedAt
		// Why signing in again to a connected GitHub did not finish still counts.
		st.Error = github.Error
		return st, nil
	}
	if github.Connected {
		st.Connected, st.Method, st.Error = true, protocol.ProviderAuthMethodOAuth, github.Error
		if github.Login != "" {
			st.Account = "@" + github.Login
		}
		return st, nil
	}
	if s.opts.ExternalStatus != nil {
		if connected, account, method := s.opts.ExternalStatus(def.ID); connected {
			st.Connected = true
			st.Account = account
			st.Method = method
			st.Error = ""
		}
	}
	return st, nil
}

// Start begins a system-browser OAuth 2.0 + PKCE authorization flow and returns the authorize URL, or for GitHub the code to enter there.
func (s *Service) Start(ctx context.Context, req protocol.ProviderAuthStartRequest) (protocol.ProviderAuthStartResponse, error) {
	def, err := s.defFor(req.Provider)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, err
	}
	if def.ID == protocol.ProviderAuthGitHub {
		return s.startGitHub(ctx, def, req)
	}
	redirectURI, err := protocol.ValidateProviderAuthRedirectURI(req.RedirectURI)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, err
	}
	cid := s.resolveClientID(def, req.ClientID)
	if cid == "" {
		return protocol.ProviderAuthStartResponse{}, fmt.Errorf("%w: %s", ErrNoClientID, def.Name)
	}

	stateToken, err := randomURLToken(32)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, err
	}
	verifier, err := randomURLToken(32)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, err
	}
	challenge := pkceChallengeS256(verifier)

	authURL, err := url.Parse(def.AuthURL)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, fmt.Errorf("invalid auth URL: %w", err)
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cid)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", stateToken)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if len(def.Scopes) > 0 {
		q.Set("scope", strings.Join(def.Scopes, cmp.Or(def.ScopeSep, " ")))
	}
	for k, v := range def.ExtraAuth {
		q.Set(k, v)
	}
	authURL.RawQuery = q.Encode()

	now := s.opts.Now()
	expiresAt := now.Add(flowTTL)

	s.mu.Lock()
	s.pending[def.ID] = &pendingFlow{
		Provider:    def.ID,
		State:       stateToken,
		Verifier:    verifier,
		RedirectURI: redirectURI,
		ClientID:    cid,
		Typed:       strings.TrimSpace(req.ClientID) != "",
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
	}
	delete(s.lastErr, def.ID)
	s.mu.Unlock()

	if st, err := s.Status(def.ID); err == nil {
		s.notifyChanged(st)
	}

	return protocol.ProviderAuthStartResponse{
		Provider:     def.ID,
		AuthorizeURL: authURL.String(),
		State:        stateToken,
		RedirectURI:  redirectURI,
		ExpiresAt:    expiresAt,
	}, nil
}

func (s *Service) startGitHub(ctx context.Context, def providerDef, req protocol.ProviderAuthStartRequest) (protocol.ProviderAuthStartResponse, error) {
	if s.opts.GitHub == nil {
		return protocol.ProviderAuthStartResponse{}, errors.New("GitHub sign-in is unavailable")
	}
	if !req.ShowsDeviceCode {
		return protocol.ProviderAuthStartResponse{}, ErrNoDeviceCode
	}
	cid := s.resolveClientID(def, req.ClientID)
	if cid == "" {
		return protocol.ProviderAuthStartResponse{}, fmt.Errorf("%w: %s", ErrNoClientID, def.Name)
	}
	s.setError(def.ID, "")
	code, err := s.opts.GitHub.StartWith(ctx, cid)
	if err != nil {
		return protocol.ProviderAuthStartResponse{}, err
	}
	if strings.TrimSpace(req.ClientID) != "" {
		s.keepClientID(def.ID, cid)
		// The clients heard of the code before the ID was kept, and may have cancelled by now.
		s.GitHubChanged(false)
	}
	return protocol.ProviderAuthStartResponse{Provider: def.ID, AuthorizeURL: code.VerificationURL, ExpiresAt: code.ExpiresAt, Device: &code}, nil
}

// keepClientID saves a client ID that the user typed, once the provider took it: a mistyped one would hide the field to correct it.
func (s *Service) keepClientID(provider, clientID string) {
	if s.opts.SaveClientID == nil {
		return
	}
	if err := s.opts.SaveClientID(provider, clientID); err != nil {
		s.opts.Log.Warn("failed to save OAuth client ID", "provider", provider, "err", err)
	}
}

// GitHubChanged tells the clients that Options.GitHub changed. A sign-in that has just succeeded takes the place of a pasted token.
func (s *Service) GitHubChanged(signedIn bool) {
	if signedIn && s.opts.Store != nil {
		if err := s.forget(protocol.ProviderAuthGitHub); err != nil {
			s.opts.Log.Warn("the pasted GitHub token was not removed", "err", err)
		}
	}
	st, err := s.Status(protocol.ProviderAuthGitHub)
	if err != nil {
		s.opts.Log.Warn("the GitHub sign-in cannot be read", "err", err)
		return
	}
	s.notifyChanged(st)
}

// Cancel aborts a pending browser OAuth flow for provider (or all providers when empty).
func (s *Service) Cancel(provider string) {
	id := strings.TrimSpace(strings.ToLower(provider))
	if id == "" {
		for _, pid := range protocol.ProviderAuthOrder {
			s.bumpEpoch(pid)
		}
	} else {
		s.bumpEpoch(id)
	}
	s.cancelPending(provider)
}

func (s *Service) cancelPending(provider string) {
	if id := strings.TrimSpace(strings.ToLower(provider)); s.opts.GitHub != nil && (id == "" || id == protocol.ProviderAuthGitHub) {
		s.opts.GitHub.Cancel()
	}
	var changed []string
	s.mu.Lock()
	if strings.TrimSpace(provider) == "" {
		for id := range s.pending {
			delete(s.pending, id)
			changed = append(changed, id)
		}
	} else {
		id := strings.TrimSpace(strings.ToLower(provider))
		if _, ok := s.pending[id]; ok {
			delete(s.pending, id)
			changed = append(changed, id)
		}
	}
	s.mu.Unlock()
	for _, id := range changed {
		if st, err := s.Status(id); err == nil {
			s.notifyChanged(st)
		}
	}
}

// Complete finishes an in-flight OAuth flow from a deep-link callback, exchanges the
// authorization code with PKCE on the daemon, verifies the account, and seals the token.
func (s *Service) Complete(ctx context.Context, req protocol.ProviderAuthCompleteRequest) (protocol.ProviderAuthStatus, error) {
	stateToken := strings.TrimSpace(req.State)
	if stateToken == "" {
		return protocol.ProviderAuthStatus{}, ErrInvalidState
	}
	wantProvider := strings.TrimSpace(strings.ToLower(req.Provider))

	flow := s.consumePendingFlow(wantProvider, stateToken)
	if flow == nil {
		return protocol.ProviderAuthStatus{}, ErrInvalidState
	}

	if errCode := strings.TrimSpace(req.Error); errCode != "" {
		msg := strings.TrimSpace(req.ErrorDescription)
		if msg == "" {
			if errCode == "access_denied" {
				msg = "Sign-in was canceled in the browser."
			} else {
				msg = errCode
			}
		}
		s.setError(flow.Provider, msg)
		if st, err := s.Status(flow.Provider); err == nil {
			s.notifyChanged(st)
		}
		return protocol.ProviderAuthStatus{}, errors.New(msg)
	}

	code := strings.TrimSpace(req.Code)
	if code == "" {
		msg := "The browser returned without an authorization code."
		s.setError(flow.Provider, msg)
		if st, err := s.Status(flow.Provider); err == nil {
			s.notifyChanged(st)
		}
		return protocol.ProviderAuthStatus{}, errors.New(msg)
	}

	def, err := s.defFor(flow.Provider)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	startEpoch := s.currentEpoch(def.ID)

	// The sign-in was taken off the list above and a code works once, so the exchange goes on when the caller's connection is lost, as that of a phone coming back from the browser is.
	ctx, cancel := s.outliving(ctx)
	defer cancel()
	tok, err := s.exchangeCode(ctx, def, flow, code)
	if err != nil {
		s.setError(def.ID, err.Error())
		if st, stErr := s.Status(def.ID); stErr == nil {
			s.notifyChanged(st)
		}
		return protocol.ProviderAuthStatus{}, err
	}

	if flow.Typed {
		s.keepClientID(def.ID, flow.ClientID)
	}

	account, err := s.verifyToken(ctx, def, tok.AccessToken, protocol.ProviderAuthMethodOAuth)
	if err != nil {
		s.setError(def.ID, err.Error())
		if st, stErr := s.Status(def.ID); stErr == nil {
			s.notifyChanged(st)
		}
		return protocol.ProviderAuthStatus{}, err
	}

	now := s.opts.Now()
	cred := storedCredential{
		Provider:     def.ID,
		Method:       protocol.ProviderAuthMethodOAuth,
		Account:      account,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Scope:        tok.Scope,
		ConnectedAt:  now,
		ClientID:     flow.ClientID,
	}
	if tok.ExpiresIn > 0 {
		cred.ExpiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	s.credMu.Lock()
	if s.epoch[def.ID] != startEpoch {
		s.credMu.Unlock()
		return protocol.ProviderAuthStatus{}, ErrInvalidState
	}
	s.epoch[def.ID]++
	err = s.saveLocked(cred)
	s.credMu.Unlock()
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	s.setError(def.ID, "")

	st, err := s.Status(def.ID)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	s.notifyChanged(st)
	return st, nil
}

// SaveToken validates and stores a manually pasted API token as an advanced fallback.
func (s *Service) SaveToken(ctx context.Context, req protocol.ProviderAuthSaveTokenRequest) (protocol.ProviderAuthStatus, error) {
	def, err := s.defFor(req.Provider)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	raw := strings.TrimSpace(req.Token)
	if raw == "" {
		return protocol.ProviderAuthStatus{}, ErrInvalidToken
	}
	startEpoch := s.currentEpoch(def.ID)

	account, err := s.verifyToken(ctx, def, raw, protocol.ProviderAuthMethodToken)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}

	cred := storedCredential{
		Provider:    def.ID,
		Method:      protocol.ProviderAuthMethodToken,
		Account:     account,
		AccessToken: raw,
		ConnectedAt: s.opts.Now(),
	}
	s.credMu.Lock()
	if s.epoch[def.ID] != startEpoch {
		s.credMu.Unlock()
		return protocol.ProviderAuthStatus{}, ErrInvalidState
	}
	s.epoch[def.ID]++
	err = s.saveLocked(cred)
	s.credMu.Unlock()
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	s.cancelPending(def.ID)
	s.setError(def.ID, "")

	st, err := s.Status(def.ID)
	if err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	s.notifyChanged(st)
	return st, nil
}

// Disconnect removes the stored credential for provider from the daemon.
func (s *Service) Disconnect(provider string) error {
	def, err := s.defFor(provider)
	if err != nil {
		return err
	}
	s.bumpEpoch(def.ID)
	s.cancelPending(def.ID)
	s.setError(def.ID, "")
	if s.opts.Store != nil {
		if err := s.forget(def.ID); err != nil {
			return err
		}
	}
	if s.opts.OnDisconnect != nil {
		if err := s.opts.OnDisconnect(def.ID); err != nil {
			return err
		}
	}
	if st, err := s.Status(def.ID); err == nil {
		s.notifyChanged(st)
	}
	return nil
}

// Token returns a valid access token for daemon-internal callers, refreshing OAuth tokens when needed.
func (s *Service) Token(ctx context.Context, provider string) (string, error) {
	def, err := s.defFor(provider)
	if err != nil {
		return "", err
	}
	cred, ok, err := s.load(def.ID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotConnected
	}
	if cred.RefreshToken == "" {
		if !cred.ExpiresAt.IsZero() && !s.opts.Now().Before(cred.ExpiresAt) {
			return "", ErrNotConnected
		}
		return cred.AccessToken, nil
	}
	if cred.ExpiresAt.IsZero() || s.opts.Now().Add(refreshMargin).Before(cred.ExpiresAt) {
		return cred.AccessToken, nil
	}

	rmu := s.refreshLock(def.ID)
	rmu.Lock()
	defer rmu.Unlock()

	cred, ok, err = s.load(def.ID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotConnected
	}
	if cred.RefreshToken == "" {
		if !cred.ExpiresAt.IsZero() && !s.opts.Now().Before(cred.ExpiresAt) {
			return "", ErrNotConnected
		}
		return cred.AccessToken, nil
	}
	if cred.ExpiresAt.IsZero() || s.opts.Now().Add(refreshMargin).Before(cred.ExpiresAt) {
		return cred.AccessToken, nil
	}

	// Providers accept a refresh token once, so its answer is kept also when the caller goes away meanwhile.
	rctx, cancel := s.outliving(ctx)
	defer cancel()
	tok, err := s.refreshToken(rctx, def, cred)
	if err != nil {
		return "", err
	}
	s.credMu.Lock()
	defer s.credMu.Unlock()
	now, ok, err := s.load(def.ID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotConnected
	}
	if now.AccessToken != cred.AccessToken || now.RefreshToken != cred.RefreshToken {
		return now.AccessToken, nil
	}
	cred.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		cred.RefreshToken = tok.RefreshToken
	}
	if tok.TokenType != "" {
		cred.TokenType = tok.TokenType
	}
	lifetime := assumedLifetime
	if tok.ExpiresIn > 0 {
		lifetime = time.Duration(tok.ExpiresIn) * time.Second
	}
	cred.ExpiresAt = s.opts.Now().Add(lifetime)
	if err := s.saveLocked(cred); err != nil {
		return "", err
	}
	return cred.AccessToken, nil
}

// Proxy forwards a validated Cloudflare API request signed with the daemon's stored credential.
func (s *Service) Proxy(ctx context.Context, req protocol.ProviderAuthProxyRequest) (protocol.ProviderAuthProxyResponse, error) {
	provider := strings.TrimSpace(strings.ToLower(req.Provider))
	if provider != protocol.ProviderAuthCloudflare {
		return protocol.ProviderAuthProxyResponse{}, fmt.Errorf("%w: proxy is only supported for cloudflare", ErrInvalidProxy)
	}
	def, err := s.defFor(provider)
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return protocol.ProviderAuthProxyResponse{}, fmt.Errorf("%w: unsupported method %q", ErrInvalidProxy, req.Method)
	}
	targetURL, err := resolveProxyURL(def.APIURL, req.Path)
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}
	if len(req.Body) > maxProxyBody {
		return protocol.ProviderAuthProxyResponse{}, fmt.Errorf("%w: request body exceeds limit", ErrInvalidProxy)
	}

	token, err := s.Token(ctx, provider)
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}

	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}
	for k, v := range req.Headers {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "content-type", "accept", "if-match", "if-none-match", "x-cloudflare-account-id":
			httpReq.Header.Set(k, v)
		}
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, err := s.httpClient().Do(httpReq)
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyBody+1))
	if err != nil {
		return protocol.ProviderAuthProxyResponse{}, err
	}
	if len(respBody) > maxProxyBody {
		return protocol.ProviderAuthProxyResponse{}, fmt.Errorf("%w: response body exceeds limit", ErrInvalidProxy)
	}

	headers := make(map[string]string)
	for _, h := range []string{"Content-Type", "CF-Ray", "Retry-After", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			headers[h] = v
		}
	}
	return protocol.ProviderAuthProxyResponse{
		Status:  resp.StatusCode,
		Headers: headers,
		Body:    respBody,
	}, nil
}

// ActiveWork reports in-flight OAuth flows for the daemon restart gate.
func (s *Service) ActiveWork() []protocol.DaemonBusyWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	var work []protocol.DaemonBusyWork
	for id, pf := range s.pending {
		if now.After(pf.ExpiresAt) {
			delete(s.pending, id)
			continue
		}
		def := providerDefs[id]
		work = append(work, protocol.DaemonBusyWork{
			Kind:  protocol.BusyWorkOAuth,
			ID:    "provider_oauth:" + id,
			Title: def.Name + " OAuth",
		})
	}
	return work
}

func (s *Service) consumePendingFlow(provider, stateToken string) *pendingFlow {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	for id, pf := range s.pending {
		if now.After(pf.ExpiresAt) {
			delete(s.pending, id)
			continue
		}
		if provider != "" && id != provider {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(pf.State), []byte(stateToken)) == 1 {
			delete(s.pending, id)
			return pf
		}
	}
	return nil
}

// outliving returns a context for what a provider accepts once: it goes on without the caller of ctx, for httpTimeout at most, and ends with the service.
func (s *Service) outliving(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpTimeout)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() { stop(); cancel() }
}

// Close cancels the sign-ins that wait and ends what goes on without its caller.
func (s *Service) Close() {
	s.end()
	s.Cancel("")
}

func (s *Service) setError(provider, msg string) {
	s.mu.Lock()
	if msg == "" {
		delete(s.lastErr, provider)
	} else {
		s.lastErr[provider] = msg
	}
	s.mu.Unlock()
}

func (s *Service) notifyChanged(st protocol.ProviderAuthStatus) {
	if s.opts.OnChanged != nil {
		s.opts.OnChanged(st)
	}
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (s *Service) exchangeCode(ctx context.Context, def providerDef, flow *pendingFlow, code string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", flow.RedirectURI)
	form.Set("client_id", flow.ClientID)
	form.Set("code_verifier", flow.Verifier)
	if s.opts.ClientSecret != nil {
		if secret := strings.TrimSpace(s.opts.ClientSecret(def.ID)); secret != "" {
			form.Set("client_secret", secret)
		}
	}
	return s.postTokenForm(ctx, def, form)
}

func (s *Service) refreshToken(ctx context.Context, def providerDef, cred storedCredential) (tokenResponse, error) {
	cid := s.resolveClientID(def, cred.ClientID)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cred.RefreshToken)
	if cid != "" {
		form.Set("client_id", cid)
	}
	if s.opts.ClientSecret != nil {
		if secret := strings.TrimSpace(s.opts.ClientSecret(def.ID)); secret != "" {
			form.Set("client_secret", secret)
		}
	}
	return s.postTokenForm(ctx, def, form)
}

func (s *Service) postTokenForm(ctx context.Context, def providerDef, form url.Values) (tokenResponse, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, def.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(httpReq)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("contact %s to finish sign-in: %w", def.Name, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, err
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		if vals, qErr := url.ParseQuery(string(body)); qErr == nil && (vals.Get("access_token") != "" || vals.Get("error") != "") {
			tr.AccessToken = vals.Get("access_token")
			tr.RefreshToken = vals.Get("refresh_token")
			tr.TokenType = vals.Get("token_type")
			tr.Scope = vals.Get("scope")
			tr.Error = vals.Get("error")
			tr.ErrorDesc = vals.Get("error_description")
		} else if resp.StatusCode >= 400 {
			return tokenResponse{}, fmt.Errorf("%s rejected the sign-in (HTTP %d)", def.Name, resp.StatusCode)
		} else {
			return tokenResponse{}, fmt.Errorf("unexpected response from %s sign-in", def.Name)
		}
	}
	if tr.Error != "" {
		msg := strings.TrimSpace(tr.ErrorDesc)
		if msg == "" {
			msg = tr.Error
		}
		return tokenResponse{}, fmt.Errorf("%s sign-in failed: %s", def.Name, msg)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.TrimSpace(tr.AccessToken) == "" {
		return tokenResponse{}, fmt.Errorf("%s did not return an access token", def.Name)
	}
	return tr, nil
}

func (s *Service) verifyToken(ctx context.Context, def providerDef, token, method string) (string, error) {
	switch def.ID {
	case protocol.ProviderAuthCloudflare:
		return s.verifyCloudflare(ctx, def, token)
	case protocol.ProviderAuthGitHub:
		return s.verifyGitHub(ctx, def, token)
	case protocol.ProviderAuthGoogle:
		return s.verifyGoogle(ctx, def, token)
	case protocol.ProviderAuthLinear:
		return s.verifyLinear(ctx, def, token, method)
	default:
		return "", ErrUnknownProvider
	}
}

func (s *Service) verifyCloudflare(ctx context.Context, def providerDef, token string) (string, error) {
	base := strings.TrimRight(def.APIURL, "/")
	// Try reading user email first (often allowed for OAuth and user tokens).
	var email string
	var userResp struct {
		Success bool `json:"success"`
		Result  struct {
			Email string `json:"email"`
		} `json:"result"`
	}
	if status, err := s.doJSON(ctx, http.MethodGet, base+"/user", "Bearer "+token, nil, &userResp); err == nil && status >= 200 && status < 300 && userResp.Success && userResp.Result.Email != "" {
		email = userResp.Result.Email
	}

	// Verify the credential reaches at least one Cloudflare account.
	var acctResp struct {
		Success bool `json:"success"`
		Result  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"result"`
	}
	status, err := s.doJSON(ctx, http.MethodGet, base+"/accounts?per_page=1", "Bearer "+token, nil, &acctResp)
	if err != nil {
		return "", fmt.Errorf("could not reach Cloudflare: %w", err)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || !acctResp.Success {
		return "", fmt.Errorf("%w: Cloudflare did not accept this sign-in", ErrInvalidToken)
	}
	if len(acctResp.Result) == 0 {
		return "", fmt.Errorf("%w: this Cloudflare credential does not have access to any account", ErrInvalidToken)
	}
	if email != "" {
		return email, nil
	}
	if acctResp.Result[0].Name != "" {
		return acctResp.Result[0].Name, nil
	}
	return "Cloudflare account", nil
}

func (s *Service) verifyGitHub(ctx context.Context, def providerDef, token string) (string, error) {
	base := strings.TrimRight(def.APIURL, "/")
	var me struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	status, err := s.doJSON(ctx, http.MethodGet, base+"/user", "Bearer "+token, nil, &me)
	if err != nil {
		return "", fmt.Errorf("could not reach GitHub: %w", err)
	}
	if status < 200 || status >= 300 || strings.TrimSpace(me.Login) == "" {
		return "", fmt.Errorf("%w: GitHub did not accept this sign-in", ErrInvalidToken)
	}
	return "@" + me.Login, nil
}

func (s *Service) verifyGoogle(ctx context.Context, def providerDef, token string) (string, error) {
	var me struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	status, err := s.doJSON(ctx, http.MethodGet, def.UserInfoURL, "Bearer "+token, nil, &me)
	if err != nil {
		return "", fmt.Errorf("could not reach Google: %w", err)
	}
	if status < 200 || status >= 300 || (strings.TrimSpace(me.Email) == "" && strings.TrimSpace(me.Name) == "") {
		return "", fmt.Errorf("%w: Google did not accept this sign-in", ErrInvalidToken)
	}
	if me.Email != "" {
		return me.Email, nil
	}
	return me.Name, nil
}

func (s *Service) verifyLinear(ctx context.Context, def providerDef, token, method string) (string, error) {
	authHeader := token
	if method == protocol.ProviderAuthMethodOAuth || (!strings.HasPrefix(token, "lin_api_") && !strings.HasPrefix(strings.ToLower(token), "bearer ")) {
		authHeader = "Bearer " + token
	}
	payload := map[string]any{"query": "query { viewer { name email } }"}
	var resp struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data struct {
			Viewer struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"viewer"`
		} `json:"data"`
	}
	status, err := s.doJSON(ctx, http.MethodPost, def.APIURL, authHeader, payload, &resp)
	if err != nil {
		return "", fmt.Errorf("could not reach Linear: %w", err)
	}
	if status < 200 || status >= 300 || len(resp.Errors) > 0 {
		return "", fmt.Errorf("%w: Linear did not accept this sign-in", ErrInvalidToken)
	}
	if resp.Data.Viewer.Email != "" {
		return resp.Data.Viewer.Email, nil
	}
	if resp.Data.Viewer.Name != "" {
		return resp.Data.Viewer.Name, nil
	}
	return "Linear account", nil
}

func (s *Service) doJSON(ctx context.Context, method, targetURL, authHeader string, body any, dst any) (int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, r)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if dst != nil && len(data) > 0 {
		_ = json.Unmarshal(data, dst)
	}
	return resp.StatusCode, nil
}

func resolveProxyURL(baseAPI, relPath string) (string, error) {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidProxy)
	}
	if strings.ContainsAny(relPath, "\r\n") || strings.Contains(relPath, "://") || strings.HasPrefix(relPath, "//") {
		return "", fmt.Errorf("%w: path must be relative", ErrInvalidProxy)
	}
	pathOnly := relPath
	rawQuery := ""
	if idx := strings.IndexByte(relPath, '?'); idx >= 0 {
		pathOnly = relPath[:idx]
		rawQuery = relPath[idx+1:]
	}
	if strings.ContainsAny(pathOnly, "#") {
		return "", fmt.Errorf("%w: fragment is not allowed in proxy path", ErrInvalidProxy)
	}
	pathOnly = strings.TrimPrefix(pathOnly, "/")
	for _, seg := range strings.Split(pathOnly, "/") {
		cur := seg
		for range 4 {
			if cur == ".." || cur == "." || strings.ContainsAny(cur, `/\`) {
				return "", fmt.Errorf("%w: path traversal is not allowed", ErrInvalidProxy)
			}
			next, err := url.PathUnescape(cur)
			if err != nil {
				return "", fmt.Errorf("%w: invalid percent-encoding in path", ErrInvalidProxy)
			}
			if next == cur {
				break
			}
			cur = next
		}
		if cur == ".." || cur == "." || strings.ContainsAny(cur, `/\`) {
			return "", fmt.Errorf("%w: path traversal is not allowed", ErrInvalidProxy)
		}
	}
	base, err := url.Parse(strings.TrimRight(baseAPI, "/") + "/")
	if err != nil {
		return "", err
	}
	joined := strings.TrimRight(base.String(), "/") + "/" + pathOnly
	if rawQuery != "" {
		joined += "?" + rawQuery
	}
	parsed, err := url.Parse(joined)
	if err != nil || parsed.Host != base.Host || parsed.Scheme != base.Scheme {
		return "", fmt.Errorf("%w: target left provider host", ErrInvalidProxy)
	}
	return parsed.String(), nil
}

func randomURLToken(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
