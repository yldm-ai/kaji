package navigation

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// Stack owns the tabs and page history for one running shell.
type Stack struct {
	app *state.AppState
	// tabs are the root pages that the client has. The app starts on the first one, and back leads to it.
	tabs []MobileTab
	// MoreOpen shows the compact layout's settings list (OpenSettings).
	MoreOpen *core.Signal[bool]
	// StudioOrder is the mission whose page shows while the orders do, or "" for their list.
	StudioOrder *core.Signal[string]
	// ComposeOpen shows the page of the tab bar's compose key, which starts with what ComposeTo names.
	ComposeOpen *core.Signal[bool]
	ComposeTo   *core.Signal[ComposeTarget]
	// ComposerHeight keeps notices above the visible conversation input.
	ComposerHeight *core.Signal[core.Points]
	// ComposeFoot does the same on the page of a new conversation, which lies over the others.
	ComposeFoot *core.Signal[core.Points]
	// ComposeDictate has that page start listening once it is known who the text goes to.
	ComposeDictate *core.Signal[bool]
	// StaffID is the contact whose page shows under NavStudio in the compact layout (OpenContact), "" for none.
	StaffID *core.Signal[string]
	// PhoneColumns is set while the compact layout is wide enough to keep the tabs beside the pages they push.
	PhoneColumns *core.Signal[bool]
	// ListHidden puts the tabs beside an open page away, and ListWidth is how wide the user made them, 0 for what the window gives them. Both last beyond this launch.
	ListHidden *core.Persisted[bool]
	ListWidth  *core.Persisted[float64]
	// phoneTab, phoneRoutes and phoneDetail are the compact layout's root tab, the pages over it and the detail page on top (watchPhone). phoneTab tells of the tab chosen again too, which scrolls its page to the top.
	phoneTab    *core.Signal[MobileTab]
	phoneRoutes *core.Signal[[]PhoneRoute]
	phoneDetail *core.Signal[PhoneRoute]
	// SessionsFilter is what PhoneSessions shows. The page is built anew when a session of another computer was opened from it, and comes back with the same filter. OpenSessions starts with the first one.
	SessionsFilter *core.Signal[state.SessionCategory]
	// FindInThread asks the compact layout's conversation to open its search, once it is the page on top.
	FindInThread *core.Signal[bool]
}

// Mount installs the stack before the shell builds any pages. tabs are those of the client, all of them when none are given.
func Mount(app *state.AppState, tabs ...MobileTab) *Stack {
	if app.Shell.Pages != nil {
		return Of(app.Shell)
	}
	if len(tabs) == 0 {
		tabs = []MobileTab{MobileTabTeam, MobileTabControl, MobileTabSpaces, MobileTabHosts}
	}
	cx := app.Scope
	sh := &Stack{
		app:            app,
		tabs:           tabs,
		MoreOpen:       core.NewSignal(cx, false),
		StudioOrder:    core.NewSignal(cx, ""),
		ComposerHeight: core.NewSignal(cx, core.Points(0)),
		ComposeFoot:    core.NewSignal(cx, core.Points(0)),
		ComposeOpen:    core.NewSignal(cx, false),
		StaffID:        core.NewSignal(cx, ""),
		ComposeTo:      core.NewSignal(cx, ComposeTarget{}),
		ComposeDictate: core.NewSignal(cx, false),
		phoneTab:       core.NewSignalFunc(cx, tabs[0], nil),
		PhoneColumns:   core.NewSignal(cx, false),
		ListHidden:     core.NewPersisted(cx, "kaji.phoneListHidden", false, core.PersistOptions{}),
		ListWidth:      core.NewPersisted(cx, "kaji.phoneListWidth", 0.0, core.PersistOptions{}),
		phoneRoutes:    core.NewSignalFunc(cx, []PhoneRoute(nil), slices.Equal[[]PhoneRoute]),
		SessionsFilter: core.NewSignal(cx, state.SessionCategories[0]),
		FindInThread:   core.NewSignal(cx, false),
		phoneDetail:    core.NewSignal(cx, PhoneRoute{}),
	}
	app.Shell.Pages = sh
	app.SinglePane.Set(true)
	sh.watchPhone(cx)
	return sh
}

