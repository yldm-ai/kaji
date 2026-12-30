package protocol

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Provider OAuth RPC and push event message types.
// No message returned by the daemon ever carries a secret token.
const (
	MsgProviderAuthListReq        = "provider_auth.list.request"
	MsgProviderAuthListResp       = "provider_auth.list.response"
	MsgProviderAuthStartReq       = "provider_auth.start.request"
	MsgProviderAuthStartResp      = "provider_auth.start.response"
	MsgProviderAuthCompleteReq    = "provider_auth.complete.request"
	MsgProviderAuthCompleteResp   = "provider_auth.complete.response"
	MsgProviderAuthCancelReq      = "provider_auth.cancel.request"
	MsgProviderAuthCancelResp     = "provider_auth.cancel.response"
	MsgProviderAuthSaveTokenReq   = "provider_auth.save_token.request"
	MsgProviderAuthSaveTokenResp  = "provider_auth.save_token.response"
	MsgProviderAuthDisconnectReq  = "provider_auth.disconnect.request"
	MsgProviderAuthDisconnectResp = "provider_auth.disconnect.response"
	MsgProviderAuthProxyReq       = "provider_auth.proxy.request"
	MsgProviderAuthProxyResp      = "provider_auth.proxy.response"
	MsgProviderAuthChangedEvent   = "provider_auth.changed"
)

// ProviderAuthID identifies an external service signed in via the daemon.
const (
	ProviderAuthCloudflare = "cloudflare"
	ProviderAuthGitHub     = "github"
	ProviderAuthGoogle     = "google"
	ProviderAuthLinear     = "linear"
)

// ProviderAuthOrder is the stable display order of supported OAuth providers.
var ProviderAuthOrder = []string{
	ProviderAuthCloudflare,
	ProviderAuthGitHub,
	ProviderAuthGoogle,
	ProviderAuthLinear,
}

// ValidProviderAuthID reports whether id is a supported provider identifier.
func ValidProviderAuthID(id string) bool {
	return slices.Contains(ProviderAuthOrder, strings.TrimSpace(strings.ToLower(id)))
}

// ProviderAuthMethod records how the daemon obtained its stored credential.
const (
	ProviderAuthMethodOAuth = "oauth"
	ProviderAuthMethodToken = "token"
)

// ProviderAuthCallbackURI is the system-browser deep link that returns OAuth authorization codes to Kaji.
const ProviderAuthCallbackURI = "kaji://oauth/callback"

// ValidateProviderAuthRedirectURI ensures an OAuth redirect URI only targets
// Kaji's registered deep-link scheme or an explicit loopback callback listener.
func ValidateProviderAuthRedirectURI(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ProviderAuthCallbackURI, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid redirect URI: %w", err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("redirect URI must not include credentials, query parameters, or fragments")
	}
	switch strings.ToLower(u.Scheme) {
	case "kaji", "paseo":
		if strings.EqualFold(u.Host, "oauth") && u.Path == "/callback" {
			return strings.ToLower(u.Scheme) + "://oauth/callback", nil
		}
		return "", fmt.Errorf("unsupported app callback URI %q", raw)
	case "http":
		host := u.Hostname()
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return "", fmt.Errorf("HTTP redirect URI must use loopback")
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port <= 0 || port >= 1<<16 {
			return "", fmt.Errorf("HTTP redirect URI must include a valid port")
		}
		if u.Path != "/callback" && u.Path != "/oauth/callback" {
			return "", fmt.Errorf("HTTP redirect URI path must be /callback or /oauth/callback")
		}
		return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + u.Path, nil
	default:
		return "", fmt.Errorf("unsupported redirect URI scheme %q", u.Scheme)
	}
}

