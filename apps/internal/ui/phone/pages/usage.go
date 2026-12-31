package pages

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneUsage is the page of what the sessions use: quotas, tokens and spend, and the memory and CPU of what runs.
func PhoneUsage(cx *core.Scope, app *state.AppState) core.Node {
	tab, fleet := app.Resources.UsageTab, app.Resources.Fleet
	// The page begins with all computers. One that goes away leaves them.
	hosts := core.NewMemoFunc(cx, func() []phone.Chip { return usageHosts(cx, app) }, slices.Equal[[]phone.Chip])
	cx.Effect(func() {
		if !slices.ContainsFunc(hosts.Get(), func(c phone.Chip) bool { return c.ID == usageHostChip(fleet.Host.Get()) }) {
			cx.Untrack(func() { fleet.SetHost(state.UsageAllHosts) })
		}
	})
	fleet.Host.Set(state.UsageAllHosts)
	cx.Effect(func() {
		hosts.Get()
		tab.Get()
		cx.Untrack(func() { app.Resources.RefreshTab(false) })
	})
	cx.Cleanup(func() { fleet.SetHost("") })
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "usage-modal", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, func() string { return locales.NavUsage(cx) }, phone.Back(cx, app),
				phone.IconButton{TestID: "usage-refresh-btn", Icon: lucide.RefreshCw, Label: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { screens.RefreshUsage(app) }}),
			phone.UnderBar(cx, phone.Column("screen-usage", core.View{Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 16}}, Children: []core.Node{
				core.View{TestID: "usage-tabs", Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 12}}, Children: []core.Node{phone.Segments(cx, "usage-tab-", []string{state.UsageTabQuotas, state.UsageTabHistory, state.UsageTabResources}, func(v string) string {
					switch v {
					case state.UsageTabHistory:
						return locales.UsageTabHistory(cx)
					case state.UsageTabResources:
						return locales.UsageTabResources(cx)
					}
					return locales.UsageTabQuotas(cx)
				}, func(v string) string { return v }, tab.Get, func(v string) { tab.Set(v) })}},
				core.Show{When: func() bool { return len(hosts.Get()) > 2 }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Margin: core.Edges{Top: -8, Bottom: 6}}, Children: []core.Node{phone.Chips(cx, "usage-host", hosts.Get, func() string { return usageHostChip(fleet.Host.Get()) }, func(id string) {
						if id == usageHostHere {
							id = ""
						}
						fleet.SetHost(id)
					})}}
				}},
				core.Show{When: func() bool { return tab.Get() == state.UsageTabResources }, Then: func(cx *core.Scope) core.Node {
					return core.Show{When: func() bool { return fleet.Shown() == state.UsageAllHosts }, Then: func(cx *core.Scope) core.Node { return settingsMachines(cx, app) }, Else: func(cx *core.Scope) core.Node { return settingsResources(cx, app) }}
				}, Else: func(cx *core.Scope) core.Node {
					return core.Show{When: func() bool { return tab.Get() == state.UsageTabHistory }, Then: func(cx *core.Scope) core.Node { return settingsHistory(cx, app) }, Else: func(cx *core.Scope) core.Node { return settingsQuotas(cx, app) }}
				}},
			}})),
		}}
	})
}

// usageHostHere is the chip of the active computer, whose UsageFleet.Host is empty.
const usageHostHere = "here"

func usageHostChip(host string) string { return cmp.Or(host, usageHostHere) }

// usageHosts are the choices of computers: all of them, then each that answers.
func usageHosts(cx *core.Scope, app *state.AppState) []phone.Chip {
	out := []phone.Chip{{ID: state.UsageAllHosts, Text: locales.PhUsageAllComputers(cx)}, {ID: usageHostHere, Text: app.ActiveHostName()}}
	for _, h := range app.RemoteHosts() {
		if h.Status != state.RemoteOffline {
			out = append(out, phone.Chip{ID: h.ID, Text: h.Name})
		}
	}
	return out
}

// usageUnread names the computers that the figures above it leave out.
func usageUnread(cx *core.Scope, of func() []string) core.Node {
	return core.Show{When: func() bool { return len(of()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "usage-unread", Style: core.Style{Padding: core.Symmetric(0, 2*phone.Inset)}, Children: []core.Node{
			phone.Label(func() string {
				return locales.PhUsageUnread(cx, i18n.FormatList(i18n.Language(cx), of(), i18n.Conjunction, i18n.LongWidth))
			}, phone.TypeMeta, phone.ColorsOf(cx).Faint, 0),
		}}
	}}
}

