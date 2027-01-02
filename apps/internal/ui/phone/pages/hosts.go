package pages

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
)

// settingsHostScreen is a paired computer: how it is, its name, its address and machine, and what connects, sets up or removes it.
func settingsHostScreen(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	back := phone.Back(cx, app)
	// The page keeps what it says while it slides away after the computer is removed.
	last := state.HostEntry{ID: id}
	host := func() state.HostEntry {
		for _, h := range app.Hosts.Get() {
			if h.ID == id {
				last = h
			}
		}
		return last
	}
	title := func() string { return hostview.Name(cx, host()) }
	current := func() bool { return app.ActiveHostID.Get() == id }
	online := func() bool { return hostview.StateOf(app, host()).Online }
	connecting := func() bool { return hostview.StateOf(app, host()).Connecting }
	needsPairing := func() bool { return current() && app.ActiveHostNeedsPairing() }
	cx.Effect(func() {
		_ = app.ConnStatus.Get()
		cx.Untrack(app.Resources.RefreshHostMachines)
	})
	machine := func() string {
		switch hm, ok := app.Resources.Machines.Get()[id]; {
		case ok && hm.Status != nil:
			return usageview.MachineSummary(cx, *hm.Status)
		case ok && hm.NeedsUpdate:
			return locales.MachineNeedsUpdate(cx)
		}
		return ""
	}
	how := func() string {
		if needsPairing() && !connecting() {
			return locales.PhonePairNeeded(cx, title())
		}
		return hostview.Words(cx, app, host(), now.Get())
	}
	// Why the current computer does not answer, once it has been tried.
	why := func() string {
		if !current() || online() || connecting() {
			return ""
		}
		if needsPairing() {
			return app.ConnHelp.Get()
		}
		return cmp.Or(app.ConnHelp.Get(), locales.PhSettingsNoAnswer(cx, title()))
	}
	name := core.NewSignal(cx, core.Untracked(cx, title))
	removing := core.NewSignal(cx, false)
	return core.View{TestID: "settings-host", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, title, back, nil),
		phone.UnderBar(cx, phone.Column("settings-host-list", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 2, Bottom: 16}}, Children: []core.Node{
			settingsCard(cx,
				prefsui.SettingsLine{Icon: lucide.Monitor, Title: how, Detail: why, End: core.Show{When: connecting, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted} }}},
				core.Show{When: func() bool { return !needsPairing() && !(current() && (connecting() || online())) }, Then: func(cx *core.Scope) core.Node {
					return prefsui.SettingsLine{TestID: "settings-host-connect", Accent: true, Icon: lucide.Plug, Title: func() string {
						if current() {
							return locales.PhoneReconnect(cx)
						}
						return locales.HostConnect(cx)
					}, OnPress: func() { hostview.Connect(app, core.Untracked(cx, host)) }}
				}},
				core.Show{When: needsPairing, Then: func(cx *core.Scope) core.Node {
					return prefsui.SettingsLine{TestID: "settings-host-pair", Accent: true, Icon: lucide.QrCode, Title: func() string { return locales.PhonePairAgain(cx) }, OnPress: app.OpenAddHost}
				}},
			),
			settingsCard(cx,
				core.Show{When: func() bool { return !host().IsLocal }, Then: func(cx *core.Scope) core.Node {
					return prefsui.SettingsLine{Title: func() string { return locales.ProjectsName(cx) }, Below: []core.Node{ui.Input{TestID: "settings-host-name", Value: name.Get, OnChange: func(v string) { name.Set(v); app.RenameHost(id, v) }, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, LabelFunc: func() string { return locales.ProjectsName(cx) }, Style: core.Style{Width: core.Pct(100), MinHeight: core.Pt(phone.Target), FontSize: 16}.Merge(phone.Rounded(phone.RadiusButton))}}}
				}},
				core.Show{When: func() bool {
					// The demo runs in this app, at no address.
					return host().Transport != state.HostTransportDemo && (host().SSHTarget != "" || host().URL != "")
				}, Then: func(cx *core.Scope) core.Node {
					return prefsui.SettingsLine{Title: func() string { return locales.PhSettingsAddress(cx) }, Detail: func() string { return cmp.Or(host().SSHTarget, host().Address()) }}
				}},
				core.Show{When: func() bool { return machine() != "" }, Then: func(cx *core.Scope) core.Node {
					return prefsui.SettingsLine{Title: func() string { return locales.UsageTabResources(cx) }, Detail: func() string { return strings.TrimSpace(machine()) }}
				}},
			),
			core.Show{When: func() bool { return host().Transport == state.HostTransportSSH }, Then: func(cx *core.Scope) core.Node {
				return settingsCard(cx, prefsui.SettingsLine{TestID: "host-ssh-setup-" + id, Icon: lucide.Download, Title: func() string { return locales.HostSetupInstall(cx) }, OnPress: func() { app.OpenSSHSetup(id) }})
			}},
			core.Show{When: func() bool { return !host().IsLocal }, Then: func(cx *core.Scope) core.Node {
				return settingsCard(cx, prefsui.SettingsLine{TestID: "settings-host-remove", Icon: lucide.Trash, Danger: true, Title: func() string { return locales.PhSettingsRemove(cx) }, OnPress: func() { removing.Set(true) }})
			}},
		}})),
		phone.Sheet{TestID: "settings-host-remove-sheet", Open: removing.Get, OnClose: func() { removing.Set(false) }, Title: title, Children: []core.Node{
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
				phone.DangerAction(cx, "settings-host-remove-confirm", func() string { return locales.PhSettingsRemove(cx) }, nil, func() {
					removing.Set(false)
					back()
					app.RemoveHost(id)
				}),
				phone.Button{TestID: "settings-host-remove-cancel", Text: func() string { return locales.ActionCancel(cx) }, OnPress: func() { removing.Set(false) }},
			}},
		}},
	}}
}

