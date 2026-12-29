package navigation_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// newAppState is the part of the app's state that the tabs and pages follow, with no page stack.
func newAppState(t *testing.T) *state.AppState {
	t.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	return &state.AppState{
		Scope:               cx,
		ActiveNav:           core.NewSignal(cx, state.NavStudio),
		ActivePane:          core.NewSignal(cx, state.PaneChat),
		ActiveHostID:        core.NewSignal(cx, "local"),
		SelectedWorkspaceID: core.NewSignal(cx, ""),
		SettingsSection:     core.NewSignal(cx, state.SettingsGeneral),
		SettingsHighlight:   core.NewSignal(cx, ""),
		SidebarOpen:         core.NewSignal(cx, false),
		UsageOpen:           core.NewSignal(cx, false),
		SinglePane:          core.NewSignal(cx, false),
		Bots:                &state.BotsState{SelectedBotID: core.NewSignal(cx, ""), SelectedGroupID: core.NewSignal(cx, "")},
		Shell:               &state.ShellUIState{DetailOpen: core.NewSignal(cx, false)},
	}
}

// newMobileTestState is a phone that shows Activity.
func newMobileTestState(t *testing.T) *state.AppState {
	s := newAppState(t)
	navigation.Mount(s).SelectMobileTab(navigation.MobileTabControl)
	return s
}

// wantPhone checks the tab, and the pages over it as "page" or "page/ID".
func wantPhone(t *testing.T, s *state.AppState, step string, tab navigation.MobileTab, pages ...string) {
	t.Helper()
	if got := core.Untracked(s.Scope, navigation.Of(s.Shell).MobileTab); got != tab {
		t.Fatalf("%s: tab = %q, want %q", step, got, tab)
	}
	var got []string
	for _, r := range core.Untracked(s.Scope, navigation.Of(s.Shell).PhoneRoutes) {
		name := string(r.Page)
		if r.ID != "" {
			name += "/" + r.ID
		}
		got = append(got, name)
	}
	if !slices.Equal(got, pages) {
		t.Fatalf("%s: pages = %v, want %v", step, got, pages)
	}
}

// openWorkspace is what choosing a row does.
func openWorkspace(s *state.AppState, id string) {
	s.Scope.Batch(func() {
		s.SelectedWorkspaceID.Set(id)
		s.ActivePane.Set(state.PaneChat)
		s.ActiveNav.Set(state.NavWorkspace)
	})
}

func back(t *testing.T, s *state.AppState) {
	t.Helper()
	if !navigation.Of(s.Shell).MobileBack() {
		t.Fatal("back should have gone somewhere")
	}
}

func TestPhoneBackReturnsToWhereAPageWasOpened(t *testing.T) {
	s := newAppState(t)
	sh := navigation.Mount(s)
	wantPhone(t, s, "launch", navigation.MobileTabTeam)
	if sh.MobileBackTakes() || sh.MobileBack() {
		t.Fatal("back in Team should be left to the system")
	}
	sh.SelectMobileTab(navigation.MobileTabControl)

	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a conversation", navigation.MobileTabControl, "thread")
	if !core.Untracked(s.Scope, sh.MobileWorkspaceShown) {
		t.Fatal("the workspace should fill the screen")
	}
	if sh.MobileBackTakes() {
		t.Fatal("a page over the tab is the stack's to leave, not the root handler's")
	}
	back(t, s)
	wantPhone(t, s, "back from the conversation", navigation.MobileTabControl)
	if s.ActiveNav.GetUntracked() != state.NavStudio {
		t.Fatalf("nav = %q, want the control room's, so nothing takes the conversation for open", s.ActiveNav.GetUntracked())
	}

	// From Spaces a workspace closes the list, and back opens it again.
	sh.SelectMobileTab(navigation.MobileTabSpaces)
	wantPhone(t, s, "Spaces", navigation.MobileTabSpaces)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("Spaces is the sidebar's list")
	}
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "open from Spaces", navigation.MobileTabSpaces, "thread")
	if s.SidebarOpen.GetUntracked() {
		t.Fatal("the conversation should close the list")
	}
	back(t, s)
	wantPhone(t, s, "back to Spaces", navigation.MobileTabSpaces)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("back should open the list again")
	}
	if !sh.MobileBackTakes() {
		t.Fatal("back on Spaces should go to Team")
	}
	back(t, s)
	wantPhone(t, s, "back from Spaces", navigation.MobileTabTeam)
}