// settingsMachines is how busy each computer is. A press shows what runs there.
func settingsMachines(cx *core.Scope, app *state.AppState) core.Node {
	fleet := app.Resources.Fleet
	line := func(id string, name, detail func() string, off func() bool) core.Node {
		return prefsui.SettingsLine{TestID: "usage-machine-" + usageHostChip(id), Title: name, Lines: 1, Push: true, Detail: detail, Disabled: off, OnPress: func() { fleet.SetHost(id) }}
	}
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
	return core.View{TestID: "usage-machines", Style: core.Style{Gap: 12}, Children: []core.Node{
		phone.Card(cx, "",
			line("", app.ActiveHostName, busy(""), nil),
			core.Each(app.RemoteHosts, func(h state.RemoteHost) string { return h.ID }, func(cx *core.Scope, item func() state.RemoteHost, _ func() int) core.Node {
				id, off := item().ID, func() bool { return item().Status == state.RemoteOffline }
				return line(id, func() string { return item().Name }, func() string {
					if off() {
						return locales.HomeHostOffline(cx)
					}
					return busy(id)()
				}, off)
			}),
		),
	}}
}

// usageTotals is a card of figures beside each other, each made by usageTotal.
func usageTotals(cx *core.Scope, id string, figures ...core.Node) core.Node {
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12, Margin: core.Symmetric(0, phone.Inset), Padding: core.Symmetric(14, phone.Inset)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(phone.ColorsOf(cx).Surface), Children: figures}
}

func usageTotal(cx *core.Scope, label func() string, of func() string) core.Node {
	colors := phone.ColorsOf(cx)
	figure := phone.Label(of, phone.TypeName.Merge(core.Style{FontVariant: core.FontTabularNums}), colors.Text, 1)
	figure.AdjustsFontSizeToFit, figure.MinimumFontScale = true, .6
	return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(88), Gap: 1}, Children: []core.Node{
		figure,
		phone.Label(label, phone.TypeMeta, colors.Faint, 2),
	}}
}

// settingsQuotas are the totals of everything recorded, then a card for each provider with its quota windows.
func settingsQuotas(cx *core.Scope, app *state.AppState) core.Node {
	lang := func() string { return i18n.Language(cx) }
	app.KeepUsageFresh(cx, usageview.MinuteClock(cx))
	fleet := app.Resources.Fleet
	cards := core.NewMemoFunc(cx, fleet.Cards, nil)
	return core.Show{When: func() bool { return len(cards.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return phone.EmptyList(cx, lucide.Gauge, func() string { return locales.UsageNoSources(cx) }, phone.Button{TestID: "usage-refresh", Text: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { app.Resources.RefreshTab(true) }})
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			usageTotals(cx, "usage-totals",
				usageTotal(cx, func() string { return locales.UsageTotalSessions(cx) }, func() string {
					n := 0
					for _, s := range cards.Get() {
						n += s.Sessions
					}
					return i18n.FormatInteger(lang(), float64(n))
				}),
				usageTotal(cx, func() string { return locales.UsageTotalTokens(cx) }, func() string {
					var n int64
					for _, s := range cards.Get() {
						n += s.InputTokens + s.OutputToken
					}
					return i18n.FormatInteger(lang(), float64(n))
				}),
				usageTotal(cx, func() string { return locales.UsageRecordedSpend(cx) }, func() string {
					return usageview.ShortCost(cx, usageview.SnapshotCost(state.CardSnapshots(cards.Get())...))
				}),
			),
			usageUnread(cx, fleet.Unread.Get),
			core.Each(cards.Get, func(u state.UsageCard) string { return u.Key }, func(cx *core.Scope, item func() state.UsageCard, _ func() int) core.Node {
				return settingsQuota(cx, app, item)
			}),
		}}
	}}
}

