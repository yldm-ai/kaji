package screens

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/providerauth"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func settingsIntegrations(cx *core.Scope, app *state.AppState) core.Node {
	accounts := settingsConnectedAccounts(cx, app)
	tasks := motion.FormSection{
		TitleFunc: func() string { return locales.IntegrationsTaskTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "integrations.github-issues", settingsGitHubAccounts(cx, app)),
			settingItem(cx, app, "integrations.linear", motion.FormRow{
				Title: "Linear",
				DetailFunc: func() string {
					return cmp.Or(app.IssueRead(state.TaskSourceLinear).Err, locales.IntegrationsLinearDetail(cx))
				},
				Control: motion.Action{TestID: "settings-linear-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, LabelFunc: func() string { return locales.IntegrationsLinearRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, Busy: func() bool { return app.IssueRead(state.TaskSourceLinear).Reading }, OnPress: app.RefreshLinearIssues},
			}),
			settingItem(cx, app, "integrations.jira", motion.FormRow{
				Title: "Jira",
				DetailFunc: func() string {
					return cmp.Or(app.IssueRead(state.TaskSourceJira).Err, locales.IntegrationsJiraDetail(cx))
				},
				Control: motion.Action{TestID: "settings-jira-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, LabelFunc: func() string { return locales.IntegrationsJiraRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, Busy: func() bool { return app.IssueRead(state.TaskSourceJira).Reading }, OnPress: app.RefreshJiraIssues},
			}),
		},
	}
	return core.Group{accounts, tasks}
}

func settingsConnectedAccounts(cx *core.Scope, app *state.AppState) core.Node {
	if app.ProviderAuth == nil {
		return nil
	}
	cx.Effect(func() {
		if app.Connected() {
			app.ActiveHostID.Get()
			cx.Untrack(app.ProviderAuth.Refresh)
		}
	})
	openProvider := app.ProviderAuth.OpenProvider
	selectProvider := func(id string) {
		if id == protocol.ProviderAuthCloudflare && app.Cloudflare != nil {
			app.Cloudflare.Show()
			return
		}
		openProvider.Set(id)
	}
	return core.Group{
		settingItem(cx, app, "integrations.connected-accounts", providerauth.AccountsListView(cx, providerauth.AccountsListProps{
			Providers: app.ProviderAuth.Providers.Get,
			OnSelect:  selectProvider,
			Row: func(cx *core.Scope, provider string, row core.Node) core.Node {
				if provider != protocol.ProviderAuthCloudflare {
					return row
				}
				// The search of the settings leads to Cloudflare by itself.
				return settingItem(cx, app, "integrations.cloudflare", row)
			},
			TestID: "settings-connected-accounts",
		})),
		core.Show{
			When: func() bool { return openProvider.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				id := core.Untracked(cx, openProvider.Get)
				closeModal := func() { openProvider.Set("") }
				var openConsole func()
				if id == protocol.ProviderAuthCloudflare && app.Cloudflare != nil {
					openConsole = func() {
						closeModal()
						app.Cloudflare.Show()
					}
				}
				return core.Modal{
					TestID:         "provider-auth-modal-" + id,
					Presentation:   core.ModalFullScreen,
					Label:          providerauth.ProviderDisplayName(id),
					OnRequestClose: func(string) { closeModal() },
					Children: []core.Node{
						providerauth.ConnectView(cx, providerauth.ConnectProps{
							Provider:      id,
							Status:        func() protocol.ProviderAuthStatus { return app.ProviderAuth.StatusOf(id) },
							Busy:          func() bool { return app.ProviderAuth.BusyProvider.Get() == id },
							Pending:       func() bool { return app.ProviderAuth.PendingProvider.Get() == id },
							Error:         func() string { return app.ProviderAuth.ErrorOf(id) },
							Offline:       func() bool { return !app.Connected() },
							ShowHeader:    true,
							OnBack:        closeModal,
							OnConnect:     func(clientID string) { app.ProviderAuth.StartOAuth(id, clientID, nil) },
							OnCancel:      func() { app.ProviderAuth.CancelOAuth(id) },
							OnSaveToken:   func(token string) { app.ProviderAuth.SaveToken(id, token, nil) },
							OnDisconnect:  func() { app.ProviderAuth.Disconnect(id, nil) },
							OnOpenConsole: openConsole,
							TestID:        "provider-auth-" + id,
						}),
					},
				}
			},
		},
	}
}

// settingsGitHubAccounts is the row of GitHub Issues with the GitHub hosts the active host's gh is signed in to, and the command that signs in to the others.
func settingsGitHubAccounts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	accounts := core.NewSignal[*protocol.ForgeAccounts](cx, nil)
	failure := core.NewSignal(cx, "")
	load := func() {
		app.LoadGitHubAccounts(func(a protocol.ForgeAccounts, err error) {
			failure.Set("")
			if err != nil {
				failure.Set(app.UserError(err))
				return
			}
			accounts.Set(&a)
		})
	}
	cx.Effect(func() {
		if app.Connected() {
			app.ActiveHostID.Get()
			cx.Untrack(load)
		}
	})
	onHostChange(cx, app, func() {
		accounts.Set(nil)
		failure.Set("")
	})
	def := protocol.LookupForgeDefinition("github")
	line := func(text func() string, color func() core.Color) core.Node {
		return theme.Textf(text, 12.5, ui.Regular, color)
	}
	below := core.View{Style: core.Style{Gap: 4, Margin: core.Edges{Top: 4}}, Children: []core.Node{
		core.Show{When: func() bool { return failure.Get() != "" }, Then: func(cx *core.Scope) core.Node { return line(failure.Get, colors.Danger) }},
		core.Show{When: func() bool { a := accounts.Get(); return a != nil && !a.CLIInstalled }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "settings-github-missing", Children: []core.Node{line(func() string { return locales.ForgeCliNotInstalled(cx, def.CLI) }, colors.Text)}}
		}},
		core.Each(func() []protocol.ForgeAccount {
			if a := accounts.Get(); a != nil {
				return a.Accounts
			}
			return nil
		}, func(a protocol.ForgeAccount) string { return a.Host }, func(cx *core.Scope, item func() protocol.ForgeAccount, _ func() int) core.Node {
			signedOut := func() bool { in := item().SignedIn; return in != nil && !*in }
			command := func() string { return def.SignInCommandFor(item().Host) }
			return core.View{TestID: "settings-github-" + item().Host, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				line(func() string { return item().Host }, colors.Text),
				line(func() string {
					switch in := item().SignedIn; {
					case in == nil:
						return locales.ForgeAccountUnknown(cx)
					case *in:
						return locales.ForgeAccountSignedIn(cx)
					}
					return locales.ForgeAccountSignedOut(cx)
				}, colors.Muted),
				core.Show{When: signedOut, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
						core.Text{ContentFunc: command, Style: core.Style{FontFamily: ui.Mono, FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
						motion.IconButton{TestID: "settings-github-copy-" + item().Host, Icon: lucide.Copy, Size: 24, LabelFunc: func() string { return locales.ActionCopy(cx) }, OnPress: func() { cx.SetClipboard(core.Untracked(cx, command)) }},
					}}
				}},
			}}
		}),
	}}
	return motion.FormRow{
		Title:      "GitHub Issues",
		DetailFunc: func() string { return locales.IntegrationsGithubDetail(cx) },
		Below:      below,
		Control:    motion.Action{TestID: "settings-github-refresh", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: load},
	}
}
