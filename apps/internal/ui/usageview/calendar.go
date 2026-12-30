package usageview

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// historyWeek is one column of the calendar. The days outside the period have no dateKey.
type historyWeek [7]historyBar

// historyMonth is the part of the calendar's columns that one month's name stands over.
type historyMonth struct {
	Start time.Time
	Weeks int
}

// isHistoryYear reports whether v's days are too many for a bar each, so they show as a calendar.
func isHistoryYear(v *state.UsageHistoryView) bool {
	return v != nil && !v.Months && !v.Hourly && len(v.Starts) >= historyYear
}

// historyWeeks puts the days into weeks that begin on firstDay, 0 for Sunday.
func historyWeeks(bars []historyBar, firstDay int) []historyWeek {
	if len(bars) == 0 {
		return nil
	}
	weeks := make([]historyWeek, 0, len(bars)/7+2)
	offset := 7 - firstDay%7
	for i := range bars {
		b := &bars[i]
		row := (int(b.Start.Weekday()) + offset) % 7
		if i == 0 || row == 0 {
			weeks = append(weeks, historyWeek{})
		}
		weeks[len(weeks)-1][row] = *b
	}
	return weeks
}

// first is the first day of the week that is in the period.
func (w historyWeek) first() historyBar {
	for _, b := range w {
		if b.dateKey != "" {
			return b
		}
	}
	return historyBar{}
}

// key names the days of w and where they stand, so a week that gains a day is drawn anew.
func (w historyWeek) key() (key [7]string) {
	for i, b := range w {
		key[i] = b.dateKey
	}
	return key
}

// historyMonths counts the weeks that begin in each month.
func historyMonths(weeks []historyWeek) []historyMonth {
	if len(weeks) == 0 {
		return nil
	}
	months := make([]historyMonth, 0, min(len(weeks), 14))
	for i := range weeks {
		at := weeks[i].first().Start
		if n := len(months); n == 0 || months[n-1].Start.Month() != at.Month() {
			months = append(months, historyMonth{Start: at})
		}
		months[len(months)-1].Weeks++
	}
	return months
}

func equalHistoryWeek(a, b historyWeek) bool {
	for i := range a {
		if !equalHistoryBar(a[i], b[i]) {
			return false
		}
	}
	return true
}

func equalHistoryWeeks(a, b []historyWeek) bool {
	return slices.EqualFunc(a, b, equalHistoryWeek)
}

func equalHistoryMonth(a, b historyMonth) bool {
	return a.Weeks == b.Weeks && (a.Start == b.Start || a.Start.Equal(b.Start))
}

func equalHistoryMonths(a, b []historyMonth) bool {
	return slices.EqualFunc(a, b, equalHistoryMonth)
}

// historyLevel is how strongly a day is coloured, from 0 for a day without a turn to 4.
func historyLevel(b historyBar) int {
	if b.Turns == 0 {
		return 0
	}
	return 1 + min(int(b.Share*4), 3)
}

// historyLevelAlpha is the strength of the colour of each level above 0.
var historyLevelAlpha = [...]float32{1: .3, 2: .5, 3: .75, 4: 1}

// historyCalendar shows a year: a column for each week and a square for each day, stronger the more the day used.
func historyCalendar(cx *core.Scope, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	weeks := core.NewMemoFunc(cx, func() []historyWeek {
		return historyWeeks(historyBarsWithMetric(h.FilteredView(), h.Metric.Get()), i18n.Regional(cx).FirstDayOfWeek)
	}, equalHistoryWeeks)
	months := core.NewMemoFunc(cx, func() []historyMonth { return historyMonths(weeks.Get()) }, equalHistoryMonths)
	column := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}
	return core.View{TestID: "usage-history-calendar", Style: core.Style{Gap: 6}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			core.EachFunc(months.Get, func(m historyMonth) int64 { return m.Start.Unix() }, equalHistoryMonth, func(cx *core.Scope, month func() historyMonth, _ func() int) core.Node {
				return core.View{
					Style:     core.Style{FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style { return core.Style{FlexGrow: float32(month().Weeks)} },
					Children: []core.Node{core.Text{
						ContentFunc: func() string {
							// The name needs the room of three weeks.
							if month().Weeks < 3 {
								return ""
							}
							return historyDate(cx, month().Start, "MMM")
						},
						MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted),
					}},
				}
			}),
		}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 2}, Children: []core.Node{
			core.EachFunc(weeks.Get, historyWeek.key, equalHistoryWeek, func(cx *core.Scope, week func() historyWeek, _ func() int) core.Node {
				days := make([]core.Node, len(historyWeek{}))
				for i := range days {
					day := func() historyBar { return week()[i] }
					id := core.Untracked(cx, day).dateKey
					if id == "" {
						days[i] = core.View{Style: core.Style{Height: core.Pt(historyDayHeight)}}
						continue
					}
					say := func() string { return historyBarText(cx, day()) }
					days[i] = ui.Tooltip{TestID: "usage-history-tip-" + id, TextFunc: say, Trigger: core.View{
						TestID: "usage-history-day-" + id, Role: core.RoleImage, LabelFunc: say,
						Style: core.Style{Height: core.Pt(historyDayHeight), CornerRadius: 2},
						StyleFunc: func() core.Style {
							level := historyLevel(day())
							if level == 0 {
								return core.Style{Background: colors.Inset()}
							}
							return core.Style{Background: colors.Accent().WithAlpha(historyLevelAlpha[level])}
						},
					}}
				}
				return core.View{Style: column, Children: days}
			}),
		}},
	}}
}

// historyDayHeight is the height of a day in the calendar.
const historyDayHeight = 12
