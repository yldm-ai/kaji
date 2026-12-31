package state

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OAuthCallbackLink is a kaji://oauth/callback?... deep link returned from the system browser.
type OAuthCallbackLink struct {
	Provider         string
	State            string
	Code             string
	Error            string
	ErrorDescription string
}

// ParseOAuthCallbackLink parses a kaji://oauth/callback?... or paseo://oauth/callback?... deep link.
func ParseOAuthCallbackLink(raw string) (*OAuthCallbackLink, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "kaji" && scheme != "paseo" {
		return nil, false
	}
	if !strings.EqualFold(u.Host, "oauth") || strings.TrimRight(u.Path, "/") != "/callback" {
		return nil, false
	}
	q := u.Query()
	return &OAuthCallbackLink{
		Provider:         strings.TrimSpace(strings.ToLower(q.Get("provider"))),
		State:            strings.TrimSpace(q.Get("state")),
		Code:             strings.TrimSpace(q.Get("code")),
		Error:            strings.TrimSpace(q.Get("error")),
		ErrorDescription: strings.TrimSpace(q.Get("error_description")),
	}, true
}

// ProviderAuthState manages external service OAuth connections (Cloudflare, GitHub, Google, Linear)
// backed securely by the connected Kaji daemon.
type ProviderAuthState struct {
	app *AppState

	Providers       *core.Signal[[]protocol.ProviderAuthStatus]
	Loading         *core.Signal[bool]
	BusyProvider    *core.Signal[string]
	PendingProvider *core.Signal[string]
	Errors          *core.Signal[map[string]string]

	// OpenProvider opens the provider detail sheet/page on phone or desktop when non-empty.
	OpenProvider *core.Signal[string]

	// pendingCallback waits for a connection. callbackSent says that it went out over one that was lost, so the daemon may have it.
	pendingCallback *OAuthCallbackLink
	callbackSent    bool
	// changes counts what changed about each provider, so that a list asked for before does not bring back its old status. starts counts the sign-ins started and cancelled, so that the answer to a cancelled one is not shown. Both belong to the UI goroutine.
	changes, starts map[string]int
	onCloudflare    func(protocol.ProviderAuthStatus)
}

