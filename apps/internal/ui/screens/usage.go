package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UsageDialog shows over the current destination of a wide window while UsageOpen is on: multi-provider quota utilization windows, token totals, and USD spend, and on its Resources tab the memory and CPU of every session, terminal and script. Closing it leaves the user where they were. The compact layout has a page of it (PhoneUsage).
func UsageDialog(cx *core.Scope, app *state.AppState) core.Node {
	tab, fleet := app.Resources.UsageTab, app.Resources.Fleet
	hostIDs := core.NewMemoFunc(cx, func() []string {
		out := []string{state.UsageAllHosts, ""}
		for _, h := range app.RemoteHosts() {
			if h.Status != state.RemoteOffline {
				out = append(out, h.ID)
			}
		}
		return out
	}, slices.Equal[[]string])
	wasOpen := false
	cx.Effect(func() {
		open := app.UsageOpen.Get()
		if !open {
			if wasOpen {
				wasOpen = false
				cx.Untrack(func() { fleet.Host.Set("") })
			}
			return
		}
		hosts := hostIDs.Get()
		_ = tab.Get()
		justOpened := !wasOpen
		wasOpen = true
		cx.Untrack(func() {
			cur := fleet.Host.GetUntracked()
			if justOpened && cur == "" {
				fleet.Host.Set(state.UsageAllHosts)
			} else if !slices.Contains(hosts, cur) {
				fleet.SetHost(state.UsageAllHosts)
				return
			}
			app.Resources.RefreshTab(false)
		})
	})
	cx.Cleanup(func() { fleet.Host.Set("") })
	return usageDialog(cx, app, func() { RefreshUsage(app) })
}

// RefreshUsage reads what the open tab shows again.
func RefreshUsage(app *state.AppState) {
	app.Resources.RefreshTab(true)
}

func usageDialogHostLabel(cx *core.Scope, app *state.AppState) string {
	host := app.Resources.Fleet.Shown()
	if host == state.UsageAllHosts {
		return locales.PhUsageAllComputers(cx)
	}
	if host != "" {
		if h, ok := app.RemoteHost(host); ok && h.Name != "" {
			return h.Name
		}
	}
	return app.ActiveHostName()
}

