//go:build !js

package screens

import (
	"github.com/nsgo-dev/nsgo-cloudflare/console"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/providerauth"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareView covers the app while the Cloudflare page is open: the sign-in, or the console of the account signed in to. In a modal of its own Escape and back go through the console's pages before they close it, and no computer has to be connected.
func CloudflareView(cx *core.Scope, app *state.AppState) core.Node {
	c := app.Cloudflare
	return core.Show{When: c.Showing, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.Modal{
			TestID:         "cloudflare-page",
			Presentation:   core.ModalFullScreen,
			Label:          "Cloudflare",
			OnRequestClose: func(string) { c.Leave(func() {}) },
			Children: []core.Node{core.View{Style: consoleFill, StyleFunc: func() core.Style {
				// The window's own controls stand over the page's top edge.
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
	login := c.Login
	leaver := console.NewLeaver(cx)
	c.Asks(cx, leaver)
	return core.View{Style: consoleFill, Children: []core.Node{
		leaver,
		// The console has a way out of its own.
		core.Show{When: func() bool { return login.Loading.Get() || login.Session.Get() == nil }, Then: func(cx *core.Scope) core.Node { return cloudflareHeader(cx, app) }},
		core.Show{When: func() bool { return login.Notice.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			dismiss := func() { login.Notice.Set("") }
			label := func() string { return locales.ActionClose(cx) }
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Bottom: 4, Left: 16, Right: 8}, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Surface), Children: []core.Node{
				core.View{Role: core.RoleStatus, TestID: "cloudflare-notice", Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{theme.Textf(login.Notice.Get, 13, ui.Regular, ui.ColorsOf(cx).Text)}},
				core.Show{When: func() bool { return Pages.Use(cx) != nil }, Then: func(*core.Scope) core.Node {
					return Pages.Use(cx).Dismiss(label, dismiss)
				}, Else: func(*core.Scope) core.Node {
					return motion.IconButton{TestID: "cloudflare-notice-close", Icon: lucide.X, Size: 26, LabelFunc: label, OnPress: dismiss}
				}},
			}}
		}},
		core.Show{When: login.Loading.Get, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "cloudflare-loading", Style: consoleFill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{ui.Spinner{}}}
		}, Else: func(*core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				ses := login.Session.Get()
				if ses == nil {
					if app.ProviderAuth != nil && login.Config.HTTPClient == nil {
						return providerauth.ConnectView(cx, providerauth.ConnectProps{
							Provider: protocol.ProviderAuthCloudflare,
							Status:   func() protocol.ProviderAuthStatus { return app.ProviderAuth.StatusOf(protocol.ProviderAuthCloudflare) },
							Busy:     func() bool { return app.ProviderAuth.BusyProvider.Get() == protocol.ProviderAuthCloudflare },
							Pending:  func() bool { return app.ProviderAuth.PendingProvider.Get() == protocol.ProviderAuthCloudflare },
							Error:    func() string { return app.ProviderAuth.ErrorOf(protocol.ProviderAuthCloudflare) },
							Offline:  func() bool { return !app.Connected() },
							OnConnect: func(clientID string) {
								app.ProviderAuth.StartOAuth(protocol.ProviderAuthCloudflare, clientID, nil)
							},
							OnCancel: func() {
								app.ProviderAuth.CancelOAuth(protocol.ProviderAuthCloudflare)
							},
							OnSaveToken: func(token string) {
								app.ProviderAuth.SaveToken(protocol.ProviderAuthCloudflare, token, nil)
							},
							OnDisconnect: func() {
								c.SignOut()
							},
							TestID: "cloudflare-sign-in",
						})
					}
					return console.SignIn{Name: "Kaji", Config: login.Config, Done: login.SignedIn, TokenOnly: true, TestID: "cloudflare-sign-in"}
				}
				return console.View{Session: ses, Selected: c.Service, Account: c.Account, Back: c.Close, TestID: "cloudflare-console", Footer: []core.Node{
					motion.Action{TestID: "cloudflare-sign-out", Variant: ui.ButtonGhost, Icon: lucide.LogOut, TextFunc: func() string { return locales.TailnetSignOut(cx) }, OnPress: func() { leaver.Ask(c.SignOut) }},
				}}
			})
		}},
	}}
}

// cloudflareHeader is the way out while the console does not show.
func cloudflareHeader(cx *core.Scope, app *state.AppState) core.Node {
	title := func() string { return "Cloudflare" }
	return core.Show{When: func() bool { return Pages.Use(cx) != nil }, Then: func(cx *core.Scope) core.Node {
		return Pages.Use(cx).Header(cx, title, app.Cloudflare.Close, nil)
	}, Else: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(44), Padding: core.Symmetric(0, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		}, Children: []core.Node{
			motion.IconButton{TestID: "cloudflare-close", Icon: lucide.ChevronLeft, Size: 30, LabelFunc: func() string { return locales.ShellBack(cx) }, OnPress: app.Cloudflare.Close},
			core.Text{Role: core.RoleHeader, ContentFunc: title, Style: core.Style{FontSize: 14, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
		}}
	}}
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