func TestPhonePanesStackOverTheirConversation(t *testing.T) {
	s := newMobileTestState(t)
	openWorkspace(s, "ws-1")
	s.ActivePane.Set(state.PaneDiff)
	s.ActivePane.Set(state.PaneGit)
	wantPhone(t, s, "two tools", navigation.MobileTabControl, "thread", "pane/diff", "pane/git")
	back(t, s)
	wantPhone(t, s, "back from the commits", navigation.MobileTabControl, "thread", "pane/diff")
	if s.ActivePane.GetUntracked() != state.PaneDiff {
		t.Fatalf("pane = %q, want the diff", s.ActivePane.GetUntracked())
	}
	// A side chat opens in the conversation, which is there already.
	s.ActivePane.Set(state.PaneSideChat)
	wantPhone(t, s, "a side chat", navigation.MobileTabControl, "thread")

	// Another workspace takes the place of the one that shows.
	s.ActivePane.Set(state.PaneEditor)
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "the next conversation", navigation.MobileTabControl, "thread")

	// A workspace that is archived takes its pages along.
	s.ActivePane.Set(state.PaneEditor)
	s.SelectedWorkspaceID.Set("")
	wantPhone(t, s, "the workspace is gone", navigation.MobileTabControl)
}

// TestPhoneShowsTheConversationForADesktopTool opens the tools a phone has no page for, as a terminal's notification and a layout kept from the desktop do.
func TestPhoneShowsTheConversationForADesktopTool(t *testing.T) {
	s := newMobileTestState(t)
	for _, k := range []state.PaneKind{state.PaneTerminal, state.PaneScripts, state.PaneDesign, state.PaneRepository} {
		if s.HasPane(k) {
			t.Errorf("a phone offers %s", k)
		}
		openWorkspace(s, "ws-1")
		s.ActivePane.Set(k)
		wantPhone(t, s, string(k), navigation.MobileTabControl, "thread")
	}
	s.ActivePane.Set(state.PaneEditor)
	wantPhone(t, s, "the files", navigation.MobileTabControl, "thread", "pane/editor")
	s.SinglePane.Set(false)
	if !s.HasPane(state.PaneTerminal) {
		t.Error("the desktop has no terminal")
	}
}

func TestPhonePaneOpenedFromAContact(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	sh.SelectMobileTab(navigation.MobileTabTeam)
	sh.OpenContact(state.WorkspaceContact("ws-1"))
	wantPhone(t, s, "a contact", navigation.MobileTabTeam, "contact/workspace:ws-1")
	if ws, ok := state.ContactWorkspace(navigation.Of(s.Shell).StaffID.GetUntracked()); !ok || ws != "ws-1" {
		t.Fatalf("contact workspace = %q, %v", ws, ok)
	}
	s.Scope.Batch(func() {
		s.SelectedWorkspaceID.Set("ws-1")
		s.ActivePane.Set(state.PaneEditor)
		s.ActiveNav.Set(state.NavWorkspace)
	})
	wantPhone(t, s, "its files, without the conversation", navigation.MobileTabTeam, "contact/workspace:ws-1", "pane/editor")
	// The conversation takes the files' place, so back leads to the contact.
	s.ActivePane.Set(state.PaneChat)
	wantPhone(t, s, "the conversation from the files", navigation.MobileTabTeam, "contact/workspace:ws-1", "thread")
	back(t, s)
	wantPhone(t, s, "back to the contact", navigation.MobileTabTeam, "contact/workspace:ws-1")
	// The same workspace opens again, although nothing but the page changes.
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "the conversation again", navigation.MobileTabTeam, "contact/workspace:ws-1", "thread")
	sh.OpenContact(state.WorkspaceContact("ws-1"))
	wantPhone(t, s, "the header leads back to the contact", navigation.MobileTabTeam, "contact/workspace:ws-1")
	back(t, s)
	wantPhone(t, s, "the team", navigation.MobileTabTeam)
}