// Of returns the navigation mounted by the root of this shell.
func Of(shell *state.ShellUIState) *Stack { return shell.Pages.(*Stack) }

func (sh *Stack) Position() state.PagePosition {
	top := sh.PhoneTop()
	return state.PagePosition{Tab: string(sh.MobileTab()), Page: string(top.Page), ID: top.ID, Detail: top.part}
}

func (sh *Stack) HasWorkspace() bool {
	return slices.ContainsFunc(sh.PhoneRoutes(), PhoneRoute.ofWorkspace)
}

func (sh *Stack) CloseCompose() { sh.ComposeOpen.Set(false) }

func (sh *Stack) Compose(dictate bool) {
	sh.app.Scope.Batch(func() {
		sh.OpenCompose(ComposeTarget{})
		sh.ComposeDictate.Set(dictate)
	})
}

// The compact (phone) layout: four root tabs, Control, Spaces, Hosts and Team, and a stack of pages pushed over them. The pages follow the signals the rest of the app navigates with (ActiveNav, SelectedWorkspaceID, ActivePane and the ones below), so a notification, a link or a shortcut opens its page without knowing about the stack. Back only navigates; no session stops.

// MobileTab is a root page of the compact layout.
type MobileTab string

const (
	// MobileTabControl is the list of everything that works for the user, across all projects.
	MobileTabControl MobileTab = "control"
	// MobileTabSpaces is the workspace list: the sidebar, which the compact layout shows while SidebarOpen.
	MobileTabSpaces MobileTab = "spaces"
	// MobileTabHosts is every computer with its live load.
	MobileTabHosts MobileTab = "hosts"
	// MobileTabTeam is the staff, the bots and the bot groups.
	MobileTabTeam MobileTab = "team"
)

// PhonePage is a page pushed over the root tabs.
type PhonePage string

const (
	// PhoneThread is the conversation of the selected workspace. It has no ID: the page stays while another workspace is selected.
	PhoneThread PhonePage = "thread"
	// PhonePane is one of the workspace's tools; ID is its state.PaneKind.
	PhonePane PhonePage = "pane"
	// PhoneContact is who does the work: ID is an employee's, or a workspace's under state.WorkspaceContact.
	PhoneContact PhonePage = "contact"
	// PhoneOrders lists the company's missions, and PhoneOrder is the one with ID.
	PhoneOrders PhonePage = "orders"
	PhoneOrder  PhonePage = "order"
	// PhoneBot and PhoneGroup are a bot and a bot group.
	PhoneBot   PhonePage = "bot"
	PhoneGroup PhonePage = "group"
	// PhoneSettings is the settings list, PhoneSettingsPage the section of SettingsSections with ID, and PhoneSection the screen of the state.NavSection ID: projects, automations or the fleet.
	PhoneSettings     PhonePage = "settings"
	PhoneSettingsPage PhonePage = "settings-page"
	PhoneSection      PhonePage = "section"
	PhoneUsage        PhonePage = "usage"
	// PhoneHost is the load of the state.Node with ID, and PhoneNotifications what tells the user that a session waits. PhoneSessions is the history of workspace ID on this host, or all computers when ID is empty. OpenPhoneDetail pushes them.
	PhoneHost          PhonePage = "host"
	PhoneNotifications PhonePage = "notifications"
	PhoneSessions      PhonePage = "sessions"
	// PhoneTasks is the task board of the fleet.
	PhoneTasks PhonePage = "tasks"
	// These are pages with an ID of their own making, pushed by OpenPhoneDetail over the page that opens them.
	PhoneThreadDetail   PhonePage = "thread-detail"
	PhoneTeamDetail     PhonePage = "team-detail"
	PhoneSettingsDetail PhonePage = "settings-detail"
)

// phonePanes are the tools a phone has a page for: what it takes to see the work and approve it. Whatever opens another one, such as the notification of a terminal, shows the conversation of its workspace.
var phonePanes = []state.PaneKind{state.PaneDiff, state.PaneGit, state.PaneEditor, state.PaneBrowser, state.PaneDeploy, state.PaneCanvas}

