package inbox

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"slices"
	"strconv"
	"strings"
)

func queue(all []state.SessionEntry, query string) []state.SessionEntry {
	matcher := state.NewSearchMatcher(query)
	var out []state.SessionEntry
	for _, s := range all {
		if (s.NeedsSomebody() || s.In(state.SessionsFailed)) && matcher.Matches3(s.Title, s.HostName, s.Provider) {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b state.SessionEntry) int {
		if a.NeedsSomebody() == b.NeedsSomebody() {
			return b.Updated.Compare(a.Updated)
		}
		if a.NeedsSomebody() {
			return -1
		}
		return 1
	})
	return out
}

// Keep the search in the window and poll the fleet only while the inbox is visible.
type Inbox struct {
	filter *core.Signal[state.SessionCategory]
	query  *core.Signal[string]
}

func New(cx *core.Scope) *Inbox {
	return &Inbox{filter: core.NewSignal(cx, state.SessionsAll), query: core.NewSignal(cx, "")}
}

func (in *Inbox) Page(cx *core.Scope, a *state.AppState) core.Node {
	filter, q := in.filter, in.query
	l := state.NewSessionList(cx, a, func() bool { return true })
	matches := core.NewMemoFunc(cx, func() []state.SessionEntry { return queue(l.Entries.Get(), q.Get()) }, slices.Equal[[]state.SessionEntry])
	counts := core.NewMemoFunc(cx, func() map[state.SessionCategory]int { return state.CountSessions(matches.Get()) }, nil)
	rows := func() []state.SessionEntry {
		category := filter.Get()
		if category == state.SessionsAll {
			return matches.Get()
		}
		var out []state.SessionEntry
		for _, entry := range matches.Get() {
			if entry.In(category) {
				out = append(out, entry)
			}
		}
		return out
	}
	c := ui.ColorsOf(cx)
	chip := func(k state.SessionCategory, icon func() *core.SVG, label func(*core.Scope) string) core.Node {
		return focus.Entry(cx, "inbox-"+string(k), icon, func() string { return label(cx) + "   " + strconv.Itoa(counts.Get()[k]) }, nil, func() bool { return filter.Get() == k }, func() { filter.Set(k) })
	}
	rail := core.View{Style: core.Style{Padding: core.All(12), Gap: 6}, Children: []core.Node{chip(state.SessionsAll, lucide.Inbox, locales.FocusAll), chip(state.SessionsNeedsInput, lucide.MessageSquareDot, locales.FocusRequests), chip(state.SessionsBlocked, lucide.OctagonX, locales.TaskBoardBlocked), chip(state.SessionsFailed, lucide.CircleAlert, locales.FocusErrors)}}
	return focus.Split(cx, rail, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(focus.Search(cx, q), focus.ResetSessions(cx, "inbox-reset", q, filter), motion.IconButton{TestID: "inbox-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { l.Refresh(nil) }}),
		focus.MissingSessions(cx, "inbox-missing", l),
		core.Show{When: func() bool { return counts.Get()[filter.Get()] == 0 }, Then: func(cx *core.Scope) core.Node {
			return focus.Empty(cx, func() string {
				if strings.TrimSpace(q.Get()) != "" || filter.Get() != state.SessionsAll {
					return locales.FlowNoMatch(cx)
				}
				return locales.FocusClear(cx)
			})
		}},
		core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{core.Each(rows, state.SessionEntry.Key, func(cx *core.Scope, get func() state.SessionEntry, _ func() int) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(4, 14), Gap: 4}, Children: []core.Node{
				focus.Entry(cx, "inbox-session-"+get().Key(), lucide.Mail, func() string { return get().Title }, func() string {
					label := locales.FocusErrors(cx)
					switch {
					case get().In(state.SessionsNeedsInput):
						label = locales.FlowAttention(cx)
					case get().In(state.SessionsBlocked):
						label = locales.TaskBoardBlocked(cx)
					}
					return label + "   ·   " + get().HostName + "   " + get().Provider
				}, nil, func() {
					if !l.Open(get()) {
						a.NotifyError(locales.SessionMoveHostOffline(cx, get().HostName))
					}
				}),
				core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: theme.Filled(c.Line)},
			}}
		})}},
	}})
}