// settingsQuota is one provider: its plan or why it has no quota, its windows and what else it counts.
func settingsQuota(cx *core.Scope, app *state.AppState, card func() state.UsageCard) core.Node {
	item := func() protocol.UsageSnapshot { return card().UsageSnapshot }
	colors := phone.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	windows := func() []protocol.UsageMetric {
		var out []protocol.UsageMetric
		for _, m := range item().Metrics {
			if state.IsUsageWindow(m) {
				out = append(out, m)
			}
		}
		// A source without windows can still say how much of its quota is used.
		if u := item(); len(out) == 0 && u.UsedPercent > 0 {
			out = append(out, protocol.UsageMetric{Label: usageview.PlanLabel(cx, u.Plan), UsedPercent: u.UsedPercent, ResetAt: u.ResetAt})
		}
		return out
	}
	aside := func() string {
		switch u := item(); {
		case u.Error != "" || u.ErrorCode != "":
			return ""
		case u.CostUSD > 0:
			return usageview.ShortCost(cx, usageview.SnapshotCost(u))
		case u.Plan != "":
			return usageview.PlanLabel(cx, u.Plan)
		case u.Status != "ok":
			return usageview.StatusLabel(cx, u.Status)
		}
		return ""
	}
	extra := func() string {
		var out []string
		for _, m := range screens.UsageChipMetrics(item()) {
			out = append(out, usageview.MetricValue(cx, m))
		}
		return strings.Join(out, "\n")
	}
	line := func(text func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(text, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset}}), tint, 0)
		}}
	}
	provider, key := item().Provider, card().Key
	return core.View{TestID: "usage-card-" + key, Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Padding: core.Symmetric(12, 0)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(28), Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
			theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 21},
			phone.Label(func() string { return item().Label }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			phone.Label(aside, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50)}), colors.Faint, 1),
		}},
		line(func() string { return strings.Join(card().Hosts, " · ") }, colors.Muted),
		core.Each(windows, func(m protocol.UsageMetric) string { return m.ID }, func(cx *core.Scope, metric func() protocol.UsageMetric, _ func() int) core.Node {
			id := metric().ID
			pace := func() state.UsagePace { return state.ComputeUsagePace(metric(), item().FetchedAt, now.Get()) }
			pct := func() float64 { return usageview.Share(metric(), now.Get()) }
			// What the pace leads to, then when the quota starts over.
			note := func() string {
				var out []string
				for _, s := range []string{usageview.PaceLabel(cx, pace(), now.Get()), prefsui.SettingsResets(cx, metric().ResetAt, now.Get())} {
					if s != "" {
						out = append(out, s)
					}
				}
				return strings.Join(out, " · ")
			}
			pinned := func() bool { return app.IsUsagePinned(provider, id) }
			body := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
					phone.Label(func() string { return usageview.MetricLabel(cx, metric()) }, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
					phone.Label(func() string { return usageview.ShareText(cx, metric(), now.Get()) }, phone.TypeBody.Merge(core.Style{FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}), colors.Text, 1),
				}},
				core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{prefsui.SettingsMeter(cx, pct)}},
				core.Show{When: func() bool { return note() != "" }, Then: func(*core.Scope) core.Node {
					return phone.Label(note, phone.TypeMeta, func() core.Color {
						if usageview.Tone(metric(), item().FetchedAt, now.Get()) == state.UsageToneDanger {
							return colors.Danger()
						}
						return colors.Faint()
					}, 2)
				}},
			}
			style := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 4}
			testID := "usage-window-" + key + "-" + id
			kept := func() core.Style { return usageview.KeptStyle(item()) }
			// The card on the settings page is about the active computer.
			if id == "" || !card().Here {
				return core.View{TestID: testID, Style: core.Style{Gap: 4, Padding: core.Symmetric(8, phone.Inset)}, StyleFunc: kept, Children: body}
			}
			// The mark chooses which windows the card on the settings page reads.
			name := func() string { return item().Label + " " + usageview.MetricLabel(cx, metric()) }
			return core.View{TestID: testID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: 4, Bottom: 8}}, Children: []core.Node{
				core.View{Style: style, StyleFunc: kept, Children: body},
				phone.IconButton{TestID: "usage-pin-" + provider + "-" + id, Icon: lucide.Pin, Size: 18, Tint: func() core.Color {
					if pinned() {
						return colors.AccentText()
					}
					return colors.Border()
				}, Label: func() string {
					if pinned() {
						return locales.PhSettingsUnpin(cx, name())
					}
					return locales.PhSettingsPin(cx, name())
				}, OnPress: func() { app.ToggleUsagePin(provider, id) }},
			}}
		}),
		line(extra, colors.Muted),
		line(func() string {
			if item().ErrorCode == protocol.UsageErrorNoCredentials && !state.UsageKept(item()) && app.Resources.Fleet.Shown() == state.UsageAllHosts && len(usageHosts(cx, app)) > 2 {
				return locales.PhUsageSignedOut(cx)
			}
			return usageview.FailureNote(cx, item(), now.Get())
		}, colors.Faint),
	}}
}

