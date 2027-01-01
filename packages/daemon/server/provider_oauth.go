//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/daemon/automation/googlework"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth"
	"github.com/yldm-ai/kaji/packages/daemon/system/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProviderAuthOptions overrides upstream provider OAuth endpoints in tests.
type ProviderAuthOptions struct {
	Endpoints  map[string]providerauth.ProviderEndpoints
	HTTPClient *http.Client
}

// gitHubClientID is the OAuth app for every GitHub sign-in of this daemon. Both dialogs keep one the user enters in Projects.
func (d *Daemon) gitHubClientID() string {
	cfg := d.cfgMgr.Config()
	builtIn := githubauth.DefaultClientID
	if gh := d.opts.GitHub; gh != nil {
		builtIn = gh.ClientID
	}
	for _, id := range []string{cfg.Projects.GitHubClientID, cfg.ProviderOAuth.GitHubClientID, os.Getenv("KAJI_GITHUB_CLIENT_ID"), builtIn} {
		if id = strings.TrimSpace(id); id != "" {
			return id
		}
	}
	return ""
}

func (d *Daemon) newProviderAuth() *providerauth.Service {
	opts := providerauth.Options{
		Store:  internalSecretStore{svc: d.secrets},
		GitHub: d.imports.github,
		Mask:   d.secrets.Mask,
		ClientID: func(provider string) string {
			cfg := d.cfgMgr.Config()
			switch provider {
			case protocol.ProviderAuthCloudflare:
				return strings.TrimSpace(cfg.ProviderOAuth.CloudflareClientID)
			case protocol.ProviderAuthGitHub:
				return d.gitHubClientID()
			case protocol.ProviderAuthGoogle:
				if cid := strings.TrimSpace(cfg.ProviderOAuth.GoogleClientID); cid != "" {
					return cid
				}
				if c, err := googlework.LoadClient(d.googleWorkStore()); err == nil && strings.TrimSpace(c.ID) != "" {
					return strings.TrimSpace(c.ID)
				}
				return ""
			case protocol.ProviderAuthLinear:
				return strings.TrimSpace(cfg.ProviderOAuth.LinearClientID)
			default:
				return ""
			}
		},
		ClientSecret: func(provider string) string {
			if provider == protocol.ProviderAuthGoogle {
				if c, err := googlework.LoadClient(d.googleWorkStore()); err == nil && strings.TrimSpace(c.Secret) != "" {
					return strings.TrimSpace(c.Secret)
				}
			}
			return ""
		},
		SaveClientID: func(provider, clientID string) error {
			clientID = strings.TrimSpace(clientID)
			if clientID == "" {
				return nil
			}
			_, err := d.cfgMgr.UpdateConfig(func(cfg *protocol.DaemonConfig) {
				switch provider {
				case protocol.ProviderAuthCloudflare:
					cfg.ProviderOAuth.CloudflareClientID = clientID
				case protocol.ProviderAuthGitHub:
					cfg.Projects.GitHubClientID = clientID
				case protocol.ProviderAuthGoogle:
					cfg.ProviderOAuth.GoogleClientID = clientID
				case protocol.ProviderAuthLinear:
					cfg.ProviderOAuth.LinearClientID = clientID
				}
			})
			return err
		},
		ExternalStatus: func(provider string) (bool, string, string) {
			switch provider {
			case protocol.ProviderAuthGoogle:
				if acct, err := googlework.Load(d.googleWorkStore()); err == nil && acct.Email != "" {
					return true, acct.Email, protocol.ProviderAuthMethodOAuth
				}
			}
			return false, "", ""
		},
		OnDisconnect: func(provider string) error {
			switch provider {
			case protocol.ProviderAuthGitHub:
				return d.imports.github.Disconnect()
			case protocol.ProviderAuthGoogle:
				if d.googlework.closeAll() {
					d.busyChanged()
				}
				d.googlework.credMu.Lock()
				d.googlework.credEpoch++
				store := d.googleWorkStore()
				_ = store.Delete(googlework.PendingClientKey)
				err := store.Delete(googlework.Key)
				d.googlework.credMu.Unlock()
				return err
			}
			return nil
		},
		OnChanged: func(st protocol.ProviderAuthStatus) {
			d.broadcastProviderAuthChanged(st)
		},
		Log: d.logger(),
	}
	if p := d.opts.ProviderAuth; p != nil {
		opts.Endpoints = p.Endpoints
		opts.HTTPClient = p.HTTPClient
	}
	svc := providerauth.New(opts)

	// Allow Git and Linear issue fetchers to use daemon-stored OAuth/fallback tokens while keeping the rotating GitHub token pool first.
	prevGitHubToken := d.git.GitHubToken
	d.git.GitHubToken = func(ctx context.Context) string {
		if d.githubTokens != nil {
			if token := d.githubTokens.Token(ctx); token != "" {
				return token
			}
		}
		if token, err := svc.Token(ctx, protocol.ProviderAuthGitHub); err == nil && token != "" {
			return token
		}
		if prevGitHubToken != nil {
			return prevGitHubToken(ctx)
		}
		return ""
	}
	d.git.LinearToken = func(ctx context.Context) string {
		token, err := svc.Token(ctx, protocol.ProviderAuthLinear)
		if err != nil && !errors.Is(err, providerauth.ErrNotConnected) {
			d.logger().Warn("the Linear sign-in is not usable", "err", err)
		}
		return token
	}
	return svc
}

