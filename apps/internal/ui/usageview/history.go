package usageview

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	historyChartHeight = 132
	historyColumnWidth = 76
	// historySpendWidth holds an amount and the words that it leaves something out.
	historySpendWidth = 124
)

// HistoryPeriods are the lengths of the period to choose from.
var HistoryPeriods = []int{state.UsageLast24Hours, 7, 30, 90, historyYear, state.UsageAllTime}

// historyYear is the period that shows as a calendar.
const historyYear = 365

// HistoryPeriodLabel names the period of n of HistoryPeriods.
func HistoryPeriodLabel(cx *core.Scope, n int) string {
	switch n {
	case state.UsageLast24Hours:
		return "24h"
	case historyYear:
		return locales.UsageHistoryYear(cx)
	case state.UsageAllTime:
		return locales.UsageHistoryAll(cx)
	}
	return locales.UsageHistoryDays(cx, n)
}

// HistoryTotal reads the history now and again when the host changes, and returns what all filtered turns used.
func HistoryTotal(cx *core.Scope, app *state.AppState) *core.Memo[protocol.UsageTotal] {
	h := app.Resources.History
	cx.Effect(func() {
		if app.Client() != nil {
			cx.Untrack(h.Refresh)
		}
	})
	return core.NewMemo(cx, func() protocol.UsageTotal {
		var t protocol.UsageTotal
		if v := h.FilteredView(); v != nil {
			rows := v.History.Rows
			for i := range rows {
				addHistoryRow(&t, &rows[i])
			}
		}
		return t
	})
}