// settingsResources is what runs on the computer, by project, with the memory and CPU of each and the action that ends it.
func settingsResources(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	res := app.Resources
	// Load on open and again when the active host changes.
	cx.Effect(func() {
		_ = app.ServerInfo.Get()
		cx.Untrack(res.RefreshSnapshot)
	})
	groups := func() []state.ResourceGroup {
		snap := res.Snapshot.Get()
		if snap == nil {
			return nil
		}
		workspaces, projects := app.Workspaces.Get(), app.Projects.Get()
		if h, ok := app.RemoteHost(res.Fleet.Shown()); ok {
			workspaces, projects = h.Workspaces, h.Projects
		}
		return state.GroupResourceUsage(snap.Usage, workspaces, projects, res.Sort.Get())
	}
	return core.View{TestID: "usage-resources", Children: []core.Node{
		core.Show{When: func() bool { return res.Snapshot.Get() != nil }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string {
				if snap := res.Snapshot.Get(); snap != nil {
					return usageview.MachineSummary(cx, snap.Machine)
				}
				return ""
			}, phone.TypeBody.Merge(core.Style{Padding: core.Edges{Left: 2 * phone.Inset, Right: 2 * phone.Inset, Bottom: 10}}), colors.Muted, 0)
		}},
		core.View{Style: core.Style{Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{phone.Segments(cx, "usage-resources-sort-", []string{state.ResourceSortMemory, state.ResourceSortCPU, state.ResourceSortName}, func(v string) string {
			switch v {
			case state.ResourceSortCPU:
				return locales.ResourcesSortCPU(cx)
			case state.ResourceSortName:
				return locales.ResourcesSortName(cx)
			}
			return locales.ResourcesSortMemory(cx)
		}, func(v string) string { return v }, res.Sort.Get, func(v string) { res.Sort.Set(v) })}},
		core.Show{When: func() bool { return res.SnapshotErr.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "usage-resources-error", Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{phone.Label(res.SnapshotErr.Get, phone.TypeBody, colors.Danger, 0)}}
		}},
		core.Show{When: func() bool { return res.Snapshot.Get() != nil && len(res.Snapshot.Get().Usage) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "usage-resources-empty", Children: []core.Node{phone.EmptyList(cx, lucide.Cpu, func() string { return locales.ResourcesEmpty(cx) })}}
		}},
		core.Each(groups, func(g state.ResourceGroup) string { return "group-" + g.Key }, func(cx *core.Scope, group func() state.ResourceGroup, _ func() int) core.Node {
			title := func() string {
				switch g := group(); {
				case g.Key == "":
					return locales.ResourcesOther(cx)
				case g.Project != "" && g.Project != g.Title:
					return g.Project + " · " + g.Title
				default:
					return g.Title
				}
			}
			return core.View{TestID: "usage-resources-group-" + group().Key, Children: []core.Node{
				phone.CardTitle(cx, title),
				phone.Card(cx, "", core.Each(func() []protocol.ResourceUsage { return group().Usage }, func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.ID }, func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
					icon := func() *core.SVG {
						switch item().Kind {
						case protocol.ResourceKindTerminal:
							return lucide.SquareTerminal()
						case protocol.ResourceKindScript:
							return lucide.Play()
						}
						return lucide.Bot()
					}
					return core.View{TestID: "usage-resource-row-" + item().ID, Children: []core.Node{prefsui.SettingsLine{Icon: icon, Title: func() string { return item().Name }, Detail: func() string {
						return state.FormatBytes(item().MemoryBytes) + " · CPU " + usageview.FormatPercent(math.Round(item().CPUPercent)) + " · " + locales.ResourcesProcesses(cx, item().Processes)
					}, End: phone.TextAction(cx, "usage-resource-end-"+item().ID, func() string { return locales.ResourcesEnd(cx) }, func() { res.ConfirmEndOn(core.Untracked(cx, res.Fleet.Shown), item()) })}}}
				})),
			}}
		}),
	}}
}