func defaultProviderAuthStatuses() []protocol.ProviderAuthStatus {
	return []protocol.ProviderAuthStatus{
		{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", TokenHelpURL: "https://dash.cloudflare.com/profile/api-tokens"},
		{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", TokenHelpURL: "https://github.com/settings/tokens"},
		{Provider: protocol.ProviderAuthGoogle, Name: "Google", TokenHelpURL: "https://developers.google.com/oauthplayground/"},
		{Provider: protocol.ProviderAuthLinear, Name: "Linear", TokenHelpURL: "https://linear.app/settings/api"},
	}
}

func newProviderAuthState(cx *core.Scope, app *AppState) *ProviderAuthState {
	return &ProviderAuthState{
		app:             app,
		Providers:       core.NewSignalFunc(cx, defaultProviderAuthStatuses(), nil),
		Loading:         core.NewSignal(cx, false),
		BusyProvider:    core.NewSignal(cx, ""),
		PendingProvider: core.NewSignal(cx, ""),
		Errors:          core.NewSignalFunc(cx, map[string]string{}, nil),
		OpenProvider:    core.NewSignal(cx, ""),
		changes:         map[string]int{},
		starts:          map[string]int{},
	}
}

// Supported reports whether the connected daemon advertises provider_auth.* RPCs.
func (p *ProviderAuthState) Supported() bool {
	return p != nil && p.app.Connected() && p.app.ServerInfo.GetUntracked().Features.ProviderOAuth
}

// StatusOf returns the current reactive status of provider (tracked).
func (p *ProviderAuthState) StatusOf(provider string) protocol.ProviderAuthStatus {
	id := strings.TrimSpace(strings.ToLower(provider))
	for _, st := range p.Providers.Get() {
		if st.Provider == id {
			return st
		}
	}
	for _, st := range defaultProviderAuthStatuses() {
		if st.Provider == id {
			return st
		}
	}
	return protocol.ProviderAuthStatus{Provider: id}
}

// ErrorOf returns the latest plain-language error message for provider (tracked).
func (p *ProviderAuthState) ErrorOf(provider string) string {
	return p.Errors.Get()[strings.TrimSpace(strings.ToLower(provider))]
}

func (p *ProviderAuthState) setError(provider, msg string) {
	id := strings.TrimSpace(strings.ToLower(provider))
	next := maps.Clone(p.Errors.GetUntracked())
	if next == nil {
		next = make(map[string]string)
	}
	if msg == "" {
		delete(next, id)
	} else {
		next[id] = p.app.friendlyErrorText(msg)
	}
	p.Errors.Set(next)
}

func (p *ProviderAuthState) upsertStatus(st protocol.ProviderAuthStatus) {
	p.changes[st.Provider]++
	cur := append([]protocol.ProviderAuthStatus(nil), p.Providers.GetUntracked()...)
	replaced := false
	for i := range cur {
		if cur[i].Provider == st.Provider {
			cur[i] = st
			replaced = true
			break
		}
	}
	if !replaced {
		cur = append(cur, st)
	}
	p.Providers.Set(cur)
	if st.Device != nil {
		p.setError(st.Provider, "")
	}
	if !st.Pending && p.PendingProvider.GetUntracked() == st.Provider {
		p.PendingProvider.Set("")
	}
	if st.Connected {
		p.setError(st.Provider, "")
	}
	if st.Provider == protocol.ProviderAuthCloudflare && p.onCloudflare != nil {
		p.onCloudflare(st)
	}
}

// ApplyChanged handles a daemon provider_auth.changed push event on the UI goroutine.
func (p *ProviderAuthState) ApplyChanged(ev protocol.ProviderAuthChangedEvent) {
	if p == nil || ev.Status.Provider == "" {
		return
	}
	p.upsertStatus(ev.Status)
}

func (p *ProviderAuthState) changesNow() map[string]int { return maps.Clone(p.changes) }

// adopt takes over list, which the daemon was asked for when the changes stood at before. A provider that changed since keeps its status.
func (p *ProviderAuthState) adopt(list []protocol.ProviderAuthStatus, before map[string]int) {
	for i := range list {
		if id := list[i].Provider; p.changes[id] != before[id] {
			list[i] = p.StatusOf(id)
		}
	}
	p.Providers.Set(list)
}

// Refresh loads all provider statuses from the active daemon.
func (p *ProviderAuthState) Refresh() {
	if p == nil {
		return
	}
	cl := p.app.Client()
	if cl == nil || !p.app.ServerInfo.GetUntracked().Features.ProviderOAuth {
		return
	}
	p.Loading.Set(true)
	before := p.changesNow()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := cl.ProviderAuthList(ctx)
		p.app.Scope.Post(func() {
			if p.app.Client() != cl {
				return
			}
			p.Loading.Set(false)
			if err != nil {
				return
			}
			if len(list) > 0 {
				p.adopt(list, before)
				list = p.Providers.GetUntracked()
				for _, st := range list {
					if st.Provider == protocol.ProviderAuthCloudflare && p.onCloudflare != nil {
						p.onCloudflare(st)
					}
				}
			}
			if cb := p.pendingCallback; cb != nil {
				sent := p.callbackSent
				p.pendingCallback, p.callbackSent = nil, false
				// The daemon forgets a sign-in as soon as its answer arrives, and a code works once.
				if !sent || slices.ContainsFunc(list, func(st protocol.ProviderAuthStatus) bool {
					return st.Pending && (cb.Provider == "" || cb.Provider == st.Provider)
				}) {
					p.CompleteOAuthCallback(*cb)
				}
			}
		})
	}()
}

// leaveHost drops what the page shows of the computer the app leaves. An answer from the browser waits on when there was none yet.
func (p *ProviderAuthState) leaveHost() {
	p.Providers.Set(defaultProviderAuthStatuses())
	p.Loading.Set(false)
	p.BusyProvider.Set("")
	p.PendingProvider.Set("")
	p.Errors.Set(map[string]string{})
	if p.app.ActiveHostID.GetUntracked() != "" {
		p.pendingCallback, p.callbackSent = nil, false
	}
}

// left reports whether the app shows another computer than host by now, whose page is not the one to change. What went wrong on host is told, and done runs.
func (p *ProviderAuthState) left(host string, err error, done func(error)) bool {
	if p.app.ActiveHostID.GetUntracked() == host {
		return false
	}
	if err != nil {
		p.app.NotifyError(err.Error())
	}
	if done != nil {
		done(err)
	}
	return true
}

// StartOAuth starts a sign-in on the daemon. It opens the system browser, except for GitHub, where the page first shows the code to enter there.
func (p *ProviderAuthState) StartOAuth(provider, clientID string, done func(error)) {
	id := strings.TrimSpace(strings.ToLower(provider))
	cl := p.app.Client()
	if cl == nil {
		err := errors.New(locales.ProviderAuthOfflineHint(p.app.Scope))
		p.setError(id, err.Error())
		if done != nil {
			done(err)
		}
		return
	}
	p.BusyProvider.Set(id)
	p.setError(id, "")
	p.starts[id]++
	start, host := p.starts[id], p.app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		tooOld := false
		resp, err := cl.ProviderAuthStart(ctx, protocol.ProviderAuthStartRequest{
			Provider:        id,
			RedirectURI:     protocol.ProviderAuthCallbackURI,
			ClientID:        strings.TrimSpace(clientID),
			ShowsDeviceCode: true,
		})
		if err == nil && id == protocol.ProviderAuthGitHub && resp.Device == nil {
			// A daemon from before the device code offers the web flow, which GitHub refuses at its end.
			_ = cl.ProviderAuthCancel(ctx, id)
			tooOld = true
		}
		p.app.Scope.Post(func() {
			if p.left(host, err, done) {
				return
			}
			if p.BusyProvider.GetUntracked() == id {
				p.BusyProvider.Set("")
			}
			if tooOld {
				err = errors.New(locales.ProviderAuthGitHubNeedsUpdate(p.app.Scope))
			}
			if err != nil {
				p.setError(id, err.Error())
				if done != nil {
					done(err)
				}
				return
			}
			if resp.Device != nil && p.starts[id] != start {
				// Cancelled or started again since: the daemon said so already, and this code is no longer the one to enter.
				if done != nil {
					done(nil)
				}
				return
			}
			if resp.Device != nil {
				st := p.StatusOf(id)
				st.Pending, st.Device, st.Error = true, resp.Device, ""
				p.upsertStatus(st)
				if done != nil {
					done(nil)
				}
				return
			}
			p.PendingProvider.Set(id)
			p.app.Scope.OpenURL(resp.AuthorizeURL, nil)
			if done != nil {
				done(nil)
			}
		})
	}()
}