// HasPane reports whether k can be opened on the stack.
func (sh *Stack) HasPane(k state.PaneKind) bool {
	return k == state.PaneChat || slices.Contains(phonePanes, k)
}

// PhoneRoute is a page of the stack.
type PhoneRoute struct {
	Page PhonePage
	ID   string
	// part is whether the page showed one of its details in its list's place (DetailOpen) when another page covered it.
	part bool
}

// Same reports whether r and o are the same page.
func (r PhoneRoute) Same(o PhoneRoute) bool { return r.Page == o.Page && r.ID == o.ID }

// overlay reports whether r says nothing about where ActiveNav is: it lies over any page, as does every page that only one client has.
func (r PhoneRoute) overlay() bool {
	switch r.Page {
	case "", PhoneThread, PhonePane, PhoneContact, PhoneOrders, PhoneOrder, PhoneBot, PhoneGroup, PhoneSettingsPage, PhoneSection:
		return false
	}
	return true
}

// ofWorkspace reports whether r shows the selected workspace.
func (r PhoneRoute) ofWorkspace() bool {
	return r.Page == PhoneThread || r.Page == PhonePane || r.Page == PhoneThreadDetail
}

// ofHost reports whether r shows something of the active host, which another host does not have.
func (r PhoneRoute) ofHost() bool {
	switch r.Page {
	case PhoneSessions:
		return r.ID != ""
	case PhoneContact, PhoneOrders, PhoneOrder, PhoneBot, PhoneGroup, PhoneTeamDetail:
		return true
	}
	return false
}

// MoreDestinations are the screens the settings list opens.
var MoreDestinations = []state.NavSection{state.NavFleet, state.NavAutomations, state.NavProjects, state.NavSettings}

func isMoreDestination(nav state.NavSection) bool {
	return slices.Contains(MoreDestinations, nav.Canonical())
}

// ComposeTarget is who and what a new conversation starts with; an empty field leaves the choice to the page.
type ComposeTarget struct {
	BotID, Staff, Provider, Project string
}

// phonePlace is where the navigation signals say the compact layout is.
type phonePlace struct {
	under               PhoneRoute // the page ActiveNav shows, the zero route for a root tab
	spaces, more, usage bool       // SidebarOpen, MoreOpen and UsageOpen, which lie over it
	detail              PhoneRoute // the detail page over it
	part                bool       // DetailOpen
	// Why a root tab shows: Home or the bots are open, or the workspace that was open is gone.
	home, bots, noWorkspace bool
	compact                 bool
}

func (sh *Stack) place() phonePlace {
	app := sh.app
	p := phonePlace{compact: app.SinglePane.Get(), spaces: app.SidebarOpen.Get(), more: sh.MoreOpen.Get(), usage: app.UsageOpen.Get(), detail: sh.phoneDetail.Get(), part: sh.app.Shell.DetailOpen.Get()}
	nav, part := app.ActiveNav.Get().Canonical(), p.part
	switch {
	case nav == state.NavWorkspace && app.SelectedWorkspaceID.Get() == "":
		p.noWorkspace = true
	case nav == state.NavWorkspace:
		p.under = PhoneRoute{Page: PhoneThread}
		if pane := app.ActivePane.Get(); slices.Contains(phonePanes, pane) {
			p.under = PhoneRoute{Page: PhonePane, ID: string(pane)}
		}
	case nav == state.NavStudio && part:
		if id := sh.StudioOrder.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneOrder, ID: id}
		} else {
			p.under = PhoneRoute{Page: PhoneOrders}
		}
	case nav == state.NavStudio:
		if id := sh.StaffID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneContact, ID: id}
		}
	case nav == state.NavBotHub:
		p.bots = true
		if id := app.Bots.SelectedBotID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneBot, ID: id}
		} else if id := app.Bots.SelectedGroupID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneGroup, ID: id}
		}
	case nav == state.NavSettings && part:
		p.under = PhoneRoute{Page: PhoneSettingsPage, ID: app.SettingsSection.Get()}
	case nav == state.NavSettings:
		p.under = PhoneRoute{Page: PhoneSettings}
	case isMoreDestination(nav):
		p.under = PhoneRoute{Page: PhoneSection, ID: string(nav)}
	default:
		p.home = true
	}
	return p
}

