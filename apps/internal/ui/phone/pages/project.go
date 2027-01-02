package pages

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectQuiet is how many finished or failed sessions a project's page shows at first. What runs or waits always shows.
const projectQuiet = 5

// projectPage is the work in the project id: its sessions on every computer by what they do, then its open tasks, its group and its schedules, each only while there is one.
func projectPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	clock := usageview.MinuteClock(cx)
	name := func() string {
		for _, p := range app.Projects.Get() {
			if p.ID == id {
				return cmp.Or(p.Name, id)
			}
		}
		return id
	}
	sessions := core.NewMemoFunc(cx, func() []state.SessionEntry { return app.ProjectSessions(id) }, slices.Equal[[]state.SessionEntry]).Get
	cards := func() []protocol.BoardCard {
		var out []protocol.BoardCard
		for _, b := range app.Boards.Boards(id) {
			for _, c := range app.Boards.Cards(b.ID) {
				if c.Status != protocol.BoardDone {
					out = append(out, c)
				}
			}
		}
		return out
	}
	schedules := func() []protocol.Schedule { return app.ProjectSchedules(id) }
	hasChat := core.NewMemo(cx, func() bool { return app.Bots.ProjectTeam(id) != nil }).Get
	nothing := core.NewMemo(cx, func() bool {
		return len(sessions()) == 0 && len(cards()) == 0 && len(schedules()) == 0 && !hasChat()
	}).Get
	newTask := func() {
		app.Home.SetProject(id)
		navigation.Of(app.Shell).OpenCompose(navigation.ComposeTarget{Project: id})
	}
	newText := func() string { return locales.PhWorkNewTask(cx) }
	// whole are the groups of which the user asked for every session.
	whole := core.NewSignalFunc(cx, map[state.SessionCategory]bool{}, nil)

	groups := func() []state.SessionCategory {
		var out []state.SessionCategory
		for _, e := range sessions() {
			if c := e.Category(); len(out) == 0 || out[len(out)-1] != c {
				out = append(out, c)
			}
		}
		return out
	}
	group := func(cx *core.Scope, category func() state.SessionCategory, _ func() int) core.Node {
		c := category()
		rows := core.NewMemoFunc(cx, func() []state.SessionEntry {
			var out []state.SessionEntry
			for _, e := range sessions() {
				if e.Category() == c {
					out = append(out, e)
				}
			}
			return out
		}, slices.Equal[[]state.SessionEntry]).Get
		more := func() int {
			if c != state.SessionsDone && c != state.SessionsFailed || whole.Get()[c] {
				return 0
			}
			return max(len(rows())-projectQuiet, 0)
		}
		return core.View{TestID: "team-project-group-" + string(c), Children: []core.Node{
			phone.SectionHeader(cx, func() string { return sessionCategoryNames[c](cx) }, func() string { return strconv.Itoa(len(rows())) }),
			core.Each(func() []state.SessionEntry { return rows()[:len(rows())-more()] }, state.SessionEntry.Key, func(cx *core.Scope, item func() state.SessionEntry, _ func() int) core.Node {
				return sessionLine{app: app, item: item, clock: clock, prefix: "team-project-session-", grouped: true, open: func() bool { return app.OpenSessionEntry(core.Untracked(cx, item)) }}.render(cx)
			}),
			core.Show{When: func() bool { return more() > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Symmetric(6, phone.Inset)}, Children: []core.Node{
					phone.TextAction(cx, "team-project-more-"+string(c), func() string { return locales.ShellShowMore(cx) + " · " + strconv.Itoa(more()) }, func() {
						next := maps.Clone(whole.GetUntracked())
						next[c] = true
						whole.Set(next)
					}),
				}}
			}},
		}}
	}
	// part is a card of what else the project has. It takes no room while there is none.
	part := func(shown func() bool, title, count func() string, rows core.Node) core.Node {
		return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, title, count),
				core.View{Style: core.Style{Margin: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}, Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{rows}},
			}
		}}
	}
	lined := func(cx *core.Scope, row phone.ActionRow) core.Node {
		return core.Group{row, phone.Hairline(cx, row.Edge())}
	}
	team := func() protocol.BotGroup {
		if g := app.Bots.ProjectTeam(id); g != nil {
			return *g
		}
		return protocol.BotGroup{}
	}
	return core.View{TestID: "team-project-detail-" + id, Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{
			Title: name,
			Detail: func() string {
				if n := len(sessions()); n > 0 {
					return locales.HomeSessionCount(cx, n)
				}
				return ""
			},
			Avatar:   teamProjectIcon(cx, app, "team-project-detail", id, name, phone.AvatarThread, 11),
			Back:     phone.Back(cx, app),
			Trailing: phone.IconButton{TestID: "team-project-new-" + id, Icon: lucide.Plus, Tint: colors.Text, Label: newText, OnPress: newTask},
		},
		phone.OfflineBar(cx, app),
		phone.KeepOffset(cx, phone.Column("team-project-list",
			core.Show{When: nothing, Then: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.MessagesSquare, func() string { return locales.SessionsEmpty(cx) },
					phone.Button{TestID: "team-project-new-task-" + id, Kind: phone.Primary, Icon: lucide.Plus, Text: newText, OnPress: newTask})
			}},
			core.Each(groups, func(c state.SessionCategory) state.SessionCategory { return c }, group),
			part(func() bool { return len(cards()) > 0 }, func() string { return locales.FlowTasks(cx) }, func() string { return strconv.Itoa(len(cards())) },
				core.EachFunc(cards, func(c protocol.BoardCard) string { return c.ID }, state.EqualBoardCard, func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node {
					return lined(cx, phone.ActionRow{TestID: "team-project-task-" + item().ID, Icon: lucide.ListTodo, Text: func() string { return cmp.Or(item().Title, item().Prompt, item().ID) }, OnPress: func() { app.Boards.Show(item()) }})
				})),
			part(hasChat, func() string { return locales.PhWorkGroups(cx) }, nil, phone.ActionRow{
				TestID: "team-project-chat-" + id, Icon: lucide.MessageCircleMore, Push: true,
				Text:    func() string { return team().Name },
				Value:   func() string { return locales.DataFileBots(cx, len(team().MemberBotIDs)) },
				OnPress: func() { app.Bots.SelectGroup(core.Untracked(cx, team).ID) },
			}),
			part(func() bool { return len(schedules()) > 0 }, func() string { return locales.PhWorkOperations(cx) }, func() string { return strconv.Itoa(len(schedules())) },
				core.EachFunc(schedules, func(sc protocol.Schedule) string { return sc.ID }, func(a, b protocol.Schedule) bool {
					return a.ID == b.ID && a.Name == b.Name && a.Prompt == b.Prompt && a.Paused == b.Paused
				}, func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
					return lined(cx, phone.ActionRow{TestID: "team-project-operation-" + item().ID, Icon: lucide.ChartNoAxesColumn, Text: func() string { return cmp.Or(item().Name, item().Prompt) }, Value: func() string {
						if item().Paused {
							return locales.SchedulesStatusPaused(cx)
						}
						return locales.TeamScheduleOn(cx)
					}, OnPress: func() { app.OpenAutomations(state.AutomationsSchedules) }})
				})),
		)),
	}}
}
