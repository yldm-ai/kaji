package pages

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/ui/office"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/handorder"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/internal/ui/portraits"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The pages PhoneTeamDetail knows.
const (
	teamGroups        = "groups"
	teamOperations    = "operations"
	teamHire          = "hire"
	teamProjectPrefix = "project:"
)

// teamBots is the key of the room of the bots that belong to no department.
const teamBots = "bots"

// workLooks is how many portraits there are to pick from (phone.Face).
const workLooks = 6

// workTeam is everyone who works for the company, whether the host keeps them as an employee or as a bot.
type workTeam struct {
	app    *state.AppState
	desk   *orderui.ControlPhone
	orders orderui.OrdersPage
}

// teamRoom is a department and who sits there, by ID.
type teamRoom struct {
	Key, Name string
	People    []string
}

// PhoneTeam is the Team tab: the company's orders, groups and operations, and its people and bots by department.
func PhoneTeam(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
	t := workTeam{app: app, desk: s.Control, orders: s.Orders}
	return phone.TabPage(cx, t.page)
}

// projectTeamSummary is the small, repo scoped summary shown on the Team landing page.
// Every count comes from the same project ID, so a busy project never gets mixed with another repo.
type projectTeamSummary struct {
	Project    protocol.Project
	Sessions   int
	Tasks      int
	Chat       int
	Operations int
}

// openSessions counts the sessions that are not archived by their workspace (tracked).
func openSessions(app *state.AppState) map[string]int {
	out := map[string]int{}
	for _, a := range app.Sessions.Get() {
		if !a.Archived {
			out[a.WorkspaceID]++
		}
	}
	return out
}

func (t workTeam) projectSummaries() []projectTeamSummary {
	app := t.app
	sessions := openSessions(app)
	projects := app.Projects.Get()
	byID := make(map[string]int, len(projects))
	out := make([]projectTeamSummary, 0, len(projects))
	for _, p := range projects {
		if p.ID == "" {
			continue
		}
		byID[p.ID] = len(out)
		out = append(out, projectTeamSummary{Project: p})
	}
	// A workspace can arrive before the project list. Keep it visible so Team never loses a repo's work.
	for _, w := range app.Workspaces.Get() {
		if w.Archived || w.ProjectID == "" {
			continue
		}
		i, ok := byID[w.ProjectID]
		if !ok {
			i = len(out)
			byID[w.ProjectID] = i
			out = append(out, projectTeamSummary{Project: protocol.Project{ID: w.ProjectID, Name: w.ProjectID, Path: w.Cwd}})
		}
		out[i].Sessions += sessions[w.ID]
	}
	for i := range out {
		id := out[i].Project.ID
		for _, board := range app.Boards.Boards(id) {
			for _, card := range app.Boards.Cards(board.ID) {
				if card.Status != protocol.BoardDone {
					out[i].Tasks++
				}
			}
		}
		if team := app.Bots.ProjectTeam(id); team != nil {
			out[i].Chat = len(team.MemberBotIDs)
		}
		out[i].Operations = len(app.ProjectSchedules(id))
	}
	// Projects that nobody works in come last.
	slices.SortStableFunc(out, func(a, b projectTeamSummary) int { return cmp.Compare(min(b.Sessions, 1), min(a.Sessions, 1)) })
	return out
}

// projects are the cards of the company's projects, which lead to the work in each.
func (t workTeam) projects(cx *core.Scope) core.Node {
	app := t.app
	colors := phone.ColorsOf(cx)
	cx.Effect(func() {
		for _, p := range app.Projects.Get() {
			if p.ID != "" {
				app.Boards.Load(p.ID)
			}
		}
	})
	projects := core.NewMemoFunc(cx, t.projectSummaries, func(a, b []projectTeamSummary) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].Project.ID != b[i].Project.ID || a[i].Project.Name != b[i].Project.Name || a[i].Project.Path != b[i].Project.Path || a[i].Sessions != b[i].Sessions || a[i].Tasks != b[i].Tasks || a[i].Chat != b[i].Chat || a[i].Operations != b[i].Operations {
				return false
			}
		}
		return true
	}).Get
	openProject := func(id string) {
		app.Home.SetProject(id)
		navigation.Of(app.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, teamProjectPrefix+id)
	}
	return core.Group{
		core.Show{
			When: func() bool { return len(projects()) == 0 && phone.Online(app) },
			Then: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.FolderGit2,
					func() string { return locales.ProjectsEmpty(cx) },
					phone.Label(func() string { return locales.TeamImportHint(cx) }, phone.TypeBody, colors.Muted, 3),
					phone.Button{TestID: "team-projects-add", Kind: phone.Primary, Icon: lucide.GitBranch, Text: func() string { return locales.TeamImport(cx) }, OnPress: t.importOrganization})
			},
		},
		core.Show{
			When: func() bool { return len(projects()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "team-projects",
					Style:  core.Style{Gap: 12, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: phone.Inset, Bottom: 24}},
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
							phone.Label(func() string { return locales.NavProjects(cx) }, phone.TypeSection, colors.Text, 1),
							// Opening a session of another computer makes that one the active one, and its projects show here.
							core.Show{When: func() bool { return len(app.Computers()) > 1 }, Then: func(cx *core.Scope) core.Node {
								computer := phone.Label(app.ActiveHostName, phone.TypeMeta, colors.Muted, 1)
								computer.TestID = "team-projects-computer"
								return computer
							}},
						}},
						core.EachFunc(projects, func(p projectTeamSummary) string { return p.Project.ID }, func(a, b projectTeamSummary) bool {
							return a.Project.ID == b.Project.ID && a.Project.Name == b.Project.Name && a.Project.Path == b.Project.Path && a.Sessions == b.Sessions && a.Tasks == b.Tasks && a.Chat == b.Chat && a.Operations == b.Operations
						}, func(cx *core.Scope, item func() projectTeamSummary, _ func() int) core.Node {
							id := item().Project.ID
							name := func() string { return cmp.Or(item().Project.Name, item().Project.ID) }
							path := func() string { return item().Project.Path }
							return base.Button{
								TestID: "team-project-" + id, LabelFunc: func() string { return name() }, OnPress: func(core.PressEvent) { openProject(id) },
								Style: core.Style{Width: core.Pct(100), Padding: core.All(16), Gap: 12}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface),
								Children: []core.Node{
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
										teamProjectIcon(cx, app, "team-project", id, name, 44, 14),
										core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{phone.Label(name, phone.TypeName, colors.Text, 1), phone.PathLabel(path, phone.TypeMono, colors.Faint)}},
										theme.IconOf(lucide.ChevronRight, 20, colors.Muted),
									}},
									projectMetrics(cx, item, colors),
								},
							}
						}),
					},
				}
			},
		},
	}
}