func usageDialog(cx *core.Scope, app *state.AppState, refresh func()) core.Node {
	tab, fleet := app.Resources.UsageTab, app.Resources.Fleet
	// A closed dialog follows no window and keeps its last size, with which it fades out.
	var lastWidth core.Points
	lastMaxH := core.Points(240)
	dialogWidth := core.NewMemo(cx, func() core.Points {
		if app.UsageOpen.Get() {
			lastWidth = 0
			if w := cx.Env().Window().Width; w > 0 {
				lastWidth = min(880, w-40)
			}
		}
		return lastWidth
	})
	scrollMaxH := core.NewMemo(cx, func() core.Points {
		if app.UsageOpen.Get() {
			lastMaxH = max(240, cx.Env().Window().Height-240)
		}
		return lastMaxH
	})
	hasRemoteHosts := core.NewMemo(cx, func() bool {
		return len(app.RemoteHosts()) > 0
	})
	return motion.Dialog{
		TestID:       "usage-modal",
		Open:         app.UsageOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { app.UsageOpen.Set(open) },
		TitleFunc:    func() string { return locales.UsageTitle(cx) },
		// Wider than a dialog's default, for the quota cards and history filter bar.
		StyleFunc: func() core.Style {
			if w := dialogWidth.Get(); w > 0 {
				return core.Style{Width: core.Pt(w)}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.View{
				TestID: "screen-usage",
				Style:  core.Style{Gap: 16, Width: core.Pct(100)},
				Children: []core.Node{
					shellkit.Heading(cx, app, "resource-ledger", lucide.Gauge, func() string { return locales.CampusEnergy(cx) }, func() string {
						label := locales.UsageTabQuotas(cx)
						switch tab.Get() {
						case state.UsageTabResources:
							label = locales.UsageTabResources(cx)
						case state.UsageTabHistory:
							label = locales.UsageTabHistory(cx)
						}
						return usageDialogHostLabel(cx, app) + "  ·  " + label
					}),
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							motion.Tabs[string]{
								TestID: "usage-tabs",
								OptionsFunc: func() []ui.Option[string] {
									return []ui.Option[string]{
										{Value: state.UsageTabQuotas, Label: locales.UsageTabQuotas(cx), TestID: "usage-tab-quotas"},
										{Value: state.UsageTabHistory, Label: locales.UsageTabHistory(cx), TestID: "usage-tab-history"},
										{Value: state.UsageTabResources, Label: locales.UsageTabResources(cx), TestID: "usage-tab-resources"},
									}
								},
								Value:    tab.Get,
								OnChange: tab.Set,
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									core.Show{
										When: hasRemoteHosts.Get,
										Then: func(cx *core.Scope) core.Node {
											return motion.Select[string]{
												TestID:    "usage-host-select",
												LabelFunc: func() string { return locales.SharedPagesServer(cx) },
												Style:     core.Style{MinWidth: core.Pt(160)},
												Value:     fleet.Shown,
												OnChange:  fleet.SetHost,
												OptionsFunc: func() []ui.Option[string] {
													opts := []ui.Option[string]{
														{Value: state.UsageAllHosts, Label: locales.PhUsageAllComputers(cx), TestID: "usage-host-all"},
														{Value: "", Label: app.ActiveHostName(), TestID: "usage-host-here"},
													}
													for _, h := range app.RemoteHosts() {
														if h.Status != state.RemoteOffline {
															opts = append(opts, ui.Option[string]{Value: h.ID, Label: h.Name, TestID: "usage-host-" + h.ID})
														}
													}
													return opts
												},
											}
										},
									},
									motion.IconButton{
										TestID:    "usage-refresh-btn",
										Icon:      lucide.RefreshCw,
										Size:      28,
										LabelFunc: func() string { return locales.UsageRefresh(cx) },
										OnPress:   refresh,
									},
								},
							},
						},
					},
					core.Scroll{
						StyleFunc: func() core.Style {
							return core.Style{MaxHeight: core.Pt(scrollMaxH.Get())}
						},
						Children: []core.Node{
							motion.Reveal{
								When: func() bool { return tab.Get() == state.UsageTabResources },
								Then: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return fleet.Shown() == state.UsageAllHosts },
										Then: func(cx *core.Scope) core.Node { return usageMachines(cx, app) },
										Else: func(cx *core.Scope) core.Node { return usageview.Resources(cx, app) },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return motion.Reveal{
										When: func() bool { return tab.Get() == state.UsageTabHistory },
										Then: func(cx *core.Scope) core.Node { return usageview.History(cx, app) },
										Else: func(cx *core.Scope) core.Node { return usageQuotas(cx, app) },
									}
								},
							},
						},
					},
				},
			},
		},
	}
}

// usageMachines lists every computer in the cluster when the Resources tab shows all computers. Clicking a computer drills into its running sessions, terminals, and scripts.
func usageMachines(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	fleet := app.Resources.Fleet
	busy := func(id string) func() string {
		return func() string {
			switch m := fleet.Machines.Get()[id]; {
			case m.NeedsUpdate:
				return locales.UsageHistoryNeedsUpdate(cx)
			case m.Status != nil:
				return usageview.MachineSummary(cx, *m.Status)
			}
			return ""
		}
	}
	machineRow := func(testID, hostID string, name, detail func() string, off func() bool) core.Node {
		return motion.Button{
			TestID:    testID,
			LabelFunc: name,
			Disabled:  off,
			OnPress:   func(core.PressEvent) { fleet.SetHost(hostID) },
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            12,
				Padding:        core.Symmetric(12, 14),
				CornerRadius:   10,
				BorderWidth:    1,
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:  colors.Surface(),
					BorderColor: colors.Border(),
					Hover:       &core.Style{Background: colors.Inset()},
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						theme.Textf(name, 13.5, ui.Semibold, colors.Text),
						core.Show{
							When: func() bool { return detail() != "" },
							Then: func(cx *core.Scope) core.Node {
								return theme.Textf(detail, 12, ui.Regular, colors.Muted)
							},
						},
					},
				},
				theme.Icon(lucide.ChevronRight, 15, colors.Muted),
			},
		}
	}
	return core.View{
		TestID: "usage-machines",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			machineRow("usage-machine-here", "", app.ActiveHostName, busy(""), nil),
			core.Each(app.RemoteHosts, func(h state.RemoteHost) string { return h.ID }, func(cx *core.Scope, item func() state.RemoteHost, _ func() int) core.Node {
				id := item().ID
				off := func() bool { return item().Status == state.RemoteOffline }
				return machineRow("usage-machine-"+id, id, func() string { return item().Name }, func() string {
					if off() {
						return locales.HomeHostOffline(cx)
					}
					return busy(id)()
				}, off)
			}),
		},
	}
}

