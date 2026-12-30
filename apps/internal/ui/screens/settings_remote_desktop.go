package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteDesktopSettings is the host's switch for remote control and, while it is on, the OS grants it needs with a way to ask for them.
func remoteDesktopSettings(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	colors := ui.ColorsOf(cx)
	cx.Untrack(rd.RefreshStatus)
	cx.Effect(func() {
		if app.DaemonConfig.Get().RemoteDesktop && rd.Supported() {
			cx.Untrack(rd.Simulators.Load)
		}
	})
	cx.Cleanup(rd.StopWatchingGrants)
	grantRow := func(grant string, title func() string, perm func(*protocol.RemoteDesktopStatus) string) core.Node {
		colors := ui.ColorsOf(cx)
		value := func() string {
			s := rd.Status.Get()
			if s == nil {
				return ""
			}
			return perm(s)
		}
		return motion.FormRow{
			TitleFunc: title,
			// The request shows on the host, out of sight of someone who set out from another device.
			DetailFunc: func() string {
				if _, _, remote := app.ActiveHostLocation(); remote && value() == protocol.RemoteDesktopPermDenied {
					return locales.SettingsRemoteDesktopAsksOnHost(cx, app.ActiveHostName())
				}
				return ""
			},
			Control: core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Textf(func() string {
						switch value() {
						case protocol.RemoteDesktopPermGranted:
							return locales.SettingsRemoteDesktopGranted(cx)
						case protocol.RemoteDesktopPermNotNeeded:
							return locales.SettingsRemoteDesktopNotNeeded(cx)
						}
						return locales.SettingsRemoteDesktopDenied(cx)
					}, 12.5, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { return value() == protocol.RemoteDesktopPermDenied && rd.CanManage() },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{TestID: "settings-remote-desktop-request-" + grant, TextFunc: func() string { return locales.SettingsRemoteDesktopRequest(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonSecondary, OnPress: func() { rd.RequestGrant(grant) }}
						},
					},
				},
			},
		}
	}
	return core.View{
		Children: []core.Node{
			settingItem(cx, app, "general.remote-desktop", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsRemoteDesktop(cx) },
				DetailFunc: func() string { return locales.SettingsRemoteDesktopDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-remote-desktop-switch",
					Checked:  func() bool { return app.DaemonConfig.Get().RemoteDesktop },
					Disabled: func() bool { return !rd.Supported() || !rd.CanManage() },
					OnChange: rd.SetEnabled,
				},
			}),
			core.Show{When: rd.LocksAgainShown, Then: func(cx *core.Scope) core.Node {
				return settingItem(cx, app, "general.remote-desktop-locks-again", motion.FormRow{
					TitleFunc:  func() string { return locales.SettingsRemoteDesktopLocksAgain(cx) },
					DetailFunc: func() string { return locales.SettingsRemoteDesktopLocksAgainDetail(cx) },
					Control: motion.Switch{
						TestID:   "settings-remote-desktop-locks-again-switch",
						Checked:  func() bool { return !app.DaemonConfig.Get().RemoteDesktopStaysUnlocked },
						Disabled: func() bool { return !rd.CanManage() },
						OnChange: rd.SetLocksAgain,
					},
				})
			}},
			settingItem(cx, app, "general.session-computer-use", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsSessionComputerUse(cx) },
				DetailFunc: func() string { return locales.SettingsSessionComputerUseDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-session-computer-use-switch",
					Checked:  func() bool { return app.DaemonConfig.Get().SessionComputerUse },
					Disabled: func() bool { return !rd.Supported() || !rd.CanManage() },
					OnChange: rd.SetSessionsEnabled,
				},
			}),
			core.Show{When: rd.AsksForAppsShown, Then: func(cx *core.Scope) core.Node {
				return core.View{Children: []core.Node{
					settingItem(cx, app, "general.computer-use-asks", motion.FormRow{
						TitleFunc: func() string { return locales.SettingsComputerUseAsks(cx) },
						Control: motion.Switch{
							TestID:   "settings-computer-use-asks-switch",
							Checked:  func() bool { return app.DaemonConfig.Get().ComputerUseAsks },
							Disabled: func() bool { return !rd.CanManage() },
							OnChange: rd.SetAsksForApps,
						},
					}),
					core.Each(rd.AllowedApps, func(a protocol.ComputerApp) string { return a.ID }, func(cx *core.Scope, item func() protocol.ComputerApp, _ func() int) core.Node {
						id := core.Untracked(cx, item).ID
						return motion.FormRow{
							TitleFunc: func() string { return item().Name },
							Control:   motion.IconButton{TestID: "settings-computer-app-remove-" + id, Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.ProviderRemove(cx) + " · " + item().Name }, OnPress: func() { rd.ForgetApp(id) }},
						}
					}),
				}}
			}},
			// The grants serve both switches: what another device sees and does, and what a session does.
			core.Show{
				When: func() bool {
					s := rd.Status.Get()
					cfg := app.DaemonConfig.Get()
					return (cfg.RemoteDesktop || cfg.SessionComputerUse) && s != nil && s.Supported
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Children: []core.Node{
							grantRow(protocol.RemoteDesktopGrantScreen, func() string { return locales.SettingsRemoteDesktopScreen(cx) }, func(s *protocol.RemoteDesktopStatus) string { return s.ScreenPermission }),
							grantRow(protocol.RemoteDesktopGrantInput, func() string { return locales.SettingsRemoteDesktopInput(cx) }, func(s *protocol.RemoteDesktopStatus) string { return s.InputPermission }),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return rd.Connected() && rd.Supported() },
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TestID:    "settings-tinydroid",
						TitleFunc: func() string { return locales.SettingsTinydroid(cx) },
						DetailFunc: func() string {
							if sim, ok := rd.Simulators.Tinydroid(); ok {
								if why := rd.Simulators.UnsupportedReason(cx, sim); why != "" {
									return why
								}
								if url := rd.Simulators.WebURL(sim); sim.State == protocol.RemoteSimulatorOn && url != "" {
									return locales.SettingsTinydroidLinuxDetail(cx) + " · " + url
								}
								return locales.SettingsTinydroidLinuxDetail(cx)
							}
							if s := rd.Status.Get(); s != nil && s.OS == "darwin" {
								return locales.SettingsTinydroidMacOSUnsupported(cx)
							}
							return locales.SettingsTinydroidLinuxDetail(cx)
						},
						Control: core.View{
							TestID: "settings-tinydroid-status",
							Children: []core.Node{
								theme.Textf(func() string {
									if sim, ok := rd.Simulators.Tinydroid(); ok {
										switch sim.State {
										case protocol.RemoteSimulatorOn:
											return locales.SettingsTinydroidRunning(cx)
										case protocol.RemoteSimulatorOff:
											return locales.SettingsTinydroidReady(cx)
										case protocol.RemoteSimulatorUnsupported:
											return locales.RemoteSimulatorUnsupported(cx)
										}
									}
									if s := rd.Status.Get(); s != nil && s.OS == "darwin" {
										return locales.RemoteSimulatorUnsupported(cx)
									}
									// The host tells only while its remote desktop is on, and an older one never does.
									return ""
								}, 12.5, ui.Regular, colors.Muted),
							},
						},
					}
				},
			},
		},
	}
}
