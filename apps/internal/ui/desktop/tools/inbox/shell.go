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

func queue(all []state.SessionEntry, filter state.SessionCategory, query string) []state.SessionEntry {
	var out []state.SessionEntry
	for _, s := range all {
		if (s.In(state.SessionsNeedsInput) || s.In(state.SessionsFailed)) && s.In(filter) && focus.Matches(s.Title+" "+s.HostName+" "+s.Provider, query) {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b state.SessionEntry) int {
		if a.In(state.SessionsNeedsInput) == b.In(state.SessionsNeedsInput) {
			return b.Updated.Compare(a.Updated)
		}
		if a.In(state.SessionsNeedsInput) {
			return -1
		}
		return 1
	})
	return out
}
func Page(cx *core.Scope, a *state.AppState) core.Node {
	l := state.NewSessionList(cx, a, func() bool { return true })
	filter := core.NewSignal(cx, state.SessionsAll)
	q := core.NewSignal(cx, "")
	rows := func() []state.SessionEntry { return queue(l.Entries.Get(), filter.Get(), q.Get()) }
	c := ui.ColorsOf(cx)
	chip := func(k state.SessionCategory, label func(*core.Scope) string) core.Node {
		return focus.Entry(cx, "inbox-"+string(k), lucide.ListFilter, func() string { return label(cx) + "   " + strconv.Itoa(len(queue(l.Entries.Get(), k, ""))) }, nil, func() bool { return filter.Get() == k }, func() { filter.Set(k) })
	}
	rail := core.View{Style: core.Style{Padding: core.All(12), Gap: 6}, Children: []core.Node{chip(state.SessionsAll, locales.FocusAll), chip(state.SessionsNeedsInput, locales.FocusRequests), chip(state.SessionsFailed, locales.FocusErrors)}}
	return focus.Split(cx, rail, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(focus.Search(cx, q), motion.IconButton{TestID: "inbox-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { l.Refresh(nil) }}),
		core.Show{When: func() bool { return len(l.Missing()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "inbox-missing", ContentFunc: func() string { return locales.PhSessionsMissing(cx, strings.Join(l.Missing(), ", ")) }, Style: core.Style{FontSize: 13, Padding: core.Symmetric(4, 16)}, StyleFunc: func() core.Style { return core.Style{Color: theme.DotWarning(cx.Dark())} }}
		}},
		core.Show{When: func() bool { return len(rows()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return focus.Empty(cx, func() string {
				if q.Get() != "" || filter.Get() != state.SessionsAll {
					return locales.FlowNoMatch(cx)
				}
				return locales.FocusClear(cx)
			})
		}},
		core.Scroll{Style: core.Style{FlexShrink: core.Shrink(1)}, Children: []core.Node{core.Each(rows, state.SessionEntry.Key, func(cx *core.Scope, get func() state.SessionEntry, _ func() int) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(4, 14), Gap: 4}, Children: []core.Node{
				focus.Entry(cx, "inbox-session-"+get().Key(), lucide.Mail, func() string { return get().Title }, func() string {
					label := locales.FocusErrors(cx)
					if get().In(state.SessionsNeedsInput) {
						label = locales.FlowAttention(cx)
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
