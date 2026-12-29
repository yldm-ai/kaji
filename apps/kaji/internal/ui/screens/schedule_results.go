package screens

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	uiworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scheduleResultsTab is Automations' Results tab: the runs of all schedules that wait for the user, and what came of the others, day by day.
func scheduleResultsTab(cx *core.Scope, app *state.AppState) (actions, body core.Node) {
	results := app.ScheduleResults
	// The host tells of every run that begins or ends.
	cx.Effect(func() {
		app.ScheduleRuntime.Get()
		cx.Untrack(results.Load)
	})
	view := results.View.Get
	sections := core.NewMemoFunc(cx, results.Sections, func(a, b []state.ScheduleResultDay) bool { return slices.EqualFunc(a, b, equalResultDay) })
	colors := ui.ColorsOf(cx)
	line := func(testID string, text func() string) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: testID, Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{theme.Textf(text, 12.5, ui.Regular, colors.Muted)}}
		}}
	}
	quiet := func() string {
		if n := view().Quiet; n > 0 {
			return locales.SchedulesResultsQuiet(cx, n)
		}
		return ""
	}
	return nil, core.View{
		TestID: "screen-results",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{core.Show{
			When: func() bool { v := view(); return v.Loaded && v.Error == "" && len(v.Days) == 0 },
			Then: func(cx *core.Scope) core.Node {
				return centeredEmpty(cx, "mill", func() string { return cmp.Or(quiet(), locales.SchedulesResultsEmpty(cx)) }, nil)
			},
			Else: func(cx *core.Scope) core.Node {
				return core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.View{
					Style:     core.Style{AlignItems: core.AlignCenter},
					StyleFunc: compactPadding(compactMemo(cx), core.All(24)),
					Children: []core.Node{core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
						Children: []core.Node{
							line("schedule-results-error", func() string { return view().Error }),
							core.EachFunc(sections.Get, func(d state.ScheduleResultDay) string { return d.Key }, equalResultDay,
								func(cx *core.Scope, day func() state.ScheduleResultDay, _ func() int) core.Node {
									return scheduleResultDay(cx, app, day)
								}),
							line("schedule-results-quiet", quiet),
						},
					}},
				}}}
			},
		}},
	}
}

func equalScheduleHookResultPtr(a, b *protocol.ScheduleHookResult) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalScheduleRunTriggerPtr(a, b *protocol.ScheduleRunTrigger) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Source == b.Source &&
		a.Event == b.Event &&
		a.Action == b.Action &&
		a.DeliveryID == b.DeliveryID &&
		a.Repository == b.Repository &&
		a.Number == b.Number &&
		a.Sender == b.Sender &&
		a.HeadSha == b.HeadSha &&
		a.URL == b.URL &&
		companydata.EqualTime(a.ReceivedAt, b.ReceivedAt) &&
		maps.Equal(a.Payload, b.Payload)
}

func equalScheduleRun(a, b protocol.ScheduleRun) bool {
	return a.ID == b.ID &&
		a.ScheduleID == b.ScheduleID &&
		a.SessionID == b.SessionID &&
		a.Status == b.Status &&
		a.Summary == b.Summary &&
		a.Error == b.Error &&
		companydata.EqualTime(a.StartedAt, b.StartedAt) &&
		EqualTimePtr(a.FinishedAt, b.FinishedAt) &&
		a.WorkspaceID == b.WorkspaceID &&
		a.Manual == b.Manual &&
		equalScheduleHookResultPtr(a.Hook, b.Hook) &&
		a.Silent == b.Silent &&
		a.Notified == b.Notified &&
		a.DeliveryError == b.DeliveryError &&
		equalScheduleRunTriggerPtr(a.Trigger, b.Trigger) &&
		a.Met == b.Met
}

func equalResultDay(a, b state.ScheduleResultDay) bool {
	return a.Key == b.Key && slices.EqualFunc(a.Runs, b.Runs, equalScheduleRun)
}

func scheduleResultDay(cx *core.Scope, app *state.AppState, day func() state.ScheduleResultDay) core.Node {
	name := func(id string) string {
		for _, sc := range app.Schedules.Get() {
			if sc.ID == id {
				return cmp.Or(sc.Name, id)
			}
		}
		return id
	}
	waiting := core.Untracked(cx, day).Key == state.ScheduleResultsWaiting
	return motion.FormSection{
		TitleFunc: func() string {
			if waiting {
				return locales.InboxNeedsYou(cx)
			}
			return uiworkspace.DayName(cx, app.Today(), day().Runs[0].StartedAt)
		},
		Children: []core.Node{motion.Near[protocol.ScheduleRun, string]{
			Items: func() []protocol.ScheduleRun { return day().Runs }, Key: func(r protocol.ScheduleRun) string { return r.ID }, Equal: equalScheduleRun, Height: 72, Lined: true,
			Row: func(cx *core.Scope, run func() protocol.ScheduleRun) core.Node {
				row := motion.FormRow{
					TestID:    "schedule-result-" + run().ID,
					TitleFunc: func() string { return name(run().ScheduleID) },
					DetailFunc: func() string {
						r := run()
						when := uiworkspace.MessageClock(r.StartedAt)
						if waiting {
							when = uiworkspace.MessageWhen(cx, app, r.StartedAt)
						}
						return strings.TrimSuffix(when+" · "+scheduleRunDetail(cx, r), " · ")
					},
					Control: scheduleRunBadgeNode(cx, run),
				}
				if waiting {
					row.Control = motion.Badge{TextFunc: func() string {
						if r := run(); r.Status != protocol.ScheduleRunRunning {
							text, _ := scheduleRunBadge(cx, r)
							return text
						}
						return locales.SchedulesRunWaiting(cx)
					}, VariantFunc: func() ui.BadgeVariant {
						if run().Status != protocol.ScheduleRunRunning {
							return ui.BadgeDanger
						}
						return ui.BadgeWarn
					}}
				}
				pressed := row
				pressed.OnPress = func() { app.ScheduleResults.Open(core.Untracked(cx, run)) }
				return core.Show{
					When: func() bool { return app.ScheduleResults.Opens(run()) },
					Then: func(*core.Scope) core.Node { return pressed },
					Else: func(*core.Scope) core.Node { return row },
				}
			},
		}},
	}
}