// top is the page p shows, the zero route for a root tab.
func (p phonePlace) top() PhoneRoute {
	switch {
	case p.spaces:
		return PhoneRoute{}
	case p.detail.Page != "":
		return p.detail
	case p.usage:
		return PhoneRoute{Page: PhoneUsage}
	case p.more:
		return PhoneRoute{Page: PhoneSettings}
	}
	return p.under
}

// watchPhone keeps the stack in step with the signals: a page that is in it already shows again without what lies over it, and any other goes on top.
func (sh *Stack) watchPhone(cx *core.Scope) {
	app := sh.app
	var last phonePlace
	cx.Effect(func() {
		p := sh.place()
		cx.Untrack(func() {
			was := last
			last = p
			if !p.compact {
				sh.setRoutes(nil)
				return
			}
			// What opens over the Spaces tab lies over the list as over any page.
			if p.spaces && was.spaces && (p.more && !was.more || p.usage && !was.usage || p.detail.Page != "" && !p.detail.Same(was.detail)) {
				app.SidebarOpen.Set(false)
				return
			}
			moved := !p.under.Same(was.under)
			if moved && p.under.Page != "" {
				// What lay over the page the app has just left goes with it.
				stale := false
				cx.Batch(func() {
					for _, over := range []struct {
						on  bool
						off func()
					}{
						{p.spaces && was.spaces, func() { app.SidebarOpen.Set(false) }},
						{p.more && was.more, func() { sh.MoreOpen.Set(false) }},
						{p.usage && was.usage, func() { app.UsageOpen.Set(false) }},
						{p.detail.Page != "" && p.detail.Same(was.detail), func() { sh.phoneDetail.Set(PhoneRoute{}) }},
					} {
						if over.on {
							stale = true
							over.off()
						}
					}
				})
				if stale {
					// The writes run this again with the place they leave, which still has to count as new.
					last.under = was.under
					return
				}
			}
			routes, top := sh.phoneRoutes.Get(), p.top()
			switch {
			case top.Page == "" && p.noWorkspace && !p.spaces && len(routes) > 0:
				// The workspace is gone, and with it the pages that showed it.
				for len(routes) > 0 && routes[len(routes)-1].ofWorkspace() {
					routes = routes[:len(routes)-1]
				}
				sh.showRoutes(routes)
			case top.Page == "":
				tab := sh.phoneTab.Get()
				switch {
				case p.spaces:
					tab = MobileTabSpaces
				case p.bots:
					tab = MobileTabTeam
				case p.home, p.noWorkspace, tab == MobileTabSpaces:
					tab = MobileTabControl
				}
				sh.phoneTab.Set(sh.own(tab))
				sh.setRoutes(nil)
			case len(routes) > 0 && routes[len(routes)-1].Same(top):
			default:
				if top.overlay() && moved && p.under.Page != "" {
					routes = visit(routes, p.under)
				}
				if n := len(routes); n > 0 {
					routes = slices.Clone(routes)
					routes[n-1].part = was.under.Page == PhoneSection && routes[n-1].Same(was.under) && was.part
				}
				sh.setRoutes(visit(routes, top))
			}
		})
	})
	first := true
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(func() {
			if first {
				first = false
				return
			}
			if !app.SinglePane.Get() {
				return
			}
			routes := sh.phoneRoutes.Get()
			if i := slices.IndexFunc(routes, PhoneRoute.ofHost); i >= 0 {
				sh.showRoutes(routes[:i])
			}
		})
	})
}