func teamProjectIcon(cx *core.Scope, app *state.AppState, prefix, id string, name func() string, size, radius core.Points) core.Node {
	colors := phone.ColorsOf(cx)
	box := core.Style{
		Width:          core.Pt(size),
		Height:         core.Pt(size),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		Overflow:       core.Hidden,
		FlexShrink:     core.NoShrink,
	}.Merge(phone.Rounded(radius))
	fill := core.Style{Width: core.Pt(size), Height: core.Pt(size)}
	fontSize := max(core.Points(14), size*18/44)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		icon := app.ProjectIcon(id)
		switch {
		case icon.SVG != nil:
			return core.View{
				TestID:    prefix + "-icon-" + id,
				Style:     box,
				StyleFunc: theme.Filled(colors.Surface2),
				Children:  []core.Node{core.SVGView{SVG: icon.SVG, Style: fill}},
			}
		case len(icon.PNG) > 0:
			return core.View{
				TestID:    prefix + "-icon-" + id,
				Style:     box,
				StyleFunc: theme.Filled(colors.Surface2),
				Children:  []core.Node{core.Image{Source: core.ImageSource{Data: icon.PNG}, ResizeMode: core.Contain, Style: fill}},
			}
		}
		return core.View{
			TestID:    prefix + "-initial-" + id,
			Style:     box,
			StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(id))} },
			Children:  []core.Node{phone.Label(func() string { return phone.Initial(name()) }, core.Style{FontSize: fontSize, FontWeight: ui.Bold}, func() core.Color { return core.RGB(0xffffff) }, 1)},
		}
	})
}

func (t workTeam) importOrganization() { t.app.Shell.TeamImportOpen.Set(true) }

// projectMetrics are the counts of p that are not zero.
func projectMetrics(cx *core.Scope, p func() projectTeamSummary, colors phone.Colors) core.Node {
	return core.Show{
		When: func() bool { return p().Sessions+p().Tasks+p().Chat+p().Operations > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
				projectMetric("sessions", lucide.MessagesSquare, func() int { return p().Sessions }, locales.HomeSessionCount, colors),
				projectMetric("tasks", lucide.ListTodo, func() int { return p().Tasks }, locales.TeamOpenTasks, colors),
				projectMetric("chat", lucide.MessageCircleMore, func() int { return p().Chat }, locales.DataFileBots, colors),
				projectMetric("ops", lucide.ChartNoAxesColumn, func() int { return p().Operations }, locales.DataFileSchedules, colors),
			}}
		},
	}
}

func projectMetric(id string, icon phone.Icon, count func() int, text func(*core.Scope, int) string, colors phone.Colors) core.Node {
	return core.Show{When: func() bool { return count() > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "team-project-metric-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Edges{Top: 6, Right: 9, Bottom: 6, Left: 9}, CornerRadius: 10}, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface2()} }, Children: []core.Node{theme.IconOf(icon, 15, colors.Muted), phone.Label(func() string { return text(cx, count()) }, phone.TypeMeta, colors.Muted, 1)}}
	}}
}