// ProviderOAuthConfig stores non-secret public OAuth app client IDs in daemon config.
type ProviderOAuthConfig struct {
	CloudflareClientID string `json:"cloudflareClientId,omitempty" yaml:"cloudflare_client_id,omitempty"`
	GitHubClientID     string `json:"githubClientId,omitempty" yaml:"github_client_id,omitempty"`
	GoogleClientID     string `json:"googleClientId,omitempty" yaml:"google_client_id,omitempty"`
	LinearClientID     string `json:"linearClientId,omitempty" yaml:"linear_client_id,omitempty"`
}

// ProviderAuthStatus describes one provider's connection state on the daemon.
// It never carries raw access tokens, refresh tokens, or API tokens.
type ProviderAuthStatus struct {
	Provider     string    `json:"provider"`
	Name         string    `json:"name"`
	Connected    bool      `json:"connected"`
	Method       string    `json:"method,omitempty"`
	Account      string    `json:"account,omitempty"`
	OAuthReady   bool      `json:"oauthReady"`
	ClientID     string    `json:"clientId,omitempty"`
	Pending      bool      `json:"pending,omitempty"`
	HasRefresh   bool      `json:"hasRefresh,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	ConnectedAt  time.Time `json:"connectedAt,omitempty"`
	Error        string    `json:"error,omitempty"`
	TokenHelpURL string    `json:"tokenHelpUrl,omitempty"`
}

// ProviderAuthListResponse returns the status of every supported provider.
type ProviderAuthListResponse struct {
	Providers []ProviderAuthStatus `json:"providers"`
}

// ProviderAuthStartRequest begins a system-browser OAuth 2.0 + PKCE authorization flow.
type ProviderAuthStartRequest struct {
	Provider    string `json:"provider"`
	RedirectURI string `json:"redirectUri,omitempty"`
	// ClientID optionally supplies a public OAuth app client ID when the daemon has none configured yet.
	ClientID string `json:"clientId,omitempty"`
}

// ProviderAuthStartResponse gives the client the browser authorization URL to open.
type ProviderAuthStartResponse struct {
	Provider     string    `json:"provider"`
	AuthorizeURL string    `json:"authorizeUrl"`
	State        string    `json:"state"`
	RedirectURI  string    `json:"redirectUri"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// ProviderAuthCompleteRequest finishes an in-flight OAuth flow using the deep-link callback parameters.
type ProviderAuthCompleteRequest struct {
	Provider         string `json:"provider,omitempty"`
	State            string `json:"state"`
	Code             string `json:"code,omitempty"`
	Error            string `json:"error,omitempty"`
	ErrorDescription string `json:"errorDescription,omitempty"`
}

// ProviderAuthCompleteResponse returns the updated provider status after token exchange and secure daemon storage.
type ProviderAuthCompleteResponse struct {
	Status ProviderAuthStatus `json:"status"`
}

// ProviderAuthCancelRequest cancels a pending browser OAuth flow for Provider (or all if empty).
type ProviderAuthCancelRequest struct {
	Provider string `json:"provider,omitempty"`
}

// ProviderAuthSaveTokenRequest stores a manually pasted API token as an advanced fallback.
// The daemon validates the token, encrypts it in its internal secret store, and never returns it.
type ProviderAuthSaveTokenRequest struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
}

// ProviderAuthSaveTokenResponse returns the verified provider status after storing a fallback token.
type ProviderAuthSaveTokenResponse struct {
	Status ProviderAuthStatus `json:"status"`
}

// ProviderAuthDisconnectRequest removes the daemon's stored credential for Provider.
type ProviderAuthDisconnectRequest struct {
	Provider string `json:"provider"`
}

// ProviderAuthChangedEvent notifies connected clients whenever a provider's connection state changes.
type ProviderAuthChangedEvent struct {
	Status ProviderAuthStatus `json:"status"`
}

// ProviderAuthProxyRequest forwards an authenticated API request through the daemon so
// tokens remain sealed on the daemon instead of being sent to client devices.
type ProviderAuthProxyRequest struct {
	Provider string            `json:"provider"`
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     []byte            `json:"body,omitempty"`
}

// ProviderAuthProxyResponse carries the upstream provider HTTP response back to the client.
type ProviderAuthProxyResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
}
