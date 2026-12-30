package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/providerauth"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareView covers the app while Kaji's native Cloudflare page is open:
// browser OAuth sign-in when disconnected, or Kaji's native Cloudflare Connected Service page when connected.
func CloudflareView(cx *core.Scope, app *state.AppState) core.Node {
	c := app.Cloudflare
	if c == nil {
		return core.Group{}
	}
	return core.Show{When: c.Showing, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.Modal{
			TestID:         "cloudflare-page",
			Presentation:   core.ModalFullScreen,
			Label:          "Cloudflare",
			OnRequestClose: func(string) { c.Leave(func() {}) },
			Children: []core.Node{core.View{Style: consoleFill, StyleFunc: func() core.Style {
				// Keep clear of desktop window traffic-light controls at the top edge.
				return core.Style{Background: colors.Background(), Padding: core.Edges{Top: desktop.TitleBar(cx).Top}}
			}, Children: []core.Node{
				consoleContent(cx, app),
				core.View{Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, StyleFunc: func() core.Style {
					return core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Height: core.Pt(desktop.TitleBar(cx).Top)}
				}},
			}}},
		}
	}}
}

func cloudflarePage(cx *core.Scope, app *state.AppState) core.Node {
	c := app.Cloudflare
	cfStatus := func() protocol.ProviderAuthStatus {
		if app.ProviderAuth == nil {
			return protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare"}
		}
		return app.ProviderAuth.StatusOf(protocol.ProviderAuthCloudflare)
	}
	cfBusy := func() bool {
		return app.ProviderAuth != nil && app.ProviderAuth.BusyProvider.Get() == protocol.ProviderAuthCloudflare
	}
	cfPending := func() bool {
		return app.ProviderAuth != nil && app.ProviderAuth.PendingProvider.Get() == protocol.ProviderAuthCloudflare
	}
	cfError := func() string {
		if c.Error.Get() != "" {
			return c.Error.Get()
		}
		if app.ProviderAuth != nil {
			return app.ProviderAuth.ErrorOf(protocol.ProviderAuthCloudflare)
		}
		return ""
	}
	return core.Show{
		When: func() bool { return cfStatus().Connected },
		Then: func(cx *core.Scope) core.Node {
			return providerauth.CloudflareServiceView(cx, providerauth.CloudflareServiceProps{
				Status:          cfStatus,
				Overview:        c.Overview.Get,
				Loading:         c.Loading.Get,
				Busy:            cfBusy,
				Error:           cfError,
				Offline:         func() bool { return !app.Connected() },
				ShowHeader:      true,
				OnBack:          c.Close,
				OnRefresh:       c.Refresh,
				OnSelectAccount: c.SelectAccount,
				OnAskAgent:      c.AskAgent,
				OnReconnect: func() {
					if app.ProviderAuth != nil {
						app.ProviderAuth.StartOAuth(protocol.ProviderAuthCloudflare, "", nil)
					}
				},
				OnDisconnect: c.SignOut,
				TestID:       "cloudflare-service",
			})
		},
		Else: func(cx *core.Scope) core.Node {
			return providerauth.ConnectView(cx, providerauth.ConnectProps{
				Provider:   protocol.ProviderAuthCloudflare,
				Status:     cfStatus,
				Busy:       cfBusy,
				Pending:    cfPending,
				Error:      cfError,
				Offline:    func() bool { return !app.Connected() },
				ShowHeader: true,
				OnBack:     c.Close,
				OnConnect: func(clientID string) {
					if app.ProviderAuth != nil {
						app.ProviderAuth.StartOAuth(protocol.ProviderAuthCloudflare, clientID, nil)
					}
				},
				OnCancel: func() {
					if app.ProviderAuth != nil {
						app.ProviderAuth.CancelOAuth(protocol.ProviderAuthCloudflare)
					}
				},
				OnSaveToken: func(token string) {
					if app.ProviderAuth != nil {
						app.ProviderAuth.SaveToken(protocol.ProviderAuthCloudflare, token, nil)
					}
				},
				OnDisconnect: c.SignOut,
				TestID:       "cloudflare-sign-in",
			})
		},
	}
}

// settingsCloudflare is the page's row in Settings > Integrations.
func settingsCloudflare(cx *core.Scope, app *state.AppState) core.Node {
	val := func() string {
		if app.ProviderAuth != nil {
			return providerauth.ProviderStatusSummary(cx, app.ProviderAuth.StatusOf(protocol.ProviderAuthCloudflare))
		}
		return ""
	}
	return motion.FormSection{Children: []core.Node{
		settingItem(cx, app, "integrations.cloudflare", motion.FormRow{TestID: "settings-cloudflare", Icon: lucide.Cloud, Title: "Cloudflare", Value: val, OnPress: app.Cloudflare.Show}),
	}}
}

var consoleFill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}

func consoleContent(cx *core.Scope, app *state.AppState) core.Node {
	draw := func(cx *core.Scope) core.Node { return cloudflarePage(cx, app) }
	if look := Pages.Use(cx); look != nil {
		return look.Push(cx, draw)
	}
	return core.Func(draw)
}