// maySignIn reports whether a session with perms may start the GitHub sign-in, on the Connected accounts page or in Add project. The code of one that waits is only for these sessions: whoever enters it on GitHub decides which account the daemon signs in to.
func maySignIn(perms sessionPermissions) bool {
	return perms.has(protocol.PermDaemonManage) || perms.has(protocol.PermWorkspaceManage)
}

func (d *Daemon) broadcastProviderAuthChanged(st protocol.ProviderAuthStatus) {
	if st.Device == nil {
		d.broadcastSessionEvent(protocol.MsgProviderAuthChangedEvent, protocol.ProviderAuthChangedEvent{Status: st})
		return
	}
	withCode, err := marshalSessionEvent(protocol.MsgProviderAuthChangedEvent, protocol.ProviderAuthChangedEvent{Status: st})
	if err != nil {
		return
	}
	st.Device = nil
	without, err := marshalSessionEvent(protocol.MsgProviderAuthChangedEvent, protocol.ProviderAuthChangedEvent{Status: st})
	if err != nil {
		return
	}
	outMask := outboundPermMask(protocol.MsgProviderAuthChangedEvent)
	for _, c := range d.clientsSnapshot() {
		perms := c.permissions()
		if !perms.allowsMask(outMask) {
			continue
		}
		if maySignIn(perms) {
			c.enqueue(websocket.MessageText, withCode)
		} else {
			c.enqueue(websocket.MessageText, without)
		}
	}
}

func (d *Daemon) handleProviderAuthRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	decode := func(req any) error {
		if len(sm.Data) == 0 {
			return nil
		}
		return json.Unmarshal(sm.Data, req)
	}
	switch sm.Type {
	case protocol.MsgProviderAuthListReq:
		list, err := d.providerAuth.List()
		if !maySignIn(client.permissions()) {
			for i := range list {
				list[i].Device = nil
			}
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthListResp, sm.RequestID, protocol.ProviderAuthListResponse{Providers: list}, err)
	case protocol.MsgProviderAuthStartReq:
		if d.restartHeld() {
			d.sendSessionReply(client, protocol.MsgProviderAuthStartResp, sm.RequestID, nil, errRestartHold)
			return true
		}
		var req protocol.ProviderAuthStartRequest
		err := decode(&req)
		var resp protocol.ProviderAuthStartResponse
		if err == nil {
			resp, err = d.providerAuth.Start(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthStartResp, sm.RequestID, resp, err)
		if err == nil {
			d.busyChanged()
		}
	case protocol.MsgProviderAuthCompleteReq:
		var req protocol.ProviderAuthCompleteRequest
		err := decode(&req)
		var st protocol.ProviderAuthStatus
		if err == nil {
			st, err = d.providerAuth.Complete(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthCompleteResp, sm.RequestID, protocol.ProviderAuthCompleteResponse{Status: st}, err)
		d.busyChanged()
	case protocol.MsgProviderAuthCancelReq:
		var req protocol.ProviderAuthCancelRequest
		if err := decode(&req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderAuthCancelResp, sm.RequestID, nil, err)
			return true
		}
		d.providerAuth.Cancel(req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderAuthCancelResp, sm.RequestID, rawJSONCanceledTrue, nil)
		d.busyChanged()
	case protocol.MsgProviderAuthSaveTokenReq:
		var req protocol.ProviderAuthSaveTokenRequest
		err := decode(&req)
		var st protocol.ProviderAuthStatus
		if err == nil {
			st, err = d.providerAuth.SaveToken(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthSaveTokenResp, sm.RequestID, protocol.ProviderAuthSaveTokenResponse{Status: st}, err)
	case protocol.MsgProviderAuthDisconnectReq:
		var req protocol.ProviderAuthDisconnectRequest
		err := decode(&req)
		if err == nil {
			err = d.providerAuth.Disconnect(req.Provider)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthDisconnectResp, sm.RequestID, rawJSONOKTrue, err)
		d.busyChanged()
	case protocol.MsgProviderAuthProxyReq:
		var req protocol.ProviderAuthProxyRequest
		err := decode(&req)
		var resp protocol.ProviderAuthProxyResponse
		if err == nil {
			resp, err = d.providerAuth.Proxy(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthProxyResp, sm.RequestID, resp, err)
	case protocol.MsgProviderAuthCloudflareOverviewReq:
		var req protocol.CloudflareOverviewRequest
		err := decode(&req)
		var ov protocol.CloudflareOverview
		if err == nil {
			ov, err = d.providerAuth.CloudflareOverview(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProviderAuthCloudflareOverviewResp, sm.RequestID, protocol.CloudflareOverviewResponse{Overview: ov}, err)
	default:
		return false
	}
	return true
}