// CancelOAuth cancels an in-flight OAuth browser flow.
func (p *ProviderAuthState) CancelOAuth(provider string) {
	id := strings.TrimSpace(strings.ToLower(provider))
	p.starts[id]++
	if p.PendingProvider.GetUntracked() == id {
		p.PendingProvider.Set("")
	}
	p.setError(id, "")
	if st := p.StatusOf(id); st.Device != nil {
		st.Pending, st.Device = false, nil
		p.upsertStatus(st)
	}
	cl := p.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cl.ProviderAuthCancel(ctx, id)
	}()
}

// CompleteOAuthCallback sends a kaji://oauth/callback deep link to the daemon to finish token exchange.
func (p *ProviderAuthState) CompleteOAuthCallback(link OAuthCallbackLink) {
	if p == nil {
		return
	}
	cl := p.app.Client()
	if cl == nil {
		cp := link
		p.pendingCallback = &cp
		return
	}
	target := link.Provider
	if target == "" {
		target = p.PendingProvider.GetUntracked()
	}
	if target != "" {
		p.BusyProvider.Set(target)
		p.setError(target, "")
	}
	host := p.app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		st, err := cl.ProviderAuthComplete(ctx, protocol.ProviderAuthCompleteRequest{
			Provider:         link.Provider,
			State:            link.State,
			Code:             link.Code,
			Error:            link.Error,
			ErrorDescription: link.ErrorDescription,
		})
		p.app.Scope.Post(func() {
			if p.left(host, err, nil) {
				return
			}
			p.BusyProvider.Set("")
			if errors.Is(err, client.ErrConnectionLost) {
				// A phone that comes back from the browser finds its connection dead. Refresh, which every new connection runs, sends the answer again.
				p.pendingCallback, p.callbackSent = &link, true
				if now := p.app.Client(); now != nil && now != cl {
					p.Refresh()
				}
				return
			}
			if err != nil {
				if target != "" {
					p.setError(target, err.Error())
					if p.PendingProvider.GetUntracked() == target {
						p.PendingProvider.Set("")
					}
				}
				p.app.NotifyError(err.Error())
				return
			}
			p.upsertStatus(st)
			p.sayConnected(st)
		})
	}()
}