// visit is routes with r on top: what lay over it goes when it is there already. A conversation takes the place of the tools it is opened from, and an order that of the order it goes on from.
func visit(routes []PhoneRoute, r PhoneRoute) []PhoneRoute {
	if i := slices.IndexFunc(routes, r.Same); i >= 0 {
		return routes[:i+1]
	}
	for n := len(routes); n > 0 && (r.Page == PhoneThread && routes[n-1].ofWorkspace() || r.Page == PhoneOrder && routes[n-1].Page == PhoneOrder); n = len(routes) {
		routes = routes[:n-1]
	}
	return append(slices.Clone(routes), r)
}

func (sh *Stack) setRoutes(routes []PhoneRoute) { sh.phoneRoutes.Set(routes) }

// showRoutes makes routes the stack and has the signals say so.
func (sh *Stack) showRoutes(routes []PhoneRoute) {
	app := sh.app
	var top, under PhoneRoute
	if n := len(routes); n > 0 {
		top = routes[n-1]
	}
	for i := len(routes) - 1; i >= 0; i-- {
		if !routes[i].overlay() {
			under = routes[i]
			break
		}
	}
	app.Scope.Batch(func() {
		sh.setRoutes(routes)
		app.SidebarOpen.Set(top.Page == "" && sh.phoneTab.GetUntracked() == MobileTabSpaces)
		sh.MoreOpen.Set(top.Page == PhoneSettings)
		app.UsageOpen.Set(top.Page == PhoneUsage)
		sh.phoneDetail.Set(PhoneRoute{})
		if top.overlay() && top.Page != PhoneSettings && top.Page != PhoneUsage {
			sh.phoneDetail.Set(top)
		}
		sh.app.Shell.DetailOpen.Set(under.part)
		app.ActivePane.Set(state.PaneChat)
		switch under.Page {
		case PhoneThread:
			app.ActiveNav.Set(state.NavWorkspace)
		case PhonePane:
			app.ActivePane.Set(state.PaneKind(under.ID))
			app.ActiveNav.Set(state.NavWorkspace)
		case PhoneContact:
			sh.StaffID.Set(under.ID)
			app.ActiveNav.Set(state.NavStudio)
		case PhoneOrders, PhoneOrder:
			sh.StudioOrder.Set(under.ID)
			sh.app.Shell.DetailOpen.Set(true)
			app.ActiveNav.Set(state.NavStudio)
		case PhoneBot, PhoneGroup:
			b := app.Bots
			switch bot, group := b.SelectedBotID.GetUntracked(), b.SelectedGroupID.GetUntracked(); {
			case under.Page == PhoneBot && bot != under.ID:
				b.SelectBot(under.ID)
			case under.Page == PhoneGroup && (bot != "" || group != under.ID):
				tab := b.ActiveGroupTab.GetUntracked()
				b.SelectGroup(under.ID)
				b.ActiveGroupTab.Set(tab)
			}
			app.ActiveNav.Set(state.NavBotHub)
		case PhoneSettingsPage:
			app.SettingsSection.Set(under.ID)
			sh.app.Shell.DetailOpen.Set(true)
			app.ActiveNav.Set(state.NavSettings)
		case PhoneSection:
			app.ActiveNav.Set(state.NavSection(under.ID))
		default:
			sh.StaffID.Set("")
			sh.StudioOrder.Set("")
			app.Bots.SelectedBotID.Set("")
			app.Bots.SelectedGroupID.Set("")
			app.ActiveNav.Set(state.NavStudio)
		}
	})
}

// LeaveHostPages closes what shows something of the active host, and what lies over it, before the app goes to another one.
func (sh *Stack) LeaveHostPages() {
	if !sh.app.SinglePane.GetUntracked() {
		return
	}
	routes := sh.phoneRoutes.GetUntracked()
	if i := slices.IndexFunc(routes, func(r PhoneRoute) bool { return r.ofHost() || r.ofWorkspace() }); i >= 0 {
		sh.showRoutes(routes[:i])
	}
}

// OpenSessions opens the list of every session, at those that go on.
func (sh *Stack) OpenSessions() {
	sh.SessionsFilter.Set(state.SessionCategories[0])
	sh.OpenPhoneDetail(PhoneSessions, "")
}

