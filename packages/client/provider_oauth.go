package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProviderAuthList returns the connection status of all supported external OAuth providers on the daemon.
func (c *Client) ProviderAuthList(ctx context.Context) ([]protocol.ProviderAuthStatus, error) {
	var out protocol.ProviderAuthListResponse
	if err := c.Call(ctx, protocol.MsgProviderAuthListReq, nil, &out); err != nil {
		return nil, err
	}
	return out.Providers, nil
}

// ProviderAuthStart begins a system-browser OAuth 2.0 + PKCE flow for the requested provider.
func (c *Client) ProviderAuthStart(ctx context.Context, req protocol.ProviderAuthStartRequest) (protocol.ProviderAuthStartResponse, error) {
	var out protocol.ProviderAuthStartResponse
	return out, c.Call(ctx, protocol.MsgProviderAuthStartReq, req, &out)
}

// ProviderAuthComplete completes an in-flight OAuth flow using callback deep-link parameters.
func (c *Client) ProviderAuthComplete(ctx context.Context, req protocol.ProviderAuthCompleteRequest) (protocol.ProviderAuthStatus, error) {
	var out protocol.ProviderAuthCompleteResponse
	if err := c.Call(ctx, protocol.MsgProviderAuthCompleteReq, req, &out); err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	return out.Status, nil
}

// ProviderAuthCancel cancels an in-flight OAuth flow for provider (or all providers when empty).
func (c *Client) ProviderAuthCancel(ctx context.Context, provider string) error {
	return c.Call(ctx, protocol.MsgProviderAuthCancelReq, protocol.ProviderAuthCancelRequest{Provider: provider}, nil)
}

// ProviderAuthSaveToken validates and stores an advanced fallback API token securely on the daemon.
func (c *Client) ProviderAuthSaveToken(ctx context.Context, provider, token string) (protocol.ProviderAuthStatus, error) {
	var out protocol.ProviderAuthSaveTokenResponse
	if err := c.Call(ctx, protocol.MsgProviderAuthSaveTokenReq, protocol.ProviderAuthSaveTokenRequest{
		Provider: provider,
		Token:    token,
	}, &out); err != nil {
		return protocol.ProviderAuthStatus{}, err
	}
	return out.Status, nil
}

// ProviderAuthDisconnect removes the daemon's stored credential for provider.
func (c *Client) ProviderAuthDisconnect(ctx context.Context, provider string) error {
	return c.Call(ctx, protocol.MsgProviderAuthDisconnectReq, protocol.ProviderAuthDisconnectRequest{Provider: provider}, nil)
}

// ProviderAuthProxy forwards a validated Cloudflare API request through the daemon using its sealed credential.
func (c *Client) ProviderAuthProxy(ctx context.Context, req protocol.ProviderAuthProxyRequest) (protocol.ProviderAuthProxyResponse, error) {
	var out protocol.ProviderAuthProxyResponse
	return out, c.Call(ctx, protocol.MsgProviderAuthProxyReq, req, &out)
}

// CloudflareOverview returns the connected Cloudflare account, domains, Workers, R2 buckets, D1 databases, and agent actions.
func (c *Client) CloudflareOverview(ctx context.Context, req protocol.CloudflareOverviewRequest) (protocol.CloudflareOverview, error) {
	var out protocol.CloudflareOverviewResponse
	if err := c.Call(ctx, protocol.MsgProviderAuthCloudflareOverviewReq, req, &out); err != nil {
		return protocol.CloudflareOverview{}, err
	}
	return out.Overview, nil
}