func (t workTeam) projectDetail(cx *core.Scope, id string) core.Node {
	app := t.app
	colors := phone.ColorsOf(cx)
	var project protocol.Project
	for _, p := range app.Projects.Get() {
		if p.ID == id {
			project = p
			break
		}
	}
	name := cmp.Or(project.Name, id)
	workspaces := func() []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range app.Workspaces.Get() {
			if !w.Archived && w.ProjectID == id {
				out = append(out, w)
			}
		}
		return out
	}
	sessionCount := func() int {
		n, sessions := 0, openSessions(app)
		for _, w := range workspaces() {
			n += sessions[w.ID]
		}
		return n
	}
	cardCount := func() int {
		n := 0
		for _, b := range app.Boards.Boards(id) {
			for _, c := range app.Boards.Cards(b.ID) {
				if c.Status != protocol.BoardDone {
					n++
				}
			}
		}
		return n
	}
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
	chatCount := func() int {
		if team := app.Bots.ProjectTeam(id); team != nil {
			return len(team.MemberBotIDs)
		}
		return 0
	}
	operations := func() []protocol.Schedule { return app.ProjectSchedules(id) }
	opsCount := func() int { return len(operations()) }
	openWorkspace := func(wsID string) { app.SelectWorkspace(wsID) }
	newTask := func() {
		app.Home.SetProject(id)
		navigation.Of(app.Shell).OpenCompose(navigation.ComposeTarget{Project: id})
	}
	return core.View{
		TestID: "team-project-detail-" + id,
		Style:  phone.Fill,
		Children: []core.Node{
			phone.PushHeader{
				Title:    func() string { return name },
				Avatar:   teamProjectIcon(cx, app, "team-project-detail", id, func() string { return name }, phone.AvatarThread, 11),
				Back:     phone.Back(cx, app),
				Trailing: phone.IconButton{TestID: "team-project-new-" + id, Icon: lucide.Plus, Tint: colors.Text, Label: func() string { return locales.PhWorkNewTask(cx) }, OnPress: newTask},
			},
			phone.Column("team-project-list",
				core.View{
					Style: core.Style{Gap: 16, Padding: core.All(phone.Inset)},
					Children: []core.Node{
						phone.PathLabel(func() string { return project.Path }, phone.TypeMono, colors.Faint),
						projectMetrics(cx, func() projectTeamSummary {
							return projectTeamSummary{Sessions: sessionCount(), Tasks: cardCount(), Chat: chatCount(), Operations: opsCount()}
						}, colors),
						core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
							phone.Label(func() string { return locales.NavSpaces(cx) }, phone.TypeSection, colors.Text, 1),
							core.Show{When: func() bool { return len(workspaces()) == 0 }, Then: func(cx *core.Scope) core.Node {
								return phone.Label(func() string { return locales.SidebarNoWorkspaces(cx) }, phone.TypeBody, colors.Muted, 2)
							}},
							core.EachFunc(workspaces, func(w protocol.Workspace) string { return w.ID }, state.EqualWorkspace, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
								return phone.ActionRow{TestID: "team-project-session-" + item().ID, Icon: lucide.MessageSquare, Text: func() string { return cmp.Or(item().Title, item().Branch, item().ID) }, OnPress: func() { openWorkspace(item().ID) }}
							}),
						}},
						core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
							phone.Label(func() string { return locales.FlowTasks(cx) }, phone.TypeSection, colors.Text, 1),
							phone.Label(func() string { return locales.TeamOpenTasks(cx, cardCount()) }, phone.TypeBody, colors.Muted, 2),
							core.EachFunc(cards, func(c protocol.BoardCard) string { return c.ID }, state.EqualBoardCard, func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node {
								return phone.ActionRow{TestID: "team-project-task-" + item().ID, Icon: lucide.ListTodo, Text: func() string { return cmp.Or(item().Title, item().Prompt, item().ID) }, OnPress: func() { app.Boards.Show(item()) }}
							}),
							phone.Button{TestID: "team-project-new-task-" + id, Kind: phone.Primary, Icon: lucide.Plus, Text: func() string { return locales.PhWorkNewTask(cx) }, OnPress: newTask},
						}},
						core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
							phone.Label(func() string { return locales.PhWorkGroups(cx) }, phone.TypeSection, colors.Text, 1),
							core.Show{When: func() bool { return app.Bots.ProjectTeam(id) != nil }, Then: func(cx *core.Scope) core.Node {
								team := app.Bots.ProjectTeam(id)
								return phone.ActionRow{TestID: "team-project-chat-" + id, Icon: lucide.MessageCircleMore, Text: func() string { return team.Name }, Value: func() string { return locales.DataFileBots(cx, chatCount()) }, Push: true, OnPress: func() { app.Bots.SelectGroup(team.ID) }}
							}, Else: func(cx *core.Scope) core.Node {
								return phone.Label(func() string { return locales.TeamNoChat(cx) }, phone.TypeBody, colors.Muted, 2)
							}},
						}},
						core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
							phone.Label(func() string { return locales.PhWorkOperations(cx) }, phone.TypeSection, colors.Text, 1),
							core.Show{When: func() bool { return len(operations()) == 0 }, Then: func(cx *core.Scope) core.Node {
								return phone.Label(func() string { return locales.TeamNoSchedules(cx) }, phone.TypeBody, colors.Muted, 2)
							}},
							core.EachFunc(operations, func(sc protocol.Schedule) string { return sc.ID }, func(a, b protocol.Schedule) bool {
								return a.ID == b.ID && a.Name == b.Name && a.Prompt == b.Prompt && a.Paused == b.Paused
							}, func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
								return phone.ActionRow{TestID: "team-project-operation-" + item().ID, Icon: lucide.ChartNoAxesColumn, Text: func() string { return cmp.Or(item().Name, item().Prompt) }, Value: func() string {
									if item().Paused {
										return locales.SchedulesStatusPaused(cx)
									}
									return locales.TeamScheduleOn(cx)
								}, OnPress: func() { app.OpenAutomations(state.AutomationsSchedules) }}
							}),
						}},
					},
				},
			),
		},
	}
}