func TestPhoneSettingsPages(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	openWorkspace(s, "ws-1")
	sh.OpenSettings()
	wantPhone(t, s, "settings over a conversation", navigation.MobileTabControl, "thread", "settings")
	sh.OpenMoreDestination(state.NavProjects)
	wantPhone(t, s, "projects", navigation.MobileTabControl, "thread", "settings", "section/projects")

	// A project's details open in the list's place, and are still there after a conversation opened from them.
	s.Shell.DetailOpen.Set(true)
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "back to the conversation that is there", navigation.MobileTabControl, "thread")
	back(t, s)

	sh.OpenSettings()
	sh.OpenMoreDestination(state.NavProjects)
	s.Shell.DetailOpen.Set(true)
	openWorkspace(s, "ws-3")
	wantPhone(t, s, "a conversation from a project", navigation.MobileTabControl, "settings", "section/projects", "thread")
	back(t, s)
	wantPhone(t, s, "the project", navigation.MobileTabControl, "settings", "section/projects")
	if !core.Untracked(s.Scope, sh.PhonePartOpen) {
		t.Fatal("the project's details should still be open")
	}
	back(t, s)
	wantPhone(t, s, "the projects", navigation.MobileTabControl, "settings", "section/projects")
	if core.Untracked(s.Scope, sh.PhonePartOpen) {
		t.Fatal("back should close the details first")
	}
	back(t, s)
	wantPhone(t, s, "the settings list", navigation.MobileTabControl, "settings")

	// A link to a setting opens its page alone.
	sh.SelectMobileTab(navigation.MobileTabSpaces)
	s.OpenSetting(state.SettingsAppearance)
	wantPhone(t, s, "a setting", navigation.MobileTabSpaces, "settings-page/"+state.SettingsAppearance)
	s.SettingsSection.Set(state.SettingsHosts)
	wantPhone(t, s, "another section", navigation.MobileTabSpaces, "settings-page/"+state.SettingsAppearance, "settings-page/"+state.SettingsHosts)
	back(t, s)
	if got := s.SettingsSection.GetUntracked(); got != state.SettingsAppearance {
		t.Fatalf("section = %q, want the one under it", got)
	}
	back(t, s)
	wantPhone(t, s, "Spaces", navigation.MobileTabSpaces)
}

func TestPhoneOverlaysGiveWayToAPage(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	sh.OpenSettings()
	s.UsageOpen.Set(true)
	wantPhone(t, s, "usage", navigation.MobileTabControl, "settings", "usage")
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a session from usage", navigation.MobileTabControl, "settings", "usage", "thread")
	back(t, s)
	wantPhone(t, s, "back to usage", navigation.MobileTabControl, "settings", "usage")
	back(t, s)
	wantPhone(t, s, "back to settings", navigation.MobileTabControl, "settings")
	if s.UsageOpen.GetUntracked() || !sh.MoreOpen.GetUntracked() {
		t.Fatal("the signals should say what shows")
	}
	back(t, s)

	openWorkspace(s, "ws-1")
	sh.OpenPhoneDetail(navigation.PhoneThreadDetail, "steps/1")
	sh.OpenPhoneDetail(navigation.PhoneThreadDetail, "output/2")
	wantPhone(t, s, "details", navigation.MobileTabControl, "thread", "thread-detail/steps/1", "thread-detail/output/2")
	back(t, s)
	wantPhone(t, s, "back to the steps", navigation.MobileTabControl, "thread", "thread-detail/steps/1")
	// A notification for the conversation under them shows it.
	sh.LeaveOverlays()
	wantPhone(t, s, "the conversation itself", navigation.MobileTabControl, "thread")
}

func TestPhonePagesOverSpaces(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	for name, open := range map[string]func(){
		"settings":         sh.OpenSettings,
		"usage":            func() { s.UsageOpen.Set(true) },
		"team-detail/hire": func() { sh.OpenPhoneDetail(navigation.PhoneTeamDetail, "hire") },
	} {
		sh.SelectMobileTab(navigation.MobileTabSpaces)
		open()
		wantPhone(t, s, name, navigation.MobileTabSpaces, name)
		back(t, s)
		wantPhone(t, s, "back from "+name, navigation.MobileTabSpaces)
		if !s.SidebarOpen.GetUntracked() {
			t.Fatal("the signals should say that Spaces shows")
		}
	}
}

