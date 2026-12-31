package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareState manages Kaji's native Cloudflare connected-service page.
// All Cloudflare API calls run on the connected daemon using its sealed OAuth or API token credential.
type CloudflareState struct {
	// Open shows the native Cloudflare page over the window.
	Open *core.Signal[bool]
	// Account is the selected Cloudflare account ID when the signed-in user has multiple accounts.
	Account *core.Signal[string]
	// Overview holds the latest live summary of the connected Cloudflare account, domains, Workers, R2 buckets, D1 databases, and agent actions.
	Overview *core.Signal[*protocol.CloudflareOverview]
	// Loading reports whether an overview fetch is currently in flight.
	Loading *core.Signal[bool]
	// Error reports a plain-language failure from loading the Cloudflare overview.
	Error *core.Signal[string]

	app *AppState
	// asked numbers the reads, so a late answer to an older one is dropped. UI thread only.
	asked int
}

func (s *AppState) initCloudflare(cx *core.Scope) {
	account := core.NewPersisted(cx, "kaji.cloudflare.account", "", core.PersistOptions{})
	c := &CloudflareState{
		Open:     core.NewSignal(cx, false),
		Account:  core.NewSignal(cx, account.GetUntracked()),
		Overview: core.NewSignalFunc[*protocol.CloudflareOverview](cx, nil, nil),
		Loading:  core.NewSignal(cx, false),
		Error:    core.NewSignal(cx, ""),
		app:      s,
	}
	cx.Effect(func() { _ = account.Set(c.Account.Get()) })
	if s.ProviderAuth != nil {
		s.ProviderAuth.onCloudflare = c.syncDaemonStatus
	}
	s.Cloudflare = c
}

// syncDaemonStatus refreshes or clears Kaji's native Cloudflare overview whenever the daemon's
// Cloudflare sign-in status changes.
func (c *CloudflareState) syncDaemonStatus(st protocol.ProviderAuthStatus) {
	if c == nil {
		return
	}
	if !st.Connected {
		c.leaveHost()
		return
	}
	if c.Open.GetUntracked() {
		c.Refresh()
	}
}

// leaveHost forgets what the daemon said of its Cloudflare account.
func (c *CloudflareState) leaveHost() {
	c.asked++
	c.Overview.Set(nil)
	c.Loading.Set(false)
	c.Error.Set("")
}

// Show opens Kaji's native Cloudflare page and refreshes status and live resources from the daemon.
func (c *CloudflareState) Show() {
	if c == nil {
		return
	}
	c.Open.Set(true)
	if c.app == nil || c.app.ProviderAuth == nil {
		return
	}
	if c.app.ProviderAuth.Supported() {
		c.app.ProviderAuth.Refresh()
		if st := c.app.ProviderAuth.StatusOf(protocol.ProviderAuthCloudflare); st.Connected {
			c.Refresh()
		}
	}
}

// Refresh fetches the live Cloudflare account, domains, Workers, R2 buckets, D1 databases, and agent actions from the daemon.
func (c *CloudflareState) Refresh() {
	if c == nil || c.app == nil {
		return
	}
	cl := c.app.Client()
	if cl == nil || !c.app.ServerInfo.GetUntracked().Features.ProviderOAuth {
		return
	}
	accountID := strings.TrimSpace(c.Account.GetUntracked())
	c.asked++
	asked := c.asked
	c.Loading.Set(true)
	c.Error.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ov, err := cl.CloudflareOverview(ctx, protocol.CloudflareOverviewRequest{
			AccountID: accountID,
			Refresh:   true,
		})
		c.app.Scope.Post(func() {
			if asked != c.asked {
				return
			}
			c.Loading.Set(false)
			if c.app.Client() != cl {
				return
			}
			if err != nil {
				c.Error.Set(c.app.UserError(err))
				return
			}
			cp := ov
			c.Overview.Set(&cp)
			if cp.SelectedAccountID != "" && cp.SelectedAccountID != c.Account.GetUntracked() {
				c.Account.Set(cp.SelectedAccountID)
			}
		})
	}()
}

// SelectAccount switches the active Cloudflare account and reloads its resources.
func (c *CloudflareState) SelectAccount(accountID string) {
	if c == nil {
		return
	}
	id := strings.TrimSpace(accountID)
	if id == "" || id == c.Account.GetUntracked() {
		return
	}
	c.Account.Set(id)
	c.Refresh()
}

// AskAgent closes the Cloudflare page and opens a prefilled prompt draft so the user can review and send it to an agent.
func (c *CloudflareState) AskAgent(prompt string) {
	if c == nil || c.app == nil {
		return
	}
	p := strings.TrimSpace(prompt)
	c.Close()
	if p == "" {
		c.app.OpenComposeLink(false)
		return
	}
	c.app.OpenPromptLink(PromptLink{Prompt: p})
}

// Unsaved reports whether closing the page would lose unsaved edits.
func (c *CloudflareState) Unsaved() bool { return false }

// Leave closes the Cloudflare page and runs then.
func (c *CloudflareState) Leave(then func()) {
	c.Close()
	if then != nil {
		then()
	}
}

// Close closes the Cloudflare page.
func (c *CloudflareState) Close() {
	if c != nil && c.Open != nil {
		c.Open.Set(false)
	}
}

// Showing reports whether the Cloudflare page is open (tracked).
func (c *CloudflareState) Showing() bool { return c != nil && c.Open != nil && c.Open.Get() }

// SignOut disconnects Cloudflare on the daemon and clears cached account and resource state.
func (c *CloudflareState) SignOut() {
	if c == nil {
		return
	}
	c.asked++
	c.Account.Set("")
	c.Overview.Set(nil)
	c.Loading.Set(false)
	c.Error.Set("")
	if c.app != nil && c.app.ProviderAuth != nil && c.app.ProviderAuth.Supported() {
		c.app.ProviderAuth.Disconnect(protocol.ProviderAuthCloudflare, nil)
	}
}