// sayConnected tells the user that an account is connected, and which one where the service says so.
func (p *ProviderAuthState) sayConnected(st protocol.ProviderAuthStatus) {
	if st.Account != "" {
		p.app.NotifyInfo(locales.ProviderAuthNowConnectedAs(p.app.Scope, st.Name, st.Account))
		return
	}
	p.app.NotifyInfo(locales.ProviderAuthNowConnected(p.app.Scope, st.Name))
}

// SaveToken validates and stores a manually pasted API token securely on the daemon (advanced fallback).
func (p *ProviderAuthState) SaveToken(provider, token string, done func(error)) {
	id := strings.TrimSpace(strings.ToLower(provider))
	cl := p.app.Client()
	if cl == nil {
		err := errors.New(locales.ProviderAuthOfflineHint(p.app.Scope))
		p.setError(id, err.Error())
		if done != nil {
			done(err)
		}
		return
	}
	p.BusyProvider.Set(id)
	p.setError(id, "")
	host := p.app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		st, err := cl.ProviderAuthSaveToken(ctx, id, token)
		p.app.Scope.Post(func() {
			if p.left(host, err, done) {
				return
			}
			if p.BusyProvider.GetUntracked() == id {
				p.BusyProvider.Set("")
			}
			if err != nil {
				p.setError(id, err.Error())
				if done != nil {
					done(err)
				}
				return
			}
			p.upsertStatus(st)
			p.sayConnected(st)
			if done != nil {
				done(nil)
			}
		})
	}()
}

// Disconnect deletes the daemon's stored credential for provider.
func (p *ProviderAuthState) Disconnect(provider string, done func(error)) {
	id := strings.TrimSpace(strings.ToLower(provider))
	cl := p.app.Client()
	if cl == nil {
		if done != nil {
			done(nil)
		}
		return
	}
	p.BusyProvider.Set(id)
	p.setError(id, "")
	host := p.app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := cl.ProviderAuthDisconnect(ctx, id)
		p.app.Scope.Post(func() {
			if p.left(host, err, done) {
				return
			}
			if p.BusyProvider.GetUntracked() == id {
				p.BusyProvider.Set("")
			}
			if err != nil {
				p.setError(id, err.Error())
				if done != nil {
					done(err)
				}
				return
			}
			st := p.StatusOf(id)
			st.Connected = false
			st.Method = ""
			st.Account = ""
			st.Pending = false
			st.Device = nil
			st.HasRefresh = false
			st.ExpiresAt = time.Time{}
			st.ConnectedAt = time.Time{}
			p.upsertStatus(st)
			if done != nil {
				done(nil)
			}
		})
	}()
}

// CloudflareProxyClient returns an HTTP client that routes Cloudflare API requests
// through the connected daemon so Cloudflare credentials stay sealed on the daemon.
func (p *ProviderAuthState) CloudflareProxyClient() *http.Client {
	return &http.Client{
		Transport: &daemonCloudflareTransport{app: p.app},
		Timeout:   45 * time.Second,
	}
}

type daemonCloudflareTransport struct {
	app *AppState
}

func (t *daemonCloudflareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cl := t.app.Client()
	if cl == nil {
		return nil, errors.New("not connected to daemon")
	}
	relPath := strings.TrimPrefix(req.URL.EscapedPath(), "/client/v4/")
	relPath = strings.TrimPrefix(relPath, "/")
	if req.URL.RawQuery != "" {
		relPath += "?" + req.URL.RawQuery
	}
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	headers := make(map[string]string)
	for _, k := range []string{"Content-Type", "Accept", "If-Match", "If-None-Match", "X-Cloudflare-Account-Id"} {
		if v := req.Header.Get(k); v != "" {
			headers[k] = v
		}
	}
	resp, err := cl.ProviderAuthProxy(req.Context(), protocol.ProviderAuthProxyRequest{
		Provider: protocol.ProviderAuthCloudflare,
		Method:   req.Method,
		Path:     relPath,
		Headers:  headers,
		Body:     body,
	})
	if err != nil {
		return nil, err
	}
	h := make(http.Header, len(resp.Headers))
	for k, v := range resp.Headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode:    resp.Status,
		Status:        http.StatusText(resp.Status),
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(resp.Body)),
		ContentLength: int64(len(resp.Body)),
		Request:       req,
	}, nil
}
