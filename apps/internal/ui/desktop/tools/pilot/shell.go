package pilot

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

const pageSize = 6

type History struct {
	query  *core.Signal[string]
	filter *core.Signal[state.SessionCategory]
	limit  *core.Signal[int]
}

func New(cx *core.Scope) *History {
	h := &History{query: core.NewSignal(cx, ""), filter: core.NewSignal(cx, state.SessionsAll), limit: core.NewSignal(cx, pageSize)}
	cx.Effect(func() {
		_ = h.query.Get()
		_ = h.filter.Get()
		h.limit.Set(pageSize)
	})
	return h
}

func history(all []state.SessionEntry, filter state.SessionCategory, query string) []state.SessionEntry {
	matcher := state.NewSearchMatcher(query)
	var out []state.SessionEntry
	for _, e := range all {
		if e.Offline || e.In(state.SessionsArchived) || !e.In(filter) {
			continue
		}
		if matcher.Matches3(e.Title, e.HostName, e.Provider) {
			out = append(out, e)
		}
	}
	return out
}

func status(cx *core.Scope, category state.SessionCategory) string {
	switch category {
	case state.SessionsNeedsInput:
		return locales.FlowAttention(cx)
	case state.SessionsBlocked:
		return locales.TaskBoardBlocked(cx)
	case state.SessionsFailed:
		return locales.FlowFailed(cx)
	case state.SessionsRunning:
		return locales.FocusRunning(cx)
	case state.SessionsDone:
		return locales.PhSessionsDone(cx)
	default:
		return locales.FocusAll(cx)
	}
}

func (h *History) Page(cx *core.Scope, a *state.AppState) core.Node {
	c := ui.ColorsOf(cx)
	sh := a.Shell
	list := state.NewSessionList(cx, a, func() bool { return true })
	matches := core.NewMemoFunc(cx, func() []state.SessionEntry {
		return history(list.Entries.Get(), h.filter.Get(), h.query.Get())
	}, slices.Equal[[]state.SessionEntry])
	recent := func() []state.SessionEntry {
		rows := matches.Get()
		return rows[:min(h.limit.Get(), len(rows))]
	}
	filtered := func() bool { return h.query.Get() != "" || h.filter.Get() != state.SessionsAll }
	return core.Scroll{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(800), AlignSelf: core.AlignCenter, Padding: core.All(16), Gap: 10}, Children: []core.Node{
		focus.Bar(core.View{Style: ui.FillRest, Children: []core.Node{screens.QuickTaskKeyRow(cx, a)}}, core.Show{When: func() bool { return sh.QuickTask.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "pilot-quick", TextFunc: func() string { return locales.FocusQuick(cx) }, Icon: lucide.Zap, OnPress: func() {
				if open := sh.QuickTask.GetUntracked(); open != nil {
					open()
				}
			}}
		}}),
		screens.DispatchForm(cx, a, &core.Ref{}, true, false, func(bool) {
			a.Home.Dispatch(true)
		}),
		core.Show{When: func() bool { return a.Home.Project() == nil }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "pilot-add", TextFunc: func() string { return locales.FlowProjects(cx) }, Icon: lucide.FolderPlus, OnPress: func() { a.Shell.AddProjectOpen.Set(true) }}
		}},
		focus.Bar(theme.Textf(func() string { return locales.FocusRecent(cx) }, 14, ui.Semibold, c.Muted),
			focus.Search(cx, h.query),
			motion.Select[state.SessionCategory]{TestID: "pilot-filter", LabelFunc: func() string { return locales.FocusRecent(cx) }, OptionsFunc: func() []ui.Option[state.SessionCategory] {
				var options []ui.Option[state.SessionCategory]
				for _, category := range []state.SessionCategory{state.SessionsAll, state.SessionsNeedsInput, state.SessionsBlocked, state.SessionsRunning, state.SessionsFailed, state.SessionsDone} {
					options = append(options, ui.Option[state.SessionCategory]{Value: category, TestID: "pilot-filter-" + string(category), Label: status(cx, category)})
				}
				return options
			}, Value: h.filter.Get, OnChange: h.filter.Set, Style: core.Style{Width: core.Pt(150)}},
			focus.ResetSessions(cx, "pilot-reset", h.query, h.filter),
			motion.IconButton{TestID: "pilot-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { list.Refresh(nil) }},
		),
		focus.MissingSessions(cx, "pilot-missing", list),
		core.Show{When: func() bool { return len(matches.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return focus.Empty(cx, func() string {
				if filtered() {
					return locales.FlowNoMatch(cx)
				}
				return locales.FocusNoSessions(cx)
			})
		}},
		core.Each(recent, state.SessionEntry.Key, func(cx *core.Scope, get func() state.SessionEntry, _ func() int) core.Node {
			return focus.Entry(cx, "pilot-session-"+get().ID, lucide.MessageSquare, func() string { return get().Title }, func() string {
				e := get()
				return status(cx, e.Category()) + "   ·   " + e.HostName + "   ·   " + e.Provider
			}, nil, func() {
				if !list.Open(get()) {
					a.NotifyError(locales.SessionMoveHostOffline(cx, get().HostName))
				}
			})
		}),
		core.Show{When: func() bool { return len(matches.Get()) > h.limit.Get() }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "pilot-more", Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ShellShowMore(cx) }, OnPress: func() { h.limit.Set(h.limit.GetUntracked() + pageSize) }}
		}},
	}}}}
}