// page has the projects first, and below them the company: its orders, groups and operations, and its people and bots by department, which nothing else on the phone leads to.
func (t workTeam) page(cx *core.Scope) core.Node {
	app := t.app
	searching, query := core.NewSignal(cx, false), core.NewSignal(cx, "")
	search := func(on bool) {
		searching.Set(on)
		query.Set("")
	}
	phone.InPage(cx, searching.Get, func() { search(false) })
	find := func() string { return locales.PhWorkFind(cx) }
	rooms := core.NewMemoFunc(cx, func() []teamRoom { return t.rooms(cx, strings.ToLower(strings.TrimSpace(query.Get()))) }, func(a, b []teamRoom) bool {
		return slices.EqualFunc(a, b, func(a, b teamRoom) bool {
			return a.Key == b.Key && a.Name == b.Name && slices.Equal(a.People, b.People)
		})
	}).Get
	list := phone.KeepOffset(cx, phone.Column("team-list",
		core.Show{When: func() bool { return !searching.Get() }, Then: t.projects},
		core.Show{When: func() bool { return !searching.Get() && app.Bots.PrimaryBot() != nil }, Then: t.primary},
		core.Show{When: func() bool { return !searching.Get() }, Then: t.tiles},
		core.Show{When: func() bool {
			return !searching.Get() && phone.Online(app) && app.Bots.Enabled() && app.Bots.PrimaryBot() != nil && app.Bots.Alone() && len(rooms()) == 0
		}, Then: t.firstTeam},
		core.EachFunc(rooms, func(r teamRoom) string { return r.Key }, equalTeamRoom, func(cx *core.Scope, room func() teamRoom, _ func() int) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, func() string { return room().Name }, nil),
				core.Each(func() []string { return room().People }, func(id string) string { return id }, func(cx *core.Scope, id func() string, _ func() int) core.Node {
					return t.member(cx, id(), room)
				}),
			}}
		}),
		core.Show{When: func() bool { return len(rooms()) == 0 && (searching.Get() || app.Bots.PrimaryBot() == nil) }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(func() string { return locales.TerminalFindNoMatches(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(28, 0), TextAlign: core.TextAlignCenter}), phone.ColorsOf(cx).Muted, 2))
			}, Else: func(cx *core.Scope) core.Node { return t.nobody(cx) }}
		}},
	))
	list.OnRefresh = func() {
		app.RefreshAll()
		app.Bots.Refresh()
		t.desk.Deps.Game.Refresh()
	}
	return core.View{TestID: "team-surface", Style: phone.Fill, Children: []core.Node{
		phone.TabHeader(cx, app, func() string { return locales.PhoneTeam(cx) },
			phone.IconButton{TestID: "team-search", Icon: lucide.Search, Tint: phone.ColorsOf(cx).Text, Label: find, OnPress: func() { search(!searching.GetUntracked()) }},
			phone.IconButton{TestID: "team-projects-add-header", Icon: lucide.GitBranch, Tint: phone.ColorsOf(cx).Text, Label: func() string { return locales.TeamImport(cx) }, OnPress: t.importOrganization},
			t.add(cx)),
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			return phone.FilterField(cx, "team-search-field", query.Get, query.Set, find, func() { search(false) })
		}},
		phone.UnderBar(cx, list, phone.Barred(app), searching.Get),
	}}
}

func (t workTeam) primary(cx *core.Scope) core.Node {
	app := t.app
	bot := func() protocol.Bot {
		if b := app.Bots.PrimaryBot(); b != nil {
			return *b
		}
		return protocol.Bot{}
	}
	label := func() string {
		if bot().Paused {
			return locales.BotsPausedBadge(cx)
		}
		return locales.BotsSettingsPrimaryBot(cx)
	}
	return orderui.WorkRow{
		TestID: "team-primary",
		Avatar: phone.FaceAvatar{Size: phone.AvatarTeam, Face: func() string { return portraits.BotFace(app, bot()) }},
		Name:   func() string { return bot().Name }, Detail: label,
		Label: func() string { return bot().Name + ", " + label() },
		End:   theme.IconOf(lucide.MessageCircleMore, 20, phone.ColorsOf(cx).Muted),
		OnPress: func() {
			cx.Untrack(func() { app.Bots.ActiveTab.Set(state.BotTabMessages); app.Bots.SelectBot(bot().ID) })
		},
	}
}

// nobody stands in for a company without anyone in it, or one the app has not read.
func (t workTeam) nobody(cx *core.Scope) core.Node {
	app := t.app
	return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: app.Bots.Enabled, Then: func(cx *core.Scope) core.Node {
			return phone.EmptyList(cx, lucide.UsersRound, func() string { return locales.BotsEmptyTitle(cx) },
				phone.Button{TestID: "bots-empty-new-btn", Kind: phone.Primary, Text: func() string { return locales.PhWorkNewBot(cx) }, OnPress: func() { app.Bots.OpenNewBot("templates") }},
				phone.Button{TestID: "bots-empty-import-btn", Text: func() string { return locales.BotsModalTabImport(cx) }, OnPress: func() { app.Bots.OpenNewBot("import") }})
		}}
	}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
}

// firstTeam offers teammates while the primary bot is all there is.
func (t workTeam) firstTeam(cx *core.Scope) core.Node {
	return phone.EmptyList(cx, lucide.UsersRound, func() string { return locales.BotsStarterTeamBody(cx) },
		t.starter(cx),
		phone.Button{TestID: "team-first-choose", Text: func() string { return locales.BotsNewBot(cx) }, OnPress: func() { t.app.Bots.OpenNewBot("templates") }})
}

// starter adds the starter team, on a device that may make bots.
func (t workTeam) starter(cx *core.Scope) core.Node {
	app := t.app
	return core.Show{When: func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceWrite) }, Then: func(cx *core.Scope) core.Node {
		return phone.Button{TestID: "bots-starter-team-btn", Kind: phone.Primary, Text: func() string { return locales.BotsStarterTeamAdd(cx) }, Disabled: app.Bots.Busy.Get, OnPress: func() { formdata.AddStarterTeam(cx, app) }}
	}}
}