func TestPhoneOrders(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	sh.SelectMobileTab(navigation.MobileTabTeam)
	sh.OpenStudioOrders()
	wantPhone(t, s, "the orders", navigation.MobileTabTeam, "orders")
	sh.StudioOrder.Set("m1")
	wantPhone(t, s, "an order", navigation.MobileTabTeam, "orders", "order/m1")
	sh.OpenContact("ken")
	wantPhone(t, s, "its lead", navigation.MobileTabTeam, "orders", "order/m1", "contact/ken")
	openWorkspace(s, "ws-1")
	back(t, s)
	back(t, s)
	wantPhone(t, s, "back to the order", navigation.MobileTabTeam, "orders", "order/m1")
	if sh.StudioOrder.GetUntracked() != "m1" || !s.Shell.DetailOpen.GetUntracked() {
		t.Fatal("the signals should say the order shows")
	}
	sh.OpenStudioOrder("m3")
	wantPhone(t, s, "the order that goes on from it", navigation.MobileTabTeam, "orders", "order/m3")
	back(t, s)
	wantPhone(t, s, "back to the orders", navigation.MobileTabTeam, "orders")
	back(t, s)

	// One opened from a conversation has no list under it.
	sh.SelectMobileTab(navigation.MobileTabControl)
	openWorkspace(s, "ws-1")
	sh.OpenStudioOrder("m2")
	wantPhone(t, s, "an order alone", navigation.MobileTabControl, "thread", "order/m2")
	back(t, s)
	wantPhone(t, s, "the conversation", navigation.MobileTabControl, "thread")
}

func TestPhoneBots(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	s.ActiveNav.Set(state.NavBotHub)
	wantPhone(t, s, "the bots are part of the team", navigation.MobileTabTeam)
	s.Bots.SelectedBotID.Set("b1")
	wantPhone(t, s, "a bot", navigation.MobileTabTeam, "bot/b1")
	back(t, s)
	wantPhone(t, s, "back from the bot", navigation.MobileTabTeam)
	if s.Bots.SelectedBotID.GetUntracked() != "" {
		t.Fatal("the bot should be closed")
	}
	s.Scope.Batch(func() { s.ActiveNav.Set(state.NavBotHub); s.Bots.SelectedGroupID.Set("g1") })
	wantPhone(t, s, "a group", navigation.MobileTabTeam, "group/g1")
	sh.SelectMobileTab(navigation.MobileTabControl)
	wantPhone(t, s, "a tab closes what lay over it", navigation.MobileTabControl)
	if s.Bots.SelectedGroupID.GetUntracked() != "" {
		t.Fatal("the group should be closed")
	}
}

func TestPhonePoppedByTheSystem(t *testing.T) {
	s := newMobileTestState(t)
	openWorkspace(s, "ws-1")
	s.ActivePane.Set(state.PaneDiff)
	navigation.Of(s.Shell).PhonePopped(navigation.PhoneRoute{Page: navigation.PhonePane, ID: string(state.PaneDiff)})
	wantPhone(t, s, "an edge swipe", navigation.MobileTabControl, "thread")
	if s.ActivePane.GetUntracked() != state.PaneChat {
		t.Fatal("the pane should be closed")
	}
	// A page reported twice is gone the first time.
	navigation.Of(s.Shell).PhonePopped(navigation.PhoneRoute{Page: navigation.PhonePane, ID: string(state.PaneDiff)})
	wantPhone(t, s, "the same swipe again", navigation.MobileTabControl, "thread")
}

func TestPhonePagesOfAnotherHost(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	sh.OpenSettings()
	s.ActiveHostID.Set("studio")
	wantPhone(t, s, "settings stay while the computer changes", navigation.MobileTabControl, "settings")
	back(t, s)
	sh.OpenContact("ken")
	s.ActiveHostID.Set("local")
	wantPhone(t, s, "an employee is one computer's", navigation.MobileTabControl)
}

