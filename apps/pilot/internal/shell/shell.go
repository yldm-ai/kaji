package shell

import (
	"cmp"
	"github.com/nsgo-dev/nsgo/core"
	native "github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

var Client = focus.Client("Pilot", lucide.Zap, state.NavHome, page)

func init() {
	Client.BackgroundTasks = true
	Client.QuickTaskKey = "mod+shift+space"
	Client.Limits = core.WindowConstraints{MinWidth: 740, MinHeight: 440}
}
func page(cx *core.Scope, a *state.AppState) core.Node {
	c := ui.ColorsOf(cx)
	sh := a.Shell
	hotkey := func() string {
		key := sh.ShortcutCombo(state.ActionQuickTask)
		switch sh.SystemShortcutState(state.ActionQuickTask) {
		case native.HotKeyTaken, native.HotKeyUnsupported:
			return locales.FocusTaken(cx)
		}
		if key == "" {
			return locales.FocusTaken(cx)
		}
		return locales.FocusGlobalKey(cx) + "    " + shortcuts.Display(cx, key)
	}

	list := state.NewSessionList(cx, a, func() bool { return true })
	recent := func() []state.SessionEntry {
		var out []state.SessionEntry
		for _, e := range list.Entries.Get() {
			if e.In(state.SessionsArchived) || e.Offline {
				continue
			}
			out = append(out, e)
			if len(out) == 6 {
				break
			}
		}
		return out
	}
	return core.Scroll{Style: ui.FillRest, Children: []core.Node{core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(800), AlignSelf: core.AlignCenter, Padding: core.All(16), Gap: 10}, Children: []core.Node{
		focus.Bar(theme.Textf(hotkey, 13, ui.Medium, c.Muted), core.View{Style: ui.FillRest}, core.Show{When: func() bool { return sh.QuickTask.Get() != nil }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "pilot-quick", TextFunc: func() string { return locales.FocusQuick(cx) }, Icon: lucide.Zap, OnPress: func() {
				if open := sh.QuickTask.GetUntracked(); open != nil {
					open()
				}
			}}
		}}),
		screens.DispatchForm(cx, a, &core.Ref{}, true, false, func(bool) {
			if a.Home.Dispatch(true) && cx.Env().OS() == core.OSMacOS && !a.HideDock.GetUntracked() {
				if w := native.CurrentWindow(cx); w != nil {
					w.Hide()
				}
			}
		}),
		core.Show{When: func() bool { return a.Home.Project() == nil }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "pilot-add", TextFunc: func() string { return locales.FlowProjects(cx) }, Icon: lucide.FolderPlus, OnPress: func() { a.Shell.AddProjectOpen.Set(true) }}
		}},
		core.Each(a.Home.Dispatches, func(d state.HomeDispatch) string { return d.Key }, func(cx *core.Scope, d func() state.HomeDispatch, _ func() int) core.Node {
			return core.View{Style: core.Style{Padding: core.All(12), CornerRadius: 8}, StyleFunc: theme.Filled(c.Inset), Children: []core.Node{
				core.Text{ContentFunc: func() string { return d().Text }, MaxLines: 1, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(c.Text)},
				theme.Textf(func() string { return cmp.Or(d().Error, d().ProjectName) }, 12, ui.Regular, c.Muted),
				core.Show{When: func() bool { return d().Error != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "pilot-retry-" + d().Key, TextFunc: func() string { return locales.FlowTryAgain(cx) }, OnPress: func() { a.Home.RetryDispatch(d().Key) }}
				}},
			}}
		}),
		focus.Bar(theme.Textf(func() string { return locales.FocusRecent(cx) }, 14, ui.Semibold, c.Muted)),
		core.Each(recent, state.SessionEntry.Key, func(cx *core.Scope, get func() state.SessionEntry, _ func() int) core.Node {
			return focus.Entry(cx, "pilot-session-"+get().ID, lucide.MessageSquare, func() string { return get().Title }, func() string { return get().HostName }, nil, func() {
				if !list.Open(get()) {
					a.NotifyError(locales.SessionMoveHostOffline(cx, get().HostName))
				}
			})
		}),
	}}}}
}