// add is a person or a bot who joins the company, a group, or bots kept in a folder.
func (t workTeam) add(cx *core.Scope) core.Node {
	app := t.app
	open := core.NewSignal(cx, false)
	pick := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	title := func() string { return locales.PhWorkHire(cx) }
	away := func() bool { return !phone.Online(app) }
	return core.Group{
		phone.IconButton{TestID: "bots-add-open", Icon: lucide.UserRoundPlus, Tint: phone.ColorsOf(cx).Text, Label: title, OnPress: func() { open.Set(true) }},
		phone.Sheet{TestID: "bots-add", Open: open.Get, OnClose: func() { open.Set(false) }, Title: title, NoTitle: true, Children: []core.Node{phone.Actions(cx,
			phone.ActionRow{TestID: "team-hire", Icon: lucide.UserRoundPlus, Text: title, Disabled: func() bool { return away() || !t.desk.Deps.Game.Ready.Get() }, OnPress: pick(func() { navigation.Of(app.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, teamHire) })},
			phone.ActionRow{TestID: "bots-header-new-btn", Icon: lucide.Bot, Text: func() string { return locales.PhWorkNewBot(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.OpenNewBot("templates") })},
			phone.ActionRow{TestID: "bots-header-new-group-btn", Icon: lucide.UsersRound, Text: func() string { return locales.PhWorkNewGroup(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.NewBotGroupOpen.Set(true) })},
			phone.ActionRow{TestID: "bots-header-import-btn", Icon: lucide.FolderInput, Text: func() string { return locales.BotsModalTabImport(cx) }, Disabled: away, OnPress: pick(func() { app.Bots.OpenNewBot("import") })},
		)}},
	}
}

// tiles lead to what belongs to the whole company.
func (t workTeam) tiles(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	items := func() []protocol.BotItem { return companydata.OfficeItems(t.orders.Items(), "") }
	accept := core.NewMemo(cx, func() int {
		n := 0
		for _, it := range items() {
			if orderui.InReview(it) {
				n++
			}
		}
		return n
	}).Get
	week := core.NewMemo(cx, func() int {
		now := cx.Now().Local()
		monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 0, 0, 0, 0, time.Local)
		n := 0
		for _, it := range items() {
			if !it.CreatedAt.Before(monday) {
				n++
			}
		}
		return n
	}).Get
	tile := func(id string, icon phone.Icon, name func(*core.Scope) string, detail func() string, tint func() core.Color, press func()) core.Node {
		text := func() string { return name(cx) }
		return base.Button{TestID: "team-" + id, LabelFunc: func() string {
			if d := detail(); d != "" {
				return text() + ", " + d
			}
			return text()
		}, OnPress: func(core.PressEvent) { press() },
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.AutoMinimum, MinHeight: core.Pt(82), AlignItems: core.AlignStart, Padding: core.Symmetric(11, 12)}.Merge(phone.Rounded(phone.RadiusCard)),
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), Active: &core.Style{Background: colors.Surface3()}, FocusVisible: ui.FocusRing(2)}
			}, Children: []core.Node{
				theme.IconOf(icon, 21, colors.Text),
				phone.Label(text, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, LineHeight: 20, Margin: core.Edges{Top: 3}}), colors.Text, 1),
				phone.Label(detail, phone.TypeMeta, tint, 2),
			}}
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 2}}, Children: []core.Node{
		tile("orders", lucide.ClipboardList, locales.PhWorkOrders, func() string {
			if n := accept(); n > 0 {
				return locales.PhWorkToAccept(cx, strconv.Itoa(n))
			}
			return ""
		}, colors.Waiting, navigation.Of(t.app.Shell).OpenStudioOrders),
		tile("groups", lucide.MessageCircleMore, locales.PhWorkGroups, func() string {
			if n := len(t.app.Bots.Groups.Get()); n > 0 {
				return locales.PhWorkGroupCount(cx, n)
			}
			return ""
		}, colors.Muted, func() { navigation.Of(t.app.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, teamGroups) }),
		tile("operations", lucide.ChartNoAxesColumn, locales.PhWorkOperations, func() string {
			if n := week(); n > 0 {
				return locales.PhWorkWeek(cx, strconv.Itoa(n))
			}
			return ""
		}, colors.Muted, func() { navigation.Of(t.app.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, teamOperations) }),
	}}
}

// rooms are the departments with someone in them, floor by floor, narrowed by query (tracked). Bots of no department come last.
func (t workTeam) rooms(cx *core.Scope, query string) []teamRoom {
	type place struct {
		level int
		room  string
	}
	primary := t.app.Bots.PrimaryBot()
	now := t.desk.Now()
	in := make(map[place][]string, min(len(now), 16))
	hasQuery := query != ""
	for i := range now {
		e := now[i]
		if e.Standalone || !hasQuery && primary != nil && e.StaffRecord == nil && e.BotID == primary.ID {
			continue
		}
		p := orderui.TeamPlace(e)
		if hasQuery && !companydata.MatchControl(e, t.desk.Place(p.Room, p.Level), query) {
			continue
		}
		at := place{p.Level, p.Room}
		in[at] = append(in[at], e.ID)
	}
	out := make([]teamRoom, 0, len(in))
	for level := range t.desk.Deps.Floors() {
		prefix := strconv.Itoa(level+1) + "-"
		for _, r := range companydata.Rooms {
			if r.ID == "lounge" {
				continue
			}
			if people := in[place{level, r.ID}]; len(people) > 0 {
				out = append(out, teamRoom{Key: prefix + r.ID, Name: t.desk.Place(r.ID, level), People: people})
			}
		}
	}
	var free []string
	for at, people := range in {
		if at.room == "lounge" {
			free = append(free, people...)
		}
	}
	if len(free) > 0 {
		slices.SortFunc(free, t.byOrder())
		out = append(out, teamRoom{Key: teamBots, Name: locales.BotsSectionTitle(cx), People: free})
	}
	return out
}