func TestPhoneOriginLeavesTheWideSidebar(t *testing.T) {
	s := newMobileTestState(t)
	s.SinglePane.Set(false)
	s.SidebarOpen.Set(true)
	openWorkspace(s, "ws-1")
	s.ActiveNav.Set(state.NavFleet)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("a wide window's sidebar should stay beside a destination")
	}
	wantPhone(t, s, "a wide window has no pages", navigation.MobileTabControl)
}

// A computer's page belongs to no host, so nothing about the active one closes it.
func TestPhoneHostPages(t *testing.T) {
	s := newMobileTestState(t)
	sh := navigation.Of(s.Shell)
	sh.SelectMobileTab(navigation.MobileTabHosts)
	wantPhone(t, s, "Hosts", navigation.MobileTabHosts)
	sh.OpenPhoneDetail(navigation.PhoneHost, "h1")
	wantPhone(t, s, "a computer", navigation.MobileTabHosts, "host/h1")
	s.ActiveHostID.Set("h1")
	wantPhone(t, s, "it becomes the active one", navigation.MobileTabHosts, "host/h1")
	sh.OpenPhoneDetail(navigation.PhoneNotifications, "")
	wantPhone(t, s, "notifications over it", navigation.MobileTabHosts, "host/h1", "notifications")
	s.ActiveHostID.Set("local")
	wantPhone(t, s, "back to the first host", navigation.MobileTabHosts, "host/h1", "notifications")
	back(t, s)
	wantPhone(t, s, "back from notifications", navigation.MobileTabHosts, "host/h1")

	// A conversation opened from there comes back to it.
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a conversation", navigation.MobileTabHosts, "host/h1", "thread")
	back(t, s)
	wantPhone(t, s, "back from the conversation", navigation.MobileTabHosts, "host/h1")
	back(t, s)
	wantPhone(t, s, "back to Hosts", navigation.MobileTabHosts)
	back(t, s)
	wantPhone(t, s, "back from Hosts", navigation.MobileTabTeam)

	// From another tab the pages lie over that tab, and back leads to it.
	for _, tab := range []navigation.MobileTab{navigation.MobileTabControl, navigation.MobileTabTeam, navigation.MobileTabSpaces} {
		sh.SelectMobileTab(tab)
		sh.OpenPhoneDetail(navigation.PhoneHost, "h2")
		wantPhone(t, s, "a computer from another tab", tab, "host/h2")
		back(t, s)
		sh.OpenPhoneDetail(navigation.PhoneNotifications, "")
		wantPhone(t, s, "notifications from another tab", tab, "notifications")
		back(t, s)
		wantPhone(t, s, "back to that tab", tab)
	}

	// Another tab closes what lay over Hosts, which opens on its list again.
	sh.SelectMobileTab(navigation.MobileTabHosts)
	sh.OpenPhoneDetail(navigation.PhoneHost, "h1")
	sh.SelectMobileTab(navigation.MobileTabTeam)
	wantPhone(t, s, "another tab", navigation.MobileTabTeam)
	sh.SelectMobileTab(navigation.MobileTabHosts)
	wantPhone(t, s, "Hosts again", navigation.MobileTabHosts)
}

// Installing the shell twice must not drop a page or share it with another window.
func TestPhoneNavigationBelongsToOneShell(t *testing.T) {
	s := newAppState(t)
	other := newAppState(t)
	if s.Shell.Pages != nil || other.Shell.Pages != nil || !s.HasPane(state.PaneTerminal) {
		t.Fatal("shared state installed a navigation stack")
	}
	sh := navigation.Mount(s)
	sh.OpenSettings()
	if navigation.Mount(s) != sh || !s.SinglePane.GetUntracked() || s.HasPane(state.PaneTerminal) {
		t.Fatal("the shell lost its navigation or tool selection")
	}
	wantPhone(t, s, "remount", navigation.MobileTabTeam, "settings")
	if other.Shell.Pages != nil || other.SinglePane.GetUntracked() || !other.HasPane(state.PaneTerminal) {
		t.Fatal("installing the shell affected another window")
	}
}
