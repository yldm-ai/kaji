package chat

import (
	"cmp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	shared "github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func Page(cx *core.Scope, a *state.AppState) core.Node {
	b := a.Bots
	c := ui.ColorsOf(cx)
	q := core.NewSignal(cx, "")
	label := func(name func(*core.Scope) string, id string, add func(), hint func(*core.Scope) string) core.Node {
		return focus.Bar(theme.Textf(func() string { return name(cx) }, 13, ui.Semibold, c.Muted), core.View{Style: ui.FillRest}, motion.IconButton{TestID: id, Icon: lucide.Plus, Size: 24, LabelFunc: func() string { return hint(cx) }, OnPress: add})
	}
	rail := core.View{Style: ui.FillRest, Children: []core.Node{focus.Bar(focus.Search(cx, q)), core.Scroll{Style: ui.FillRest, Children: []core.Node{
		label(locales.FocusTeams, "chat-new-group", func() { b.NewBotGroupOpen.Set(true) }, locales.BotsNewGroup),
		core.Each(func() []protocol.BotGroup {
			var out []protocol.BotGroup
			for _, g := range b.Groups.Get() {
				if focus.Matches(g.Name+" "+g.Description, q.Get()) {
					out = append(out, g)
				}
			}
			return out
		}, func(g protocol.BotGroup) string { return g.ID }, func(cx *core.Scope, g func() protocol.BotGroup, _ func() int) core.Node {
			return focus.Entry(cx, "chat-group-"+g().ID, lucide.UsersRound, func() string { return g().Name }, func() string { return g().Description }, func() bool { return b.SelectedGroupID.Get() == g().ID }, func() { b.SelectGroup(g().ID) })
		}),
		label(locales.FocusMembers, "chat-new-bot", func() { b.OpenNewBot("templates") }, locales.BotsNewBot),
		core.Each(func() []protocol.Bot {
			var out []protocol.Bot
			for _, m := range b.SortedBots() {
				if focus.Matches(m.Name+" @"+m.Handle, q.Get()) {
					out = append(out, m)
				}
			}
			return out
		}, func(m protocol.Bot) string { return m.ID }, func(cx *core.Scope, m func() protocol.Bot, _ func() int) core.Node {
			return focus.Entry(cx, "chat-bot-"+m().ID, lucide.Bot, func() string { return cmp.Or(m().Name, m().Handle) }, func() string { return "@" + m().Handle }, func() bool { return b.SelectedBotID.Get() == m().ID }, func() { b.SelectBot(m().ID) })
		}),
	}}}}
	thread := func(cx *core.Scope, who func() string, render func(*core.Scope, *state.AppState) core.Node) core.Node {
		return core.View{Style: ui.FillRest, Children: []core.Node{focus.Bar(theme.Textf(who, 16, ui.Semibold, c.Text)), render(cx, a)}}
	}
	return focus.Split(cx, rail, core.Show{When: func() bool { return b.SelectedGroup() != nil }, Then: func(cx *core.Scope) core.Node {
		return shared.PerSelection(b.SelectedGroupID.Get, func(cx *core.Scope) core.Node {
			return thread(cx, func() string {
				if g := b.SelectedGroup(); g != nil {
					return g.Name
				}
				return ""
			}, screens.GroupConversation)
		})
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return b.SelectedBot() != nil }, Then: func(cx *core.Scope) core.Node {
			return shared.PerSelection(b.SelectedBotID.Get, func(cx *core.Scope) core.Node {
				return thread(cx, func() string {
					if m := b.SelectedBot(); m != nil {
						return m.Name
					}
					return ""
				}, func(cx *core.Scope, a *state.AppState) core.Node { return screens.BotPage(screens.BotHomeTab(cx, a)) })
			})
		}, Else: func(cx *core.Scope) core.Node {
			return focus.Empty(cx, func() string { return locales.FocusChooseChat(cx) }, motion.Action{TestID: "chat-start", Icon: lucide.UserPlus, TextFunc: func() string { return locales.BotsNewBot(cx) }, OnPress: func() { b.OpenNewBot("templates") }})
		}}
	}})
}