// byOrder compares two people by the order of their bots, those without one last (tracked).
func (t workTeam) byOrder() func(a, b string) int {
	sorted := t.app.Bots.SortedIDs()
	place := make(map[string]int, len(sorted))
	for i, id := range sorted {
		place[id] = i + 1
	}
	byID := t.desk.ByID()
	fallback := len(place) + 1
	at := func(id string) int { return cmp.Or(place[byID[id].BotID], fallback) }
	return func(a, b string) int { return cmp.Or(cmp.Compare(at(a), at(b)), strings.Compare(a, b)) }
}

// member is the row of the one with id in room. Holding a bot of no department opens the places it can go to.
func (t workTeam) member(cx *core.Scope, id string, room func() teamRoom) core.Node {
	who := core.Untracked(cx, func() companydata.ControlEmployee { return t.desk.ByID()[id] })
	bot := who.BotID
	// The order is the one of this computer's bots.
	if core.Untracked(cx, room).Key != teamBots || bot == "" || who.HostID != "" {
		return t.person(cx, id)
	}
	return handorder.PhoneBot(cx, t.app, "team-bots", func() protocol.Bot { return botNamed(t.app, bot) }, func() []string {
		var ids []string
		byID := t.desk.ByID()
		for _, id := range room().People {
			if b := byID[id]; b.BotID != "" && b.HostID == "" {
				ids = append(ids, b.BotID)
			}
		}
		return ids
	}, func() core.Node { return t.person(cx, id) })
}

// row is what e does in Control's words, the most urgent when there is more than one (tracked).
func (t workTeam) row(e companydata.ControlEmployee) (state.ControlRow, bool) {
	return t.app.Control.LocalRowForEmployee(e.ID, e.BotID)
}

// teamLine is what somebody does now, as their row says it.
type teamLine struct {
	Badge phone.Badge
	Text  string
	// Waits and Failed color the text.
	Waits, Failed bool
}

// line says what e does now (tracked).
func (t workTeam) line(cx *core.Scope, e companydata.ControlEmployee) teamLine {
	r, ok := t.row(e)
	open := e.HasMission && e.MissionStatus != protocol.BotItemClosed
	work := ""
	if open {
		work = e.TaskLabel
	}
	if ok {
		work = cmp.Or(phone.RowWork(r), work)
	}
	out := teamLine{Badge: phone.RowBadge(r)}
	if !ok {
		out.Badge = phone.NoBadge
	}
	switch {
	case ok && r.NeedsSomebody():
		out.Waits = true
		out.Text = locales.PhWorkWaitsApprove(cx, work)
		if len(r.Requests) > 0 {
			switch req := r.Requests[0]; req.Kind {
			case state.ControlAccept:
				out.Text = locales.PhWorkWaitsAccept(cx, work)
			case state.ControlQuestion:
				ask := req.Card.Question.Title
				if qs := req.Card.Question.Questions; len(qs) > 0 {
					ask = cmp.Or(qs[0].Question, ask)
				}
				out.Text = locales.PhWorkWaitsAnswer(cx, cmp.Or(ask, work))
			}
		}
	case ok && (r.Kind == state.AttentionFailed || r.Kind == state.AttentionUsageLimited):
		out.Failed, out.Text = true, locales.PhWorkFailedAt(cx, work)
	case ok && (r.Kind == state.AttentionWorking || r.Kind == state.AttentionReady), open:
		out.Text = work
		if !ok && (e.Status == companydata.CtrlWorking || e.Status == companydata.CtrlThinking) {
			out.Badge = phone.Working
		}
	case e.OffDuty:
		out.Text = locales.StudioOffDuty(cx)
	case e.StaffRecord == nil && botNamed(t.app, e.BotID).Paused:
		out.Text = locales.BotsPausedBadge(cx)
	default:
		out.Text = locales.PhWorkFree(cx)
	}
	// Every computer has its own bots, often under the same names.
	if e.HostID != "" && e.HostName != "" {
		out.Text = e.HostName + " · " + out.Text
	}
	return out
}

// open goes to e's conversation when there is one, else to the page about them.
func (t workTeam) open(e companydata.ControlEmployee) {
	if e.HostID != "" && e.BotID != "" {
		t.app.Bots.ActiveTab.Set(state.BotTabMessages)
		t.app.Bots.OpenHostBot(e.HostID, e.BotID)
		return
	}
	r, ok := t.row(e)
	// A bot's own conversation is on its page: its workspace is not one the phone shows, so opening it as
	// work lands on Activity. The page keeps the tab it had, which a tap in Team must not.
	if e.BotID != "" && (e.StaffRecord == nil || botNamed(t.app, e.BotID).HomeSessionID == cmp.Or(r.Session.ID, e.SessionID, "none")) {
		t.app.Bots.ActiveTab.Set(state.BotTabMessages)
		t.app.Bots.SelectBot(e.BotID)
		return
	}
	switch {
	case ok && (r.Session.ID != "" || r.Workspace.ID != ""):
		t.app.Control.Open(r)
	case e.SessionID != "" && t.app.OpenSession(e.SessionID):
	default:
		navigation.Of(t.app.Shell).OpenContact(e.ID)
	}
}