// History is the History tab: what the turns of the chosen period used, with time, provider, model, and workdir filters and token/cost switching.
func History(cx *core.Scope, app *state.AppState) core.Node {
	h, colors := app.Resources.History, ui.ColorsOf(cx)
	total := HistoryTotal(cx, app)
	providers := core.NewMemoFunc(cx, h.Providers, slices.Equal[[]string])
	models := core.NewMemoFunc(cx, h.Models, slices.Equal[[]string])
	workdirs := core.NewMemoFunc(cx, h.Workdirs, slices.Equal[[]string])
	fromDraft := core.NewSignal(cx, h.FromDate.GetUntracked())
	toDraft := core.NewSignal(cx, h.ToDate.GetUntracked())
	applyCustomRange := func() {
		from, to := strings.TrimSpace(fromDraft.GetUntracked()), strings.TrimSpace(toDraft.GetUntracked())
		if from == "" && to == "" {
			return
		}
		h.SetCustomRange(from, to)
	}
	return core.View{
		TestID: "usage-history",
		Style:  core.Style{Gap: 16},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					motion.Tabs[int]{
						TestID: "usage-history-days",
						Size:   ui.SizeSmall,
						OptionsFunc: func() []ui.Option[int] {
							opts := make([]ui.Option[int], len(HistoryPeriods))
							for i, n := range HistoryPeriods {
								opts[i] = ui.Option[int]{Value: n, Label: HistoryPeriodLabel(cx, n), TestID: "usage-history-days-" + strconv.Itoa(n)}
							}
							return opts
						},
						Value:    h.Days.Get,
						OnChange: h.SetDays,
					},
					motion.Tabs[string]{
						TestID: "usage-history-metric",
						Size:   ui.SizeSmall,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: state.UsageMetricTokens, Label: locales.UsageHistoryTokens(cx), TestID: "usage-history-metric-tokens"},
								{Value: state.UsageMetricCost, Label: locales.PhThreadCost(cx), TestID: "usage-history-metric-cost"},
							}
						},
						Value:    h.Metric.Get,
						OnChange: h.Metric.Set,
					},
				},
			},
			// Composable filters: provider, model, workdir, and custom date range (all options dynamically derived from loaded rows).
			core.View{
				TestID: "usage-history-filters",
				Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(providers.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{
								TestID:    "usage-filter-provider",
								LabelFunc: func() string { return locales.SchedulesProvider(cx) },
								Style:     core.Style{MinWidth: core.Pt(132)},
								Value:     h.Provider.Get,
								OnChange:  h.SetProvider,
								OptionsFunc: func() []ui.Option[string] {
									ps := providers.Get()
									opts := make([]ui.Option[string], 0, len(ps)+1)
									opts = append(opts, ui.Option[string]{Value: "", Label: locales.SchedulesProvider(cx) + ": " + locales.PullsFilterAll(cx)})
									for _, p := range ps {
										opts = append(opts, ui.Option[string]{Value: p, Label: p})
									}
									return opts
								},
							}
						},
					},
					core.Show{
						When: func() bool { return len(models.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{
								TestID:     "usage-filter-model",
								LabelFunc:  func() string { return locales.SchedulesModel(cx) },
								Searchable: true,
								Style:      core.Style{MinWidth: core.Pt(156)},
								Value:      h.Model.Get,
								OnChange:   h.Model.Set,
								OptionsFunc: func() []ui.Option[string] {
									ms := models.Get()
									opts := make([]ui.Option[string], 0, len(ms)+1)
									opts = append(opts, ui.Option[string]{Value: "", Label: locales.SchedulesModel(cx) + ": " + locales.PullsFilterAll(cx)})
									for _, k := range ms {
										p, m, _ := strings.Cut(k, "\x00")
										label := cmp.Or(m, locales.UsageHistoryDefaultModel(cx))
										if h.Provider.Get() == "" && p != "" {
											label = p + " / " + label
										}
										opts = append(opts, ui.Option[string]{Value: k, Label: label})
									}
									return opts
								},
							}
						},
					},
					core.Show{
						When: func() bool { return len(workdirs.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{
								TestID:     "usage-filter-workdir",
								LabelFunc:  func() string { return locales.ShellTabFolder(cx) },
								Searchable: true,
								Style:      core.Style{MinWidth: core.Pt(156)},
								Value:      h.Workdir.Get,
								OnChange:   h.Workdir.Set,
								OptionsFunc: func() []ui.Option[string] {
									ws := workdirs.Get()
									opts := make([]ui.Option[string], 0, len(ws)+1)
									opts = append(opts, ui.Option[string]{Value: "", Label: locales.ShellTabFolder(cx) + ": " + locales.PullsFilterAll(cx)})
									for _, w := range ws {
										opts = append(opts, ui.Option[string]{Value: w, Label: compactWorkdir(w)})
									}
									return opts
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(110)},
								Children: []core.Node{
									motion.Input{
										TestID:      "usage-filter-from",
										Value:       fromDraft.Get,
										OnChange:    fromDraft.Set,
										OnSubmit:    func(string) { applyCustomRange() },
										Placeholder: "YYYY-MM-DD",
									},
								},
							},
							theme.Textf(func() string { return "–" }, 12, ui.Regular, colors.Muted),
							core.View{
								Style: core.Style{Width: core.Pt(110)},
								Children: []core.Node{
									motion.Input{
										TestID:      "usage-filter-to",
										Value:       toDraft.Get,
										OnChange:    toDraft.Set,
										OnSubmit:    func(string) { applyCustomRange() },
										Placeholder: "YYYY-MM-DD",
									},
								},
							},
							core.Show{
								When: func() bool {
									return strings.TrimSpace(fromDraft.Get()) != "" || strings.TrimSpace(toDraft.Get()) != ""
								},
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:  "usage-filter-range-apply",
										Text:    "→",
										Variant: ui.ButtonOutline,
										Size:    ui.SizeSmall,
										OnPress: applyCustomRange,
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool { return h.HasFilters() || h.Days.Get() == state.UsageCustomRange },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:   "usage-filter-clear",
								TextFunc: func() string { return locales.RemoteDeviceLogcatClear(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									h.ClearFilters()
									fromDraft.Set("")
									toDraft.Set("")
									if h.Days.GetUntracked() == state.UsageCustomRange {
										h.SetDays(30)
									}
								},
							}
						},
					},
				},
			},
			core.Show{When: func() bool { return len(h.Unread.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "usage-unread", Children: []core.Node{theme.Textf(func() string {
					return locales.PhUsageUnread(cx, i18n.FormatList(i18n.Language(cx), h.Unread.Get(), i18n.Conjunction, i18n.LongWidth))
				}, 12.5, ui.Regular, colors.Muted)}}
			}},
			core.Show{When: func() bool { return HistoryNote(cx, h) != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "usage-history-note", Children: []core.Node{theme.Textf(func() string { return HistoryNote(cx, h) }, 12.5, ui.Regular, colors.Muted)}}
			}},
			core.Show{When: func() bool { return total.Get().Turns > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 20}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 28}, Children: []core.Node{
						historyFigure("tokens", colors, func() string { return locales.UsageHistoryTokens(cx) }, func() string { return CompactTokens(total.Get().Tokens()) }),
						historyFigure("cached", colors, func() string { return locales.UsageHistoryCached(cx) }, func() string { return CompactTokens(total.Get().CachedInputTokens) }),
						historyFigure("spend", colors, func() string { return locales.UsageHistorySpend(cx) }, func() string { return HistoryCost(cx, total.Get()) }),
						historyFigure("turns", colors, func() string { return locales.UsageHistoryTurns(cx) }, func() string { return i18n.FormatInteger(i18n.Language(cx), float64(total.Get().Turns)) }),
					}},
					HistoryDays(cx, h),
					historyTable(cx, app, h),
				}}
			}},
		},
	}
}