// NameComputers gives a computer that was paired before its name was read this way a readable one. It kept a container's ID, which every page would show.
func NameComputers(cx *core.Scope, app *state.AppState) {
	if cx.Env().Idiom() != core.IdiomPhone {
		return
	}
	cx.Effect(func() {
		serverName := state.ServerName(app.ServerInfo.Get())
		for _, h := range app.Hosts.Get() {
			name := strings.TrimSpace(h.Name)
			if !h.IsLocal && serverName != "" && h.ID == app.ActiveHostID.Get() && (name == "" || state.IsHostAddressName(name)) {
				cx.Untrack(func() { app.RenameHost(h.ID, serverName) })
				return
			}
			if !h.IsLocal {
				readable := state.ReadableHostName(h.Name, h.URL)
				if readable != "" && !state.IsHostAddressName(readable) && readable != name {
					cx.Untrack(func() { app.RenameHost(h.ID, readable) })
					return
				}
			}
			if !h.IsLocal && state.IsHostAddressName(name) && serverName == "" {
				return
			}
		}
	})
}

// PhoneNoHost is the phone without a computer it reads from: the saved ones, and what pairs another. The camera comes first, as a code on the computer's screen is all it takes.
func PhoneNoHost(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	saved := func() bool { return len(app.Hosts.Get()) > 0 }
	paste := func() { app.AddHostOpen.Set(true) }
	// On a tablet the keys stand under what they are about in the middle, and not at the far end of the window.
	middle := func() bool { w := cx.Env().Window(); return !saved() && w.Width >= 600 && w.Height >= 600 }
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "campus-pair", Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
			core.View{Style: core.Style{MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.PhoneComputers(cx) }, Style: phone.TypeTitle, StyleFunc: theme.Colored(colors.Text)},
			}},
			core.Show{When: saved, Then: func(cx *core.Scope) core.Node {
				idx := settingsdata.NewHostListIndex(cx, app)
				return phone.Column("campus-hosts", phone.Card(cx, "", core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
					return prefsui.SettingsHostRow(cx, app, idx, "connect-"+item().ID, item, true, func() { hostview.Connect(app, item()) })
				})))
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16, Padding: core.All(32)}), StyleFunc: func() core.Style {
					if middle() {
						return core.Style{JustifyContent: core.JustifyEnd}
					}
					return core.Style{}
				}, Children: []core.Node{
					theme.Icon(lucide.MonitorSmartphone, 56, colors.Faint),
					phone.Label(func() string {
						return locales.PhSettingsWhereCode(cx, strings.Join([]string{locales.NavSettings(cx), locales.SettingsHosts(cx), locales.HostPair(cx)}, " › "))
					}, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(300)}), colors.Muted, 0),
				}}
			}},
			core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset, Bottom: 16}, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				if middle() {
					return core.Style{MaxWidth: core.Pt(360)}
				}
				return core.Style{}
			}, Children: []core.Node{
				core.Show{When: cx.Env().CanScanCode, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						phone.Button{TestID: "campus-scan-host", Kind: phone.Primary, Icon: lucide.QrCode, Text: func() string { return locales.SettingsPairingScan(cx) }, OnPress: app.OpenAddHost},
						phone.Button{TestID: "campus-add-host", Kind: phone.Plain, Text: func() string { return locales.PhonePairingLink(cx) }, OnPress: paste},
					}
				}, Else: func(cx *core.Scope) core.Node {
					return phone.Button{TestID: "campus-add-host", Kind: phone.Primary, Icon: lucide.Link, Text: func() string { return locales.PhonePairingLink(cx) }, OnPress: paste}
				}},
				core.Show{When: func() bool { return !saved() }, Then: func(cx *core.Scope) core.Node {
					return phone.Button{TestID: "campus-demo", Kind: phone.Plain, Text: func() string { return locales.PhoneDemoStart(cx) }, OnPress: app.StartDemo}
				}},
			}},
			core.Show{When: middle, Then: func(*core.Scope) core.Node { return core.View{Style: phone.Fill} }},
		}}
	})
}
