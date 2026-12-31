package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// emptySent empties a field whose text was saved, unless something else was typed into it since.
func emptySent(field *core.Signal[string], sent string) {
	if strings.TrimSpace(field.GetUntracked()) == sent {
		field.Set("")
	}
}

// settingsTunnelsAndHub manages Cloudflare Tunnel, Tailscale Funnel, Hub Connected Hosts, Directory Sync, and Push Devices.
func settingsTunnelsAndHub(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	hostName := core.NewSignal(cx, "")
	hostURL := core.NewSignal(cx, "")
	syncSrc := core.NewSignal(cx, "")
	syncDst := core.NewSignal(cx, "")
	pushToken := core.NewSignal(cx, "")
	pushEndpoint := core.NewSignal(cx, "")

	addHubHost := func() {
		cl := app.Client()
		u := strings.TrimSpace(hostURL.GetUntracked())
		n := strings.TrimSpace(hostName.GetUntracked())
		if cl == nil || u == "" {
			return
		}
		typed := n
		if n == "" {
			n = u
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: n, URL: u}); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				emptySent(hostName, typed)
				emptySent(hostURL, u)
				app.NotifyInfo(n)
			})
			app.RefreshTunnelsAndHub()
		}()
	}

	probeHubHosts := func() {
		cl, host := app.Client(), app.ActiveHostID.GetUntracked()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hosts, err := cl.ProbeHubHosts(ctx)
			app.Scope.Post(func() {
				if app.ActiveHostID.GetUntracked() != host {
					return
				}
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				app.HubHosts.Set(hosts)
			})
		}()
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.TunnelsTitle(cx) },
			Children: []core.Node{
				core.Each(app.Tunnels.Get, func(t protocol.TunnelStatus) string { return t.Provider },
					func(cx *core.Scope, item func() protocol.TunnelStatus, _ func() int) core.Node {
						plain := motion.Look.Use(cx) != nil
						row := motion.FormRow{
							TitleFunc: func() string { return item().Provider },
							DetailFunc: func() string {
								t := item()
								if t.Running && t.PublicURL != "" {
									return t.PublicURL
								}
								if t.Running {
									return t.LocalAddr
								}
								if !t.Installed {
									return locales.SettingsProviderUnavailable(cx)
								}
								if plain {
									return ""
								}
								return locales.TunnelsSubtitle(cx)
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return item().Running },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.TunnelsStop(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
														defer cancel()
														if err := cl.StopTunnel(ctx, prov); err != nil {
															app.Scope.Post(func() { app.NotifyError(err.Error()) })
														}
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.TunnelsStart(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Disabled: func() bool { return !item().Installed },
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
														defer cancel()
														st, err := cl.StartTunnel(ctx, prov, "")
														app.Scope.Post(func() {
															if err != nil {
																app.NotifyError(err.Error())
																return
															}
															app.NotifyInfo(st.PublicURL)
														})
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
									},
								},
							},
						}
						// The built-in providers are settings of SettingsIndex; a plugin's provider has no row there.
						if e, ok := state.SettingByID("tunnels." + item().Provider); ok {
							return settingItem(cx, app, e.ID, row)
						}
						return row
					}),
			},
		},

		// Hub Connected Hosts CRUD + Probe
		motion.FormSection{
			TitleFunc: func() string { return locales.HubTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.add-host", motion.FormRow{
					TitleFunc: func() string { return locales.HubHostName(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{motion.Input{
							TestID:      "hub-host-name-input",
							Value:       hostName.Get,
							OnChange:    hostName.Set,
							Placeholder: "Mac Studio",
							LabelFunc:   func() string { return locales.HubHostName(cx) },
						}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.HubHostURL(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{motion.Input{
							TestID:      "hub-host-url-input",
							Value:       hostURL.Get,
							OnChange:    hostURL.Set,
							Placeholder: "http://100.64.0.2:6767",
							LabelFunc:   func() string { return locales.HubHostURL(cx) },
						}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TestID:   "hub-probe-btn",
							TextFunc: func() string { return locales.HubProbeAll(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  probeHubHosts,
						},
						motion.Action{
							TestID:   "hub-add-host-btn",
							TextFunc: func() string { return locales.HubAddHost(cx) },
							Icon:     lucide.Plus,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  addHubHost,
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.HubHosts.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{theme.Textf(func() string { return locales.HubHostsEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
							func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
								return settingItem(cx, app, state.HostSettingID(state.SettingsTunnels, item().ID), core.View{
									TestID: "hub-host-row-" + item().Name,
									Children: []core.Node{
										motion.FormRow{
											TitleFunc: func() string { return item().Name },
											DetailFunc: func() string {
												h := item()
												if h.LatencyMs > 0 {
													return fmt.Sprintf("%s · %dms", anytls.Redact(h.URL), h.LatencyMs)
												}
												return anytls.Redact(h.URL)
											},
											Control: core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													motion.State{TextFunc: func() string { return item().Status }},
													motion.IconButton{
														Icon:      lucide.Trash,
														Size:      24,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															cl := app.Client()
															if cl == nil {
																return
															}
															id := item().ID
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																defer cancel()
																if err := cl.RemoveHubHost(ctx, id); err != nil {
																	app.Scope.Post(func() { app.NotifyError(err.Error()) })
																}
																app.RefreshTunnelsAndHub()
															}()
														},
													},
												},
											},
										},
									},
								})
							})
					},
				},
			},
		},

		// Directory sync controls
		settingsAtComputer(cx, motion.FormSection{
			TitleFunc: func() string { return locales.DirSyncSection(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.directory-sync", motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncSource(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: syncSrc.Get, OnChange: syncSrc.Set, Placeholder: "/path/to/source", LabelFunc: func() string { return locales.DirSyncSource(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncTarget(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: syncDst.Get, OnChange: syncDst.Set, Placeholder: "/path/to/target", LabelFunc: func() string { return locales.DirSyncTarget(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TextFunc: func() string { return locales.DirSyncRun(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								cl := app.Client()
								src := strings.TrimSpace(syncSrc.GetUntracked())
								dst := strings.TrimSpace(syncDst.GetUntracked())
								if cl == nil || src == "" || dst == "" {
									return
								}
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
									defer cancel()
									res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst})
									app.Scope.Post(func() {
										if err != nil {
											app.NotifyError(err.Error())
											return
										}
										app.NotifyInfo(locales.DirSyncDone(cx, strconv.Itoa(len(res.Copied)), strconv.Itoa(len(res.Updated))))
									})
								}()
							},
						},
					},
				},
			},
		}),

		// Push Notifications & Registered Devices list
		motion.FormSection{
			TitleFunc: func() string { return locales.PushTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "push.register-device", motion.FormRow{
					TitleFunc: func() string { return locales.PushTokenLabel(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: pushToken.Get, OnChange: pushToken.Set, Placeholder: "ExponentPushToken[...]", LabelFunc: func() string { return locales.PushTokenLabel(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.PushWebhookURLLabel(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: pushEndpoint.Get, OnChange: pushEndpoint.Set, Placeholder: "https://hooks.example.com/notify", LabelFunc: func() string { return locales.PushWebhookURLLabel(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TextFunc: func() string { return locales.ActionSave(cx) },
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								tok, endpoint := strings.TrimSpace(pushToken.GetUntracked()), strings.TrimSpace(pushEndpoint.GetUntracked())
								if app.Client() == nil || tok == "" {
									return
								}
								app.Push.Register(protocol.PushDevice{Token: tok, EndpointURL: endpoint}, func(err error) {
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									emptySent(pushToken, tok)
									emptySent(pushEndpoint, endpoint)
									app.NotifyInfo(locales.PushDeviceRegistered(cx))
								})
							},
						},
						motion.Action{
							TextFunc: func() string { return locales.PushSendTest(cx) },
							Icon:     lucide.Bell,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if app.Client() == nil {
									return
								}
								app.Push.Test(locales.PushTestTitle(cx), locales.PushTestBody(cx), func(sent int, err error) {
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									app.NotifyInfo(locales.PushTestSent(cx, sent))
								})
							},
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.PushDevices.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{theme.Textf(func() string { return locales.PushDevicesEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.PushDevices.Get, func(d protocol.PushDevice) string { return d.Token },
							func(cx *core.Scope, item func() protocol.PushDevice, _ func() int) core.Node {
								return motion.FormRow{
									TitleFunc:  func() string { return item().Token },
									DetailFunc: func() string { return item().EndpointURL },
									Control: motion.IconButton{
										Icon:      lucide.Trash,
										Size:      24,
										LabelFunc: func() string { return locales.ActionDelete(cx) },
										OnPress: func() {
											app.Push.Unregister(item().Token, func(err error) {
												if err != nil {
													app.NotifyError(err.Error())
												}
											})
										},
									},
								}
							})
					},
				},
			},
		},
	}
}