// PhoneRoutes are the pages over the root tab, the lowest first (tracked).
func (sh *Stack) PhoneRoutes() []PhoneRoute { return sh.phoneRoutes.Get() }

// PhoneTop is the page on top, the zero route while a root tab shows (tracked).
func (sh *Stack) PhoneTop() PhoneRoute {
	if routes := sh.phoneRoutes.Get(); len(routes) > 0 {
		return routes[len(routes)-1]
	}
	return PhoneRoute{}
}

// MobileWorkspaceShown reports whether the selected workspace fills the compact layout: its conversation, or one of its tools (tracked).
func (sh *Stack) MobileWorkspaceShown() bool { return sh.PhoneTop().ofWorkspace() }

// MobileTab is the root tab the compact layout shows, or has under the pages pushed over it (tracked).
func (sh *Stack) MobileTab() MobileTab { return sh.phoneTab.Get() }

// PhoneShows reports whether page id stands beside the tabs, whose list then marks its row (tracked). For PhoneThread id is the workspace.
func (sh *Stack) PhoneShows(page PhonePage, id string) bool {
	switch {
	case !sh.PhoneColumns.Get():
		return false
	case page == PhoneThread:
		return sh.app.SelectedWorkspaceID.Get() == id && slices.ContainsFunc(sh.phoneRoutes.Get(), PhoneRoute.ofWorkspace)
	}
	return slices.ContainsFunc(sh.phoneRoutes.Get(), func(r PhoneRoute) bool { return r.Page == page && r.ID == id })
}

// TabsShown reports whether the root page of the tab is on the screen: no page lies over it, or it stands beside them and is not put away (tracked).
func (sh *Stack) TabsShown() bool {
	return len(sh.phoneRoutes.Get()) == 0 || sh.PhoneColumns.Get() && !sh.ListHidden.Get()
}

// ToggleList puts the tabs beside an open page away or brings them back, and reports false where they do not stand beside one.
func (sh *Stack) ToggleList() bool {
	if !sh.PhoneColumns.GetUntracked() || len(sh.phoneRoutes.GetUntracked()) == 0 {
		return false
	}
	_ = sh.ListHidden.Set(!sh.ListHidden.GetUntracked())
	return true
}

// own is tab where the client has it, and the client's first tab where it does not.
func (sh *Stack) own(tab MobileTab) MobileTab {
	if slices.Contains(sh.tabs, tab) {
		return tab
	}
	return sh.tabs[0]
}

// SelectMobileTab shows tab's root page, without anything that lay over it. In two columns the pages stand beside the tabs and stay, and tabs that were put away come back.
func (sh *Stack) SelectMobileTab(tab MobileTab) {
	sh.phoneTab.Set(sh.own(tab))
	if sh.PhoneColumns.GetUntracked() && len(sh.phoneRoutes.GetUntracked()) > 0 {
		_ = sh.ListHidden.Set(false)
		return
	}
	sh.showRoutes(nil)
}

// OpenSettings opens the settings list over the page that shows.
func (sh *Stack) OpenSettings() { sh.MoreOpen.Set(true) }

// OpenMoreDestination opens one of MoreDestinations.
func (sh *Stack) OpenMoreDestination(nav state.NavSection) {
	sh.app.Scope.Batch(func() {
		sh.LeaveOverlays()
		sh.app.Shell.DetailOpen.Set(false)
		sh.app.ActiveNav.Set(nav)
	})
}

// OpenStudioOrders opens the company: its office on a wide window, its orders in the compact layout, or the mission StudioOrder names.
func (sh *Stack) OpenStudioOrders() {
	sh.app.Scope.Batch(func() {
		if sh.app.SinglePane.GetUntracked() {
			sh.LeaveOverlays()
			sh.app.Shell.DetailOpen.Set(true)
		}
		sh.app.ActiveNav.Set(state.NavStudio)
	})
}

// OpenStudioOrder opens the page of mission id in the compact layout.
func (sh *Stack) OpenStudioOrder(id string) {
	sh.app.Scope.Batch(func() {
		sh.StudioOrder.Set(id)
		sh.OpenStudioOrders()
	})
}