func equalUsageCard(a, b state.UsageCard) bool {
	return a.Key == b.Key && a.Here == b.Here && slices.Equal(a.Hosts, b.Hosts) && state.EqualUsageSnapshot(a.UsageSnapshot, b.UsageSnapshot)
}

// usageQuotas is the Quotas tab: provider quota windows, token totals and recorded spend.
func usageQuotas(cx *core.Scope, app *state.AppState) core.Node {
	colors, compact := ui.ColorsOf(cx), compactMemo(cx)
	now := usageview.MinuteClock(cx)
	app.KeepUsageFresh(cx, now)
	fleet := app.Resources.Fleet
	cards := core.NewMemoFunc(cx, fleet.Cards, func(a, b []state.UsageCard) bool {
		return slices.EqualFunc(a, b, equalUsageCard)
	})
	type usageTotals struct {
		sessions int
		tokens   int64
		cost     protocol.UsageTotal
		empty    bool
	}
	totals := core.NewMemo(cx, func() usageTotals {
		cs := cards.Get()
		snaps := state.CardSnapshots(cs)
		t := usageTotals{empty: len(snaps) == 0, cost: usageview.SnapshotCost(snaps...)}
		for i := range snaps {
			s := &snaps[i]
			t.sessions += s.Sessions
			t.tokens += s.InputTokens + s.OutputToken
		}
		return t
	})
	totalSessions := core.NewMemo(cx, func() int { return totals.Get().sessions })
	totalTokens := core.NewMemo(cx, func() int64 { return totals.Get().tokens })
	totalSpend := core.NewMemo(cx, func() protocol.UsageTotal { return totals.Get().cost })
	isEmpty := core.NewMemo(cx, func() bool { return totals.Get().empty })
	return core.View{
		Style: core.Style{Gap: 16},
		Children: []core.Node{
			core.Show{When: func() bool { return !compact.Get() }, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return locales.UsageSubtitle(cx) }, 12.5, ui.Regular, colors.Muted)
			}},
			// Summary strip
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12},
				Children: []core.Node{
					usageStatCard(colors, compact.Get, func() string { return locales.UsageTotalSessions(cx) }, func() string {
						return strconv.Itoa(totalSessions.Get())
					}),
					usageStatCard(colors, compact.Get, func() string { return locales.UsageTotalTokens(cx) }, func() string {
						return usageview.CompactTokens(totalTokens.Get())
					}),
					usageStatCard(colors, compact.Get, func() string { return locales.UsageRecordedSpend(cx) }, func() string {
						return usageview.HistoryCost(cx, totalSpend.Get())
					}),
				},
			},
			core.Show{
				When: func() bool { return len(fleet.Unread.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "usage-unread",
						Children: []core.Node{
							theme.Textf(func() string {
								return locales.PhUsageUnread(cx, i18n.FormatList(i18n.Language(cx), fleet.Unread.Get(), i18n.Conjunction, i18n.LongWidth))
							}, 12, ui.Regular, colors.Muted),
						},
					}
				},
			},
			core.Show{
				When: isEmpty.Get,
				Then: func(cx *core.Scope) core.Node {
					return centeredEmpty(cx, "observatory", func() string { return locales.UsageNoSources(cx) },
						motion.Action{
							TextFunc: func() string { return locales.UsageRefresh(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.Resources.RefreshTab(true) },
						})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 12},
						Children: []core.Node{
							core.EachFunc(cards.Get, func(u state.UsageCard) string { return u.Key }, equalUsageCard,
								func(cx *core.Scope, item func() state.UsageCard, _ func() int) core.Node {
									return usageCardWith(cx, app, colors, compact.Get, item, now.Get)
								}),
						},
					}
				},
			},
		},
	}
}