// person is the row of the one with id.
func (t workTeam) person(cx *core.Scope, id string) core.Node {
	colors := phone.ColorsOf(cx)
	emp := t.keep(cx, func() string { return id })
	line := core.NewMemo(cx, func() teamLine { return t.line(cx, emp()) }).Get
	first := core.Untracked(cx, emp)
	testID := "team-person-" + id
	if first.StaffRecord == nil && first.BotID != "" && first.HostID == "" {
		testID = "bots-hub-row-" + botNamed(t.app, first.BotID).Handle
	}
	return orderui.WorkRow{
		TestID: testID,
		Avatar: phone.FaceAvatar{Size: phone.AvatarTeam, Face: func() string { return orderui.WorkFace(emp()) }, Badge: func() phone.Badge { return line().Badge }},
		Name:   func() string { return emp().Name },
		Detail: func() string { return line().Text },
		Label:  func() string { return emp().Name + ", " + line().Text },
		Tint: func() core.Color {
			switch l := line(); {
			case l.Waits:
				return colors.Waiting()
			case l.Failed:
				return colors.Danger()
			}
			return colors.Muted()
		},
		OnPress: func() { cx.Untrack(func() { t.open(emp()) }) },
	}
}

// keep reads the employee of id, and goes on with the one it had while a page or row on its way out has lost them.
func (t workTeam) keep(cx *core.Scope, id func() string) func() companydata.ControlEmployee {
	var kept companydata.ControlEmployee
	return core.NewMemoFunc(cx, func() companydata.ControlEmployee {
		if e, ok := t.desk.ByID()[id()]; ok {
			kept = e
		}
		return kept
	}, nil).Get
}

// PhoneTeamDetail is a page of the company's own, opened with ShellUIState.OpenPhoneDetail(navigation.PhoneTeamDetail, id). Every id it knows has its case here.
func PhoneTeamDetail(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio, id string) core.Node {
	t := workTeam{app: app, desk: s.Control, orders: s.Orders}
	if strings.HasPrefix(id, teamProjectPrefix) {
		return phone.ListPage(cx, func(cx *core.Scope) core.Node { return t.projectDetail(cx, strings.TrimPrefix(id, teamProjectPrefix)) })
	}
	switch id {
	case teamGroups:
		return phone.ListPage(cx, t.groups)
	case teamOperations:
		return phone.ListPage(cx, func(cx *core.Scope) core.Node { return s.Orders.Operations(cx, phone.Back(cx, app)) })
	}
	return phone.ListPage(cx, t.hire)
}

// groups are the chats several bots share.
func (t workTeam) groups(cx *core.Scope) core.Node {
	app, colors := t.app, phone.ColorsOf(cx)
	add := func() string { return locales.PhWorkNewGroup(cx) }
	away := func() bool { return !phone.Online(app) }
	list := phone.Column("team-group-list",
		core.EachFunc(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, state.EqualBotGroup, func(cx *core.Scope, g func() protocol.BotGroup, _ func() int) core.Node {
			active := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot { return app.Bots.GroupActiveSessions(g().ID) }, nil).Get
			members := func() []protocol.Bot {
				var out []protocol.Bot
				for _, id := range g().MemberBotIDs {
					if b := botNamed(app, id); b.Name != "" {
						out = append(out, b)
					}
				}
				return out
			}
			return orderui.WorkRow{
				TestID: "bots-hub-group-" + g().ID,
				Avatar: groupFaces(cx, app, phone.AvatarTeam, members, func() phone.Badge {
					if slices.ContainsFunc(active(), func(a protocol.SessionSnapshot) bool { return len(a.PendingPermissions) > 0 }) {
						return phone.Approve
					} else if len(active()) > 0 {
						return phone.Working
					}
					return phone.NoBadge
				}),
				Name: func() string { return g().Name },
				Detail: func() string {
					var names []string
					for _, b := range members() {
						names = append(names, b.Name)
					}
					return strings.Join(names, " · ")
				},
				Tint:    colors.Muted,
				OnPress: func() { app.Bots.SelectGroup(g().ID) },
			}
		}),
		core.Show{When: func() bool { return len(app.Bots.Groups.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.EmptyList(cx, lucide.MessageCircleMore, func() string { return locales.PhWorkGroups(cx) }, phone.Button{TestID: "team-first-group", Text: add, Disabled: away, OnPress: func() { app.Bots.NewBotGroupOpen.Set(true) }})
		}},
	)
	list.OnRefresh = app.Bots.Refresh
	return core.View{TestID: "team-groups-page", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhWorkGroups(cx) }, phone.Back(cx, app), phone.IconButton{TestID: "team-new-group", Icon: lucide.Plus, Tint: colors.Text, Label: add, Disabled: away, OnPress: func() { app.Bots.NewBotGroupOpen.Set(true) }}),
		phone.UnderBar(cx, list),
	}}
}