// OpenContact opens the page of employee id, or of the workspace id stands for (state.WorkspaceContact).
func (sh *Stack) OpenContact(id string) {
	sh.app.Scope.Batch(func() {
		sh.LeaveOverlays()
		sh.app.Shell.DetailOpen.Set(false)
		sh.StaffID.Set(id)
		sh.app.ActiveNav.Set(state.NavStudio)
	})
}

// OpenPhoneDetail pushes page, one of the detail pages, with id over the page that shows.
func (sh *Stack) OpenPhoneDetail(page PhonePage, id string) {
	sh.phoneDetail.Set(PhoneRoute{Page: page, ID: id})
}

// OpenCompose opens the page that starts a conversation, with to filled in.
func (sh *Stack) OpenCompose(to ComposeTarget) {
	sh.app.Scope.Batch(func() {
		sh.ComposeTo.Set(to)
		sh.ComposeOpen.Set(true)
	})
}

// LeaveOverlays closes what lies over the page ActiveNav shows, for one that is about to open.
func (sh *Stack) LeaveOverlays() {
	if sh.PhoneColumns.GetUntracked() {
		// There the page of a new conversation is in the place of the one that opens. It keeps its text.
		sh.CloseCompose()
	}
	if !sh.app.SinglePane.GetUntracked() {
		sh.MoreOpen.Set(false)
		return
	}
	sh.app.SidebarOpen.Set(false)
	sh.MoreOpen.Set(false)
	sh.app.UsageOpen.Set(false)
	sh.phoneDetail.Set(PhoneRoute{})
}

// MobileBackTakes reports whether back has a tab to go to in the compact layout: the pages over a tab are the stack's to leave (PhonePopped), and in the first tab back is the system's.
func (sh *Stack) MobileBackTakes() bool {
	return core.Untracked(sh.app.Scope, func() bool { return len(sh.phoneRoutes.Get()) == 0 && sh.phoneTab.Get() != sh.tabs[0] })
}

// PhonePartOpen reports whether the page on top shows a detail in its list's place, which back closes first (tracked).
func (sh *Stack) PhonePartOpen() bool {
	return sh.PhoneTop().Page == PhoneSection && sh.app.Shell.DetailOpen.Get()
}

// MobileBack leaves the page on top, or a tab for the first one, and reports whether there was anything to leave.
func (sh *Stack) MobileBack() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		routes := sh.phoneRoutes.Get()
		switch {
		case sh.PhonePartOpen():
			sh.app.Shell.DetailOpen.Set(false)
		case len(routes) > 0:
			sh.showRoutes(routes[:len(routes)-1])
		case sh.phoneTab.Get() != sh.tabs[0]:
			sh.SelectMobileTab(sh.tabs[0])
		default:
			return false
		}
		return true
	})
}

// PhonePopped tells the stack that r has left the screen by the system's own back or edge swipe.
func (sh *Stack) PhonePopped(r PhoneRoute) {
	routes := sh.phoneRoutes.GetUntracked()
	if i := slices.IndexFunc(routes, r.Same); i >= 0 {
		sh.showRoutes(routes[:i])
	}
}

// HomeSections lays sections out for the compact layout, which has no section to open: every one shows its rows, and finished work comes before failures. toggled is what the user toggled, returned with every section open.
func (sh *Stack) HomeSections(sections []state.SidebarSection, toggled []string) ([]state.SidebarSection, []string) {
	open := slices.DeleteFunc(slices.Clone(toggled), func(key string) bool { return slices.Contains(state.HomeSectionOrder, key) })
	open = append(open, state.HomeWorking, state.HomeSnoozed)
	out := slices.Clone(sections)
	failed := slices.IndexFunc(out, func(sec state.SidebarSection) bool { return sec.Key == state.HomeFailed })
	ready := slices.IndexFunc(out, func(sec state.SidebarSection) bool { return sec.Key == state.HomeReady })
	if failed >= 0 && ready > failed {
		sec := out[ready]
		out = slices.Insert(slices.Delete(out, ready, ready+1), failed, sec)
	}
	return out, open
}