func usageStatCard(colors ui.Colors, compact func() bool, label, value func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow: 1,
			Gap:      4,
		},
		StyleFunc: func() core.Style {
			if compact() {
				return core.Style{MinWidth: core.Pt(80)}
			}
			return core.Style{MinWidth: core.Pt(160), Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			theme.Textf(label, 11.5, ui.Regular, colors.Muted),
			theme.Textf(value, 18, ui.Semibold, colors.Text),
		},
	}
}

func usageCard(cx *core.Scope, app *state.AppState, colors ui.Colors, item func() protocol.UsageSnapshot, now func() time.Time) core.Node {
	return usageCardWith(cx, app, colors, compactMemo(cx).Get, func() state.UsageCard {
		snap := item()
		return state.UsageCard{Key: snap.Provider, UsageSnapshot: snap, Here: true}
	}, now)
}

func usageCardWith(cx *core.Scope, app *state.AppState, colors ui.Colors, compact func() bool, card func() state.UsageCard, now func() time.Time) core.Node {
	item := func() protocol.UsageSnapshot { return card().UsageSnapshot }
	c0 := core.Untracked(cx, card)
	u := c0.UsageSnapshot
	cardKey := cmp.Or(c0.Key, u.Provider)
	chipMetrics := core.NewMemoFunc(cx, func() []protocol.UsageMetric { return UsageChipMetrics(item()) }, slices.Equal)
	hasChips := core.NewMemo(cx, func() bool { return len(chipMetrics.Get()) > 0 })
	label := core.NewMemo(cx, func() string { return item().Label })
	plan := core.NewMemo(cx, func() string { return item().Plan })
	hasPlan := core.NewMemo(cx, func() bool { return plan.Get() != "" })
	hostsLine := core.NewMemo(cx, func() string { return strings.Join(card().Hosts, " · ") })
	hasHosts := core.NewMemo(cx, func() bool { return hostsLine.Get() != "" })
	cardCost := core.NewMemo(cx, func() protocol.UsageTotal { return usageview.SnapshotCost(item()) })
	hasCost := core.NewMemo(cx, func() bool { return cardCost.Get().CostUSD > 0 })
	status := core.NewMemo(cx, func() string { return item().Status })
	hasWindows := core.NewMemo(cx, func() bool { return usageview.HasWindows(item()) })
	showsTotal := core.NewMemo(cx, func() bool { return item().UsedPercent > 0 && !hasWindows.Get() })
	totalMetric := core.NewMemo(cx, func() protocol.UsageMetric {
		snap := item()
		return protocol.UsageMetric{UsedPercent: snap.UsedPercent, ResetAt: snap.ResetAt}
	})
	isKept := core.NewMemo(cx, func() bool { return state.UsageKept(item()) })
	hasError := core.NewMemo(cx, func() bool { return item().Error != "" || item().ErrorCode != "" })
	statusColor := core.NewMemo(cx, func() core.Color {
		snap := item()
		switch snap.Status {
		case "ok":
			if snap.UsedPercent >= 90 {
				return theme.StatusDanger(cx.Dark())
			}
			if snap.UsedPercent >= 70 {
				return theme.StatusWarning(cx.Dark())
			}
			return theme.StatusSuccess(cx.Dark())
		case "error":
			return theme.StatusDanger(cx.Dark())
		default:
			return colors.Muted()
		}
	})
	keptStyle := func() core.Style {
		if isKept.Get() {
			return core.Style{Opacity: core.Alpha(.55)}
		}
		return core.Style{}
	}

	return core.View{
		TestID: "usage-card-" + cardKey,
		Style: core.Style{
			Gap: 10,
		},
		StyleFunc: func() core.Style {
			if compact() {
				return core.Style{Padding: core.Symmetric(12, 0), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
			}
			return core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
								StyleFunc: func() core.Style { return core.Style{Background: statusColor.Get()} },
							},
							theme.ProviderMark{Provider: u.Provider, Extends: app.ProviderExtends(u.Provider), Size: 16},
							theme.Textf(label.Get, 14, ui.Semibold, colors.Text),
							core.Show{
								When: hasPlan.Get,
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return usageview.PlanLabel(cx, plan.Get()) }}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Show{
								When: hasCost.Get,
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return usageview.HistoryCost(cx, cardCost.Get()) }, 12.5, ui.Medium, colors.Text)
								},
							},
							core.Show{When: compact, Then: func(cx *core.Scope) core.Node {
								return Pages.Use(cx).Status(cx, func() string { return usageview.StatusLabel(cx, status.Get()) })
							}, Else: func(cx *core.Scope) core.Node {
								return motion.Badge{TextFunc: func() string { return usageview.StatusLabel(cx, status.Get()) }}
							}},
						},
					},
				},
			},
			core.Show{
				When: hasHosts.Get,
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(hostsLine.Get, 12, ui.Regular, colors.Muted)
				},
			},
			core.Show{
				When: hasWindows.Get,
				Then: func(cx *core.Scope) core.Node { return usageview.Windows(cx, app, item, true) },
			},
			core.Show{
				When: showsTotal.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style:     core.Style{Gap: 4},
						StyleFunc: keptStyle,
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										return cmp.Or(usageview.ResetLabel(cx, totalMetric.Get().ResetAt, now()), locales.UsageTitle(cx))
									}, 12, ui.Regular, colors.Muted),
									theme.Textf(func() string { return usageview.ShareText(cx, totalMetric.Get(), now()) }, 12, ui.Medium, colors.Text),
								},
							},
							ui.Progress{
								TestID:    "usage-total-" + u.Provider,
								LabelFunc: label.Get,
								Value:     func() float32 { return float32(usageview.Share(totalMetric.Get(), now())) },
							},
						},
					}
				},
			},
			core.Show{
				When: hasChips.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style:     core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
						StyleFunc: keptStyle,
						Children: []core.Node{
							core.Each(chipMetrics.Get, func(m protocol.UsageMetric) string { return m.Label },
								func(cx *core.Scope, mFn func() protocol.UsageMetric, _ func() int) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											if compact() {
												return core.Style{Margin: core.Edges{Right: 6}}
											}
											return core.Style{Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1, Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											theme.Textf(func() string { return usageview.MetricValue(cx, mFn()) }, 11.5, ui.Regular, colors.Text),
										},
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: hasError.Get,
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string {
						snap := item()
						if snap.ErrorCode == protocol.UsageErrorNoCredentials && !state.UsageKept(snap) && app.Resources.Fleet.Shown() == state.UsageAllHosts && len(app.RemoteHosts()) > 0 {
							return locales.PhUsageSignedOut(cx)
						}
						return usageview.FailureNote(cx, snap, now())
					}, 12, ui.Regular, colors.Muted)
				},
			},
		},
	}
}

// UsageChipMetrics are the metrics shown as chips: counters, spend and balances, and percent metrics of sources that do not report windows.
func UsageChipMetrics(u protocol.UsageSnapshot) []protocol.UsageMetric {
	var out []protocol.UsageMetric
	for _, m := range u.Metrics {
		if !state.IsUsageWindow(m) {
			out = append(out, m)
		}
	}
	return out
}