func compactWorkdir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	at := dir
	if protocol.IsWindowsPath(dir) {
		at = strings.ReplaceAll(dir, `\`, "/")
	}
	base := path.Base(at)
	parent := path.Base(path.Dir(at))
	if parent != "" && parent != "." && parent != "/" && parent != base {
		return parent + "/" + base
	}
	return dir
}

// HistoryNote says why the tab shows no figures, or that they do not reach back over the whole period.
func HistoryNote(cx *core.Scope, h *state.UsageHistoryState) string {
	if h.NeedsUpdate.Get() {
		return locales.UsageHistoryNeedsUpdate(cx)
	}
	if err := h.Err.Get(); err != "" {
		return err
	}
	v := h.FilteredView()
	switch {
	case v == nil:
		return ""
	case len(v.History.Rows) == 0:
		return locales.UsageHistoryEmpty(cx)
	case len(v.Starts) > 0 && v.History.Since != nil && v.History.Since.After(v.Starts[0]):
		since := v.History.Since.Local()
		if v.Months && since.Year() != v.Starts[len(v.Starts)-1].Year() {
			return locales.UsageHistorySince(cx, historyDate(cx, since, "yMMMd"))
		}
		return locales.UsageHistorySince(cx, historyDay(cx, since))
	}
	return ""
}

// HistoryDays shows how much was used when: a bar for each hour, day or month, or a calendar of a year.
func HistoryDays(cx *core.Scope, h *state.UsageHistoryState) core.Node {
	return core.Show{
		When: func() bool { return isHistoryYear(h.FilteredView()) },
		Then: func(cx *core.Scope) core.Node { return historyCalendar(cx, h) },
		Else: func(cx *core.Scope) core.Node { return historyChart(cx, h) },
	}
}

func historyFigure(id string, colors ui.Colors, label, value func() string) core.Node {
	return core.View{TestID: "usage-history-" + id, Style: core.Style{Gap: 2}, Children: []core.Node{
		theme.Textf(label, 11.5, ui.Regular, colors.Muted),
		theme.Textf(value, 20, ui.Semibold, colors.Text),
	}}
}

// historyBar is one hour, day, or month of the chart.
type historyBar struct {
	Start   time.Time
	dateKey string
	protocol.UsageTotal
	// Month says that the bar stands for the month that begins at Start.
	Month bool
	// Hourly says that the bar stands for the hour that begins at Start.
	Hourly bool
	// Share is the bar's part of the highest one (by tokens or cost depending on active metric).
	Share float32
}

func addHistoryRow(t *protocol.UsageTotal, r *protocol.UsageHistoryRow) {
	t.Turns += r.Turns
	t.InputTokens += r.InputTokens
	t.CachedInputTokens += r.CachedInputTokens
	t.OutputTokens += r.OutputTokens
	t.CostUSD += r.CostUSD
	t.CostUnknown = t.CostUnknown || r.CostUnknown
}

// historyBars sums the view's rows per period using token scaling.
func historyBars(v *state.UsageHistoryView) []historyBar {
	return historyBarsWithMetric(v, state.UsageMetricTokens)
}

// historyBarsWithMetric sums the view's rows per period, scaling Share by tokens or cost.
func historyBarsWithMetric(v *state.UsageHistoryView, metric string) []historyBar {
	if v == nil {
		return nil
	}
	n := len(v.Starts)
	bars := make([]historyBar, n)
	if n == 0 {
		return bars
	}

	var stackUnix [96]int64
	var startsUnix []int64
	if n <= len(stackUnix) {
		startsUnix = stackUnix[:n]
	} else {
		startsUnix = make([]int64, n)
	}
	dateFmt := time.DateOnly
	keyUnit := 10
	if v.Hourly {
		dateFmt = "2006-01-02T15"
		keyUnit = 13
	}
	var stackDates [96 * 13]byte
	var dateBuf []byte
	if n <= 96 {
		dateBuf = stackDates[:0]
	} else {
		dateBuf = make([]byte, 0, n*keyUnit)
	}
	var stackOffsets [96 + 1]int
	var dateOff []int
	if n <= 96 {
		dateOff = stackOffsets[:n+1]
	} else {
		dateOff = make([]int, n+1)
	}
	sorted := true
	for i, at := range v.Starts {
		u := at.Unix()
		startsUnix[i] = u
		bars[i].Start, bars[i].Month, bars[i].Hourly = at, v.Months, v.Hourly
		dateOff[i] = len(dateBuf)
		dateBuf = at.AppendFormat(dateBuf, dateFmt)
		if i > 0 && u <= startsUnix[i-1] {
			sorted = false
		}
	}
	dateOff[n] = len(dateBuf)
	allDates := string(dateBuf)
	for i := range bars {
		bars[i].dateKey = allDates[dateOff[i]:dateOff[i+1]]
	}

	rows := v.History.Rows
	var top int64
	var topCost float64
	stepSec := int64(86400)
	if v.Hourly {
		stepSec = 3600
	}
	if sorted {
		firstUnix, lastDayUnix := startsUnix[0], startsUnix[n-1]
		lastUnix := int64(0)
		lastIdx := -1
		for ri := range rows {
			r := &rows[ri]
			u := r.Start.Unix()
			if u < firstUnix || u > lastDayUnix {
				continue
			}
			idx := -1
			if lastIdx >= 0 {
				if u == lastUnix {
					idx = lastIdx
				} else if lastIdx+1 < n && startsUnix[lastIdx+1] == u {
					idx = lastIdx + 1
				} else if lastIdx > 0 && startsUnix[lastIdx-1] == u {
					idx = lastIdx - 1
				}
			}
			if idx < 0 {
				est := int((u - firstUnix) / stepSec)
				if est >= 0 && est < n && startsUnix[est] == u {
					idx = est
				} else if est+1 >= 0 && est+1 < n && startsUnix[est+1] == u {
					idx = est + 1
				} else if est-1 >= 0 && est-1 < n && startsUnix[est-1] == u {
					idx = est - 1
				} else {
					lo, hi := 0, n
					for lo < hi {
						mid := int(uint(lo+hi) >> 1)
						if startsUnix[mid] < u {
							lo = mid + 1
						} else {
							hi = mid
						}
					}
					if lo < n && startsUnix[lo] == u {
						idx = lo
					}
				}
			}
			if idx >= 0 {
				lastUnix, lastIdx = u, idx
				addHistoryRow(&bars[idx].UsageTotal, r)
				if tok := bars[idx].InputTokens + bars[idx].OutputTokens; tok > top {
					top = tok
				}
				if bars[idx].CostUSD > topCost {
					topCost = bars[idx].CostUSD
				}
			}
		}
	} else {
		index := make(map[int64]int, n)
		for i, u := range startsUnix {
			index[u] = i
		}
		for ri := range rows {
			r := &rows[ri]
			if i, ok := index[r.Start.Unix()]; ok {
				addHistoryRow(&bars[i].UsageTotal, r)
				if tok := bars[i].InputTokens + bars[i].OutputTokens; tok > top {
					top = tok
				}
				if bars[i].CostUSD > topCost {
					topCost = bars[i].CostUSD
				}
			}
		}
	}
	if metric == state.UsageMetricCost {
		if topCost > 0 {
			invCost := 1.0 / topCost
			for i := range bars {
				bars[i].Share = float32(bars[i].CostUSD * invCost)
			}
		}
		return bars
	}
	invTop := float32(1) / float32(max(top, 1))
	for i := range bars {
		bars[i].Share = float32(bars[i].InputTokens+bars[i].OutputTokens) * invTop
	}
	return bars
}

func equalHistoryBar(a, b historyBar) bool {
	return a.dateKey == b.dateKey &&
		a.UsageTotal == b.UsageTotal &&
		a.Month == b.Month &&
		a.Hourly == b.Hourly &&
		a.Share == b.Share &&
		(a.Start == b.Start || a.Start.Equal(b.Start))
}

func equalHistoryBars(a, b []historyBar) bool {
	return slices.EqualFunc(a, b, equalHistoryBar)
}

func historyChart(cx *core.Scope, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	bars := core.NewMemoFunc(cx, func() []historyBar {
		return historyBarsWithMetric(h.FilteredView(), h.Metric.Get())
	}, equalHistoryBars)
	top := func() string {
		if h.Metric.Get() == state.UsageMetricCost {
			var maxCost float64
			for _, b := range bars.Get() {
				if b.CostUSD > maxCost {
					maxCost = b.CostUSD
				}
			}
			return Spend(maxCost)
		}
		var n int64
		for _, b := range bars.Get() {
			if tok := b.Tokens(); tok > n {
				n = tok
			}
		}
		return CompactTokens(n)
	}
	edge := func(last bool) func() string {
		return func() string {
			b := bars.Get()
			if len(b) == 0 {
				return ""
			}
			if last {
				return b[len(b)-1].when(cx)
			}
			return b[0].when(cx)
		}
	}
	return core.View{TestID: "usage-history-chart", Style: core.Style{Gap: 6}, Children: []core.Node{
		theme.Textf(top, 11, ui.Regular, colors.Muted),
		core.View{
			Style: core.Style{Direction: core.Row, Height: core.Pt(historyChartHeight), Borders: core.Edges{Top: 1, Bottom: 1}},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Top: colors.Line(), Bottom: colors.Border()}}
			},
			Children: []core.Node{
				core.EachFunc(bars.Get, func(b historyBar) string { return b.dateKey }, equalHistoryBar, func(cx *core.Scope, bar func() historyBar, _ func() int) core.Node {
					id := bar().dateKey
					say := func() string { return historyBarText(cx, bar()) }
					return ui.Tooltip{TestID: "usage-history-tip-" + id, TextFunc: say, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Trigger: core.View{
						TestID: "usage-history-day-" + id, Role: core.RoleImage, LabelFunc: say,
						Style:     core.Style{Height: core.Pct(100), JustifyContent: core.JustifyEnd, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 1)},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Inset()}} },
						Children: []core.Node{core.View{
							Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(28)},
							StyleFunc: func() core.Style {
								b := bar()
								height := b.Share * (historyChartHeight - 10)
								if b.Turns > 0 && (h.Metric.Get() != state.UsageMetricCost || b.CostUSD > 0) {
									height = max(height, 2)
								}
								radius := min(core.Points(height), 3)
								return core.Style{Height: core.Pt(core.Points(height)), Background: colors.Accent(), CornerRadii: core.Corners{TopLeft: radius, TopRight: radius}}
							},
						}},
					}}
				}),
			},
		},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
			theme.Textf(edge(false), 11, ui.Regular, colors.Muted),
			theme.Textf(edge(true), 11, ui.Regular, colors.Muted),
		}},
	}}
}

// when names the hour, day or month of b.
func (b historyBar) when(cx *core.Scope) string {
	if b.Hourly {
		return b.Start.Local().Format("15:04")
	}
	if b.Month {
		return historyDate(cx, b.Start, "yMMM")
	}
	return historyDay(cx, b.Start)
}

// historyBarText is what a bar says to the pointer and to a screen reader.
func historyBarText(cx *core.Scope, b historyBar) string {
	var out strings.Builder
	out.Grow(48)
	out.WriteString(b.when(cx))
	out.WriteString(" · ")
	out.WriteString(CompactTokens(b.Tokens()))
	out.WriteByte(' ')
	out.WriteString(locales.UsageHistoryTokens(cx))
	if b.CostUSD > 0 {
		out.WriteString(" · ")
		out.WriteString(HistoryCost(cx, b.UsageTotal))
	} else if b.CostUnknown {
		out.WriteString(" · ")
		out.WriteString(locales.UsageHistorySpendUnknown(cx))
	}
	return out.String()
}

type historyModelPair struct {
	provider string
	model    string
}

// historyTotals aggregates v's rows by by and sorts them by descending tokens then cost.
func historyTotals(v *state.UsageHistoryView, by string) []protocol.UsageTotal {
	return historyTotalsWithMetric(v, by, state.UsageMetricTokens)
}

// historyTotalsWithMetric aggregates v's rows by model, provider, project, workdir, or server, sorting by tokens or cost.
func historyTotalsWithMetric(v *state.UsageHistoryView, by, metric string) []protocol.UsageTotal {
	if v == nil {
		return nil
	}
	rows := v.History.Rows
	if len(rows) == 0 {
		return []protocol.UsageTotal{}
	}
	var totals []protocol.UsageTotal
	switch by {
	case state.UsageByProject:
		totals = groupUsageRowsByString(rows, historyProjectKey)
	case state.UsageByProvider:
		totals = groupUsageRowsByString(rows, func(r protocol.UsageHistoryRow) string { return r.Provider })
	case state.UsageByWorkdir:
		totals = groupUsageRowsByString(rows, func(r protocol.UsageHistoryRow) string { return r.Workdir })
	case state.UsageByServer:
		totals = groupUsageRowsByString(rows, func(r protocol.UsageHistoryRow) string { return cmp.Or(r.ServerName, r.ServerID) })
	default:
		capHint := min(len(rows), 24)
		totals = make([]protocol.UsageTotal, 0, capHint)
		index := make(map[historyModelPair]int, capHint)
		var pairBuf [32]historyModelPair
		pairs := pairBuf[:0]
		keyBytes := 0
		for ri := range rows {
			r := &rows[ri]
			pair := historyModelPair{provider: r.Provider, model: r.Model}
			idx, ok := index[pair]
			if !ok {
				idx = len(totals)
				index[pair] = idx
				totals = append(totals, protocol.UsageTotal{})
				pairs = append(pairs, pair)
				keyBytes += len(pair.provider) + 1 + len(pair.model)
			}
			addHistoryRow(&totals[idx], r)
		}
		var kb strings.Builder
		kb.Grow(keyBytes)
		var offBuf [33]int
		offs := offBuf[:0]
		if len(pairs)+1 > len(offBuf) {
			offs = make([]int, 0, len(pairs)+1)
		}
		for i := range pairs {
			offs = append(offs, kb.Len())
			kb.WriteString(pairs[i].provider)
			kb.WriteByte(0)
			kb.WriteString(pairs[i].model)
		}
		offs = append(offs, kb.Len())
		allKeys := kb.String()
		for i := range totals {
			totals[i].Key = allKeys[offs[i]:offs[i+1]]
		}
	}
	if metric == state.UsageMetricCost {
		protocol.SortUsageTotalsByCost(totals)
	} else {
		protocol.SortUsageTotals(totals)
	}
	return totals
}

func groupUsageRowsByString(rows []protocol.UsageHistoryRow, keyFn func(protocol.UsageHistoryRow) string) []protocol.UsageTotal {
	totals := make([]protocol.UsageTotal, 0, min(len(rows), 8))
	var index map[string]int
	for ri := range rows {
		r := &rows[ri]
		k := keyFn(*r)
		idx := -1
		if index == nil {
			for j := range totals {
				if totals[j].Key == k {
					idx = j
					break
				}
			}
			if idx < 0 {
				if len(totals) >= 8 {
					index = make(map[string]int, 16)
					for j := range totals {
						index[totals[j].Key] = j
					}
					idx = len(totals)
					index[k] = idx
					totals = append(totals, protocol.UsageTotal{Key: k})
				} else {
					idx = len(totals)
					totals = append(totals, protocol.UsageTotal{Key: k})
				}
			}
		} else {
			var ok bool
			idx, ok = index[k]
			if !ok {
				idx = len(totals)
				index[k] = idx
				totals = append(totals, protocol.UsageTotal{Key: k})
			}
		}
		addHistoryRow(&totals[idx], r)
	}
	return totals
}

// HistoryRows are the grouped rows of the period, sorted by active metric (tracked).
func HistoryRows(cx *core.Scope, h *state.UsageHistoryState) *core.Memo[[]protocol.UsageTotal] {
	return core.NewMemoFunc(cx, func() []protocol.UsageTotal {
		return historyTotalsWithMetric(h.FilteredView(), h.By.Get(), h.Metric.Get())
	}, slices.Equal[[]protocol.UsageTotal])
}

// HistoryRowName is what the row of key stands for. provider is empty for non-model keys.
func HistoryRowName(cx *core.Scope, key string) (provider string, name func() string) {
	first, second, model := strings.Cut(key, "\x00")
	if model {
		return first, func() string { return cmp.Or(second, locales.UsageHistoryDefaultModel(cx)) }
	}
	return "", func() string { return cmp.Or(first, locales.UsageHistoryNoProject(cx)) }
}

// HistoryRowNameFor formats a breakdown row label for the active grouping by.
func HistoryRowNameFor(cx *core.Scope, by, key string) (provider string, name func() string) {
	switch by {
	case state.UsageByProvider:
		return key, func() string { return cmp.Or(key, "–") }
	case state.UsageByWorkdir:
		return "", func() string { return cmp.Or(compactWorkdir(key), "–") }
	case state.UsageByServer:
		return "", func() string { return cmp.Or(key, "–") }
	default:
		return HistoryRowName(cx, key)
	}
}

func historyTable(cx *core.Scope, app *state.AppState, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	rows := HistoryRows(cx, h)
	column := func(width core.Points, value func() string, color func() core.Color) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(width), AlignItems: core.AlignEnd, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Textf(value, 12.5, ui.Regular, color)}}
	}
	number := func(value func() string, color func() core.Color) core.Node {
		return column(historyColumnWidth, value, color)
	}
	return core.View{TestID: "usage-history-table", Style: core.Style{Gap: 2}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Bottom: 6}}, Children: []core.Node{
			motion.Tabs[string]{
				TestID: "usage-history-by",
				Size:   ui.SizeSmall,
				OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{
						{Value: state.UsageByModel, Label: locales.UsageHistoryModels(cx), TestID: "usage-history-by-model"},
						{Value: state.UsageByProvider, Label: locales.SettingsProviders(cx), TestID: "usage-history-by-provider"},
						{Value: state.UsageByProject, Label: locales.UsageHistoryProjects(cx), TestID: "usage-history-by-project"},
						{Value: state.UsageByWorkdir, Label: locales.ShellTabFolder(cx), TestID: "usage-history-by-workdir"},
					}
					if h.HasMultipleServers() || h.By.Get() == state.UsageByServer {
						opts = append(opts, ui.Option[string]{Value: state.UsageByServer, Label: locales.SettingsHosts(cx), TestID: "usage-history-by-server"})
					}
					return opts
				},
				Value:    h.By.Get,
				OnChange: h.By.Set,
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			number(func() string { return locales.UsageHistoryTokens(cx) }, colors.Muted),
			number(func() string { return locales.UsageHistoryOutput(cx) }, colors.Muted),
			column(historySpendWidth, func() string { return locales.UsageHistorySpend(cx) }, colors.Muted),
			number(func() string { return locales.UsageHistoryTurns(cx) }, colors.Muted),
		}},
		core.Each(rows.Get, func(t protocol.UsageTotal) string { return h.By.Get() + "\x1f" + t.Key }, func(cx *core.Scope, row func() protocol.UsageTotal, _ func() int) core.Node {
			by := core.Untracked(cx, h.By.Get)
			provider, name := HistoryRowNameFor(cx, by, row().Key)
			mark := core.Node(nil)
			if provider != "" {
				mark = theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 14}
			}
			return core.View{
				TestID:    "usage-history-row",
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(32), Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
						mark,
						core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
					}},
					number(func() string { return CompactTokens(row().Tokens()) }, colors.Text),
					number(func() string { return CompactTokens(row().OutputTokens) }, colors.Text),
					column(historySpendWidth, func() string { return HistoryCost(cx, row()) }, colors.Text),
					number(func() string { return i18n.FormatInteger(i18n.Language(cx), float64(row().Turns)) }, colors.Text),
				},
			}
		}),
	}}
}

// historyModelKey and historyProjectKey name the rows of the table; only a model's key holds the separator, after its provider.
func historyModelKey(r protocol.UsageHistoryRow) string   { return r.Provider + "\x00" + r.Model }
func historyProjectKey(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID) }

func historyDay(cx *core.Scope, at time.Time) string { return historyDate(cx, at, "MMMd") }

func historyDate(cx *core.Scope, at time.Time, skeleton string) string {
	return i18n.FormatDate(i18n.Language(cx), at, i18n.DateOptions{Skeleton: skeleton})
}

// Spend writes a cost in cents, and a dash for agents that report none.
func Spend(usd float64) string {
	if usd == 0 {
		return "–"
	}
	if usd < .005 {
		return "<$0.01"
	}
	var buf [32]byte
	buf[0] = '$'
	b := strconv.AppendFloat(buf[:1], usd, 'f', 2, 64)
	return string(b)
}

// Cost writes what the turns of a session cost, and says so when the cost of some is not known.
func Cost(cx *core.Scope, u protocol.SessionUsage) string {
	switch {
	case !u.CostUnknown:
		return Spend(u.TotalCostUSD)
	case u.TotalCostUSD == 0:
		return locales.CostNotKnown(cx)
	}
	return locales.CostAtLeast(cx, Spend(u.TotalCostUSD))
}

// HistoryCost writes what the turns of t cost, and says so when the cost of some is not known.
func HistoryCost(cx *core.Scope, t protocol.UsageTotal) string {
	return Cost(cx, protocol.SessionUsage{TotalCostUSD: t.CostUSD, CostUnknown: t.CostUnknown})
}

// ShortCost is HistoryCost for a narrow place, with a plus sign for the words that some cost is not known.
func ShortCost(cx *core.Scope, t protocol.UsageTotal) string {
	if t.CostUnknown && t.CostUSD != 0 {
		return Spend(t.CostUSD) + "+"
	}
	return HistoryCost(cx, t)
}

// CompactTokens writes a token count in three digits or so: 940, 12.4k, 3.1M.
func CompactTokens(n int64) string {
	var (
		v      float64
		suffix byte
	)
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 999_500:
		v, suffix = float64(n)/1e3, 'k'
	case n < 999_500_000:
		v, suffix = float64(n)/1e6, 'M'
	default:
		v, suffix = float64(n)/1e9, 'B'
	}
	prec := 1
	if v >= 99.95 {
		prec = 0
	}
	var buf [24]byte
	b := strconv.AppendFloat(buf[:0], v, 'f', prec, 64)
	b = append(b, suffix)
	return string(b)
}
