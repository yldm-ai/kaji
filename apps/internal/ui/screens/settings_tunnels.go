package screens

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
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

	// asked holds what the host was asked for and has not answered yet, so that pressing a button again does not ask twice.
	asked := core.NewSignalFunc(cx, map[string]bool{}, nil)
	key := func(what string) string { return app.ActiveHostID.Get() + " " + what }
	waits := func(what string) func() bool { return func() bool { return asked.Get()[key(what)] } }
	// ask runs call for the button that waits for what, and then answered. The host tells why it refused.
	ask := func(what string, timeout time.Duration, call func(context.Context, *client.Client) error, answered func()) {
		cl := app.Client()
		if cl == nil {
			app.NotifyError(locales.DaemonNotConnected(cx))
			return
		}
		what = core.Untracked(cx, func() string { return key(what) })
		set := func(on bool) {
			asked.Update(func(m map[string]bool) map[string]bool {
				m = maps.Clone(m)
				m[what] = on
				return m
			})
		}
		set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			err := call(ctx, cl)
			app.Scope.Post(func() {
				set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if answered != nil {
					answered()
				}
			})
		}()
	}

	addHubHost := func() {
		u := strings.TrimSpace(hostURL.GetUntracked())
		n := strings.TrimSpace(hostName.GetUntracked())
		if u == "" {
			return
		}
		typed := n
		if n == "" {
			n = u
		}
		ask("add-host", 8*time.Second, func(ctx context.Context, cl *client.Client) error {
			_, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: n, URL: u})
			return err
		}, func() {
			emptySent(hostName, typed)
			emptySent(hostURL, u)
			app.NotifyInfo(n)
			app.RefreshTunnelsAndHub()
		})
	}

	probeHubHosts := func() {
		host := app.ActiveHostID.GetUntracked()
		var hosts []protocol.ConnectedHost
		ask("probe", 10*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
			hosts, err = cl.ProbeHubHosts(ctx)
			return err
		}, func() {
			if app.ActiveHostID.GetUntracked() == host {
				app.HubHosts.Set(hosts)
			}
		})
	}

	// A computer that is gone from the list takes the credential of its pairing with it.
	removing := core.NewSignal[*settingsQuestion](cx, nil)
	removeHubHost := func(h protocol.ConnectedHost) {
		q := settingsQuestion{Title: locales.HostRemoveTitle(cx, h.Name), Text: locales.HostRemovePairedText(cx), Action: locales.HostRemove(cx), Go: func() {
			ask("remove "+h.ID, 8*time.Second, func(ctx context.Context, cl *client.Client) error {
				defer app.RefreshTunnelsAndHub()
				return cl.RemoveHubHost(ctx, h.ID)
			}, nil)
		}}
		if strings.HasPrefix(h.URL, "ssh://") {
			q.Text = locales.HostRemoveText(cx)
		}
		removing.Set(&q)
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.TunnelsTitle(cx) },
			Children: []core.Node{
				core.Each(app.Tunnels.Get, func(t protocol.TunnelStatus) string { return t.Provider },
					func(cx *core.Scope, item func() protocol.TunnelStatus, _ func() int) core.Node {
						plain := motion.Look.Use(cx) != nil
						provider := item().Provider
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
												Busy:     waits("tunnel " + provider),
												OnPress: func() {
													ask("tunnel "+provider, 10*time.Second, func(ctx context.Context, cl *client.Client) error {
														defer app.RefreshTunnelsAndHub()
														return cl.StopTunnel(ctx, provider)
													}, nil)
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.TunnelsStart(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Disabled: func() bool { return !item().Installed },
												Busy:     waits("tunnel " + provider),
												OnPress: func() {
													var st protocol.TunnelStatus
													ask("tunnel "+provider, 15*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
														defer app.RefreshTunnelsAndHub()
														st, err = cl.StartTunnel(ctx, provider, "")
														return err
													}, func() { app.NotifyInfo(st.PublicURL) })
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
							NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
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
							Busy:     waits("probe"),
							OnPress:  probeHubHosts,
						},
						motion.Action{
							TestID:   "hub-add-host-btn",
							TextFunc: func() string { return locales.HubAddHost(cx) },
							Icon:     lucide.Plus,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Busy:     waits("add-host"),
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
								id := item().ID
								return settingItem(cx, app, state.HostSettingID(state.SettingsTunnels, id), core.View{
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
													motion.State{TextFunc: func() string { return hostview.LinkedWords(cx, item()) }},
													motion.IconButton{
														Icon:      lucide.Trash,
														Size:      24,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														Disabled:  waits("remove " + id),
														OnPress:   func() { removeHubHost(core.Untracked(cx, item)) },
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

		settingsAsk(cx, "hub-host-remove-ask", removing),

		// Directory sync controls
		settingsAtComputer(cx, motion.FormSection{
			TitleFunc: func() string { return locales.DirSyncSection(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.directory-sync", motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncSource(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: syncSrc.Get, OnChange: syncSrc.Set, Placeholder: "/path/to/source", LabelFunc: func() string { return locales.DirSyncSource(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.DirSyncTarget(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: syncDst.Get, OnChange: syncDst.Set, Placeholder: "/path/to/target", LabelFunc: func() string { return locales.DirSyncTarget(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TestID:   "directory-sync-btn",
							TextFunc: func() string { return locales.DirSyncRun(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							Busy:     waits("sync"),
							OnPress: func() {
								src := strings.TrimSpace(syncSrc.GetUntracked())
								dst := strings.TrimSpace(syncDst.GetUntracked())
								if src == "" || dst == "" {
									return
								}
								var res protocol.DirectorySyncResult
								ask("sync", 30*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
									res, err = cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst})
									return err
								}, func() {
									app.NotifyInfo(locales.DirSyncDone(cx, strconv.Itoa(len(res.Copied)), strconv.Itoa(len(res.Updated))))
								})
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
						Children:  []core.Node{motion.Input{TestID: "push-token-input", NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: pushToken.Get, OnChange: pushToken.Set, Placeholder: "ExponentPushToken[...]", LabelFunc: func() string { return locales.PushTokenLabel(cx) }}},
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.PushWebhookURLLabel(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{TestID: "push-webhook-input", NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: pushEndpoint.Get, OnChange: pushEndpoint.Set, Placeholder: "https://hooks.example.com/notify", LabelFunc: func() string { return locales.PushWebhookURLLabel(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{
							TestID:   "push-save",
							TextFunc: func() string { return locales.ActionSave(cx) },
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							Disabled: func() bool {
								return strings.TrimSpace(pushToken.Get()) == "" && strings.TrimSpace(pushEndpoint.Get()) == ""
							},
							OnPress: func() {
								tok, endpoint := strings.TrimSpace(pushToken.GetUntracked()), strings.TrimSpace(pushEndpoint.GetUntracked())
								if app.Client() == nil {
									app.NotifyError(locales.DaemonNotConnected(cx))
									return
								}
								saved := func(err error) {
									if err != nil {
										app.NotifyError(err.Error())
										return
									}
									emptySent(pushToken, tok)
									emptySent(pushEndpoint, endpoint)
									app.NotifyInfo(locales.PushDeviceRegistered(cx))
								}
								if endpoint == "" {
									app.Push.Register(protocol.PushDevice{Token: tok}, saved)
									return
								}
								// A webhook needs no token of the user's: the host sends one of its own with every notification.
								app.Push.RegisterWebhook(cmp.Or(tok, state.NewWebhookToken()), "", endpoint, saved)
							},
						},
						motion.Action{
							TextFunc: func() string { return locales.PushSendTest(cx) },
							Icon:     lucide.Bell,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if app.Client() == nil {
									app.NotifyError(locales.DaemonNotConnected(cx))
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
									TitleFunc:  func() string { return state.PushDeviceName(item()) },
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