// groupFaces are the first two members of a group, one over the other.
func groupFaces(cx *core.Scope, app *state.AppState, size core.Points, members func() []protocol.Bot, badge func() phone.Badge) core.Node {
	small := size * 2 / 3
	ground := phone.ColorsOf(cx).Background
	face := func(i int, at core.Style) core.Node {
		return core.Show{When: func() bool { return len(members()) > i }, Then: func(cx *core.Scope) core.Node {
			a := phone.FaceAvatar{Size: small, Face: func() string {
				if m := members(); i < len(m) {
					return portraits.BotFace(app, m[i])
				}
				return portraits.BotFace(app, protocol.Bot{})
			}}
			if i > 0 {
				a.Badge = badge
			}
			return core.View{Style: core.Style{Position: core.Absolute, Padding: core.All(2), CornerRadius: small/2 + 2}.Merge(at), StyleFunc: theme.Filled(ground), Children: []core.Node{a}}
		}}
	}
	return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink}, Children: []core.Node{
		face(0, core.Style{Left: core.Pt(-2), Top: core.Pt(-2)}), face(1, core.Style{Right: core.Pt(-2), Bottom: core.Pt(-2)}),
	}}
}

// hire takes somebody new into a department.
func (t workTeam) hire(cx *core.Scope) core.Node {
	app, d, colors := t.app, t.desk.Deps, phone.ColorsOf(cx)
	level, room := core.NewSignal(cx, d.FloorIndex.GetUntracked()), core.NewSignal(cx, "product")
	look := core.NewSignal(cx, 0)
	name, skill, provider, model := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	colleagues := func() []protocol.StudioEmployee { return office.FloorStaff(d.Game.Staff.Get(), level.Get()) }
	core.Untracked(cx, func() bool { look.Set(protocol.DefaultStudioHireLook(room.Get(), colleagues())); return true })
	choosing := core.NewSignal(cx, false)
	off := func() bool {
		return !phone.Online(app) || d.Game.Busy.Get() || strings.TrimSpace(name.Get()) == "" || strings.TrimSpace(skill.Get()) == ""
	}
	back := phone.Back(cx, app)
	field := func(id string, label func(*core.Scope) string, value *core.Signal[string]) core.Node {
		text := func() string { return label(cx) }
		return phone.OrderField{TestID: id, Label: text, Value: value.Get, OnChange: value.Set}
	}
	// exact is for an ID that the computer reads, which the phone must not capitalize or correct.
	exact := func(id string, label func(*core.Scope) string, value *core.Signal[string]) core.Node {
		return phone.OrderField{TestID: id, Mono: true, Label: func() string { return label(cx) }, Value: value.Get, OnChange: value.Set}
	}
	faces := make([]core.Node, workLooks)
	for i := range faces {
		faces[i] = base.Button{TestID: "team-look-" + strconv.Itoa(i), LabelFunc: func() string { return locales.StudioLook(cx) + " " + strconv.Itoa(i+1) }, Selected: func() bool { return look.Get()%workLooks == i }, OnPress: func(core.PressEvent) { look.Set(i) },
			Style: core.Style{Padding: core.All(3), CornerRadius: 30, BorderWidth: 2, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				if look.Get()%workLooks == i {
					return core.Style{BorderColor: colors.AccentText()}
				}
				return core.Style{BorderColor: core.Transparent}
			}, Children: []core.Node{phone.FaceAvatar{Size: phone.AvatarRow, Face: func() string { return portraits.Face(protocol.StudioEmployee{Look: i}) }}}}
	}
	return core.View{TestID: "team-hire-page", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.PhWorkHire(cx) }, back, nil),
		phone.Foot(cx, nil, func(cx *core.Scope) core.Node {
			return phone.Column("team-hire-form",
				core.Scroll{Behavior: phone.Typing, Horizontal: true, HideIndicator: true, Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(8, phone.Inset-5)}, Children: faces}}},
				phone.Pad(14, field("studio-name", locales.StudioPersonName, name), field("studio-skill", locales.StudioSkill, skill)),
				core.View{Style: core.Style{Height: core.Pt(18)}},
				phone.Card(cx, "", phone.ActionRow{TestID: "team-hire-room", Icon: lucide.Building, Text: func() string { return locales.PhWorkDepartment(cx) }, Value: func() string { return t.desk.Place(room.Get(), level.Get()) }, Push: true, OnPress: func() { choosing.Set(true) }}),
				core.View{Style: core.Style{Height: core.Pt(18)}},
				phone.Pad(14, exact("studio-worker-provider", locales.StudioWorkerProvider, provider), exact("studio-worker-model", locales.StudioWorkerModel, model)),
			)
		}, phone.Dock(cx, phone.Button{TestID: "studio-save-employee", Kind: phone.Primary, Grow: true, Text: func() string { return locales.PhWorkHire(cx) }, Busy: d.Game.Busy.Get, Disabled: off, OnPress: func() {
			at := level.GetUntracked()
			d.Game.Employ(protocol.StudioEmployee{Level: at, Upper: at > 0, Room: room.GetUntracked(), Look: look.GetUntracked(), Name: strings.TrimSpace(name.GetUntracked()), Skill: strings.TrimSpace(skill.GetUntracked()), Provider: strings.TrimSpace(provider.GetUntracked()), Model: strings.TrimSpace(model.GetUntracked())}, func(protocol.StudioEmployee) {
				cx.PlayHaptic(core.HapticSuccess)
				// The user may be on another page by then.
				if core.Untracked(cx, navigation.Of(app.Shell).PhoneTop).Same(navigation.PhoneRoute{Page: navigation.PhoneTeamDetail, ID: teamHire}) {
					back()
				}
			})
		}})),
		t.desk.RoomSheet(cx, "team-hire-rooms", choosing, func() string { return locales.PhWorkDepartment(cx) }, level, room, nil),
	}}
}
