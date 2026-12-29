package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testPages stands in for the page stack of the phone's app, which this package cannot import. It has the conversation of the selected workspace and one root page.
type testPages struct{ app *AppState }

// mountTestPages makes s the state of a phone.
func mountTestPages(s *AppState) {
	p := testPages{s}
	s.Shell.Pages = p
	s.SinglePane.Set(true)
	// The stack closes the conversation of a workspace that is gone.
	shown := false
	s.Scope.Effect(func() {
		was := shown
		shown = p.HasWorkspace()
		if was && !shown {
			s.Scope.Untrack(p.LeaveHostPages)
		}
	})
}

func (p testPages) Position() PagePosition {
	if p.HasWorkspace() {
		return PagePosition{Page: "thread"}
	}
	return PagePosition{}
}

func (p testPages) HasWorkspace() bool {
	return p.app.ActiveNav.Get() == NavWorkspace && p.app.SelectedWorkspaceID.Get() != ""
}

func (p testPages) LeaveHostPages() {
	if p.app.ActiveNav.GetUntracked() == NavWorkspace {
		p.app.ActivePane.Set(PaneChat)
		p.app.ActiveNav.Set(NavStudio)
	}
}

func (p testPages) LeaveOverlays() {
	p.app.SidebarOpen.Set(false)
	p.app.UsageOpen.Set(false)
}

func (testPages) HomeSections(sections []SidebarSection, toggled []string) ([]SidebarSection, []string) {
	return sections, toggled
}

func (testPages) HasPane(k PaneKind) bool                            { return k == PaneChat }
func (testPages) Compose(bool)                                       {}
func (testPages) CloseCompose()                                      {}
func (testPages) OpenStudioOrders()                                  {}
func (testPages) OpenStudioOrder(string)                             {}
func (testPages) TurnHaptic(protocol.SessionStreamEvent) core.Haptic { return 0 }

// NewMobileTestState is a small part of the app's state, without a page stack.
func NewMobileTestState(t *testing.T) *AppState {
	t.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx}
	s.ActiveNav = core.NewSignal(cx, NavStudio)
	s.ActivePane = core.NewSignal(cx, PaneChat)
	s.ActiveHostID = core.NewSignal(cx, "local")
	s.SelectedWorkspaceID = core.NewSignal(cx, "")
	s.SettingsSection, s.SettingsHighlight = core.NewSignal(cx, SettingsGeneral), core.NewSignal(cx, "")
	s.SidebarOpen = core.NewSignal(cx, false)
	s.UsageOpen = core.NewSignal(cx, false)
	s.SinglePane = core.NewSignal(cx, false)
	s.Home = &HomeState{app: s, FocusDispatch: core.NewSignal(cx, false), answered: core.NewSignal(cx, false)}
	s.Bots = &BotsState{app: s, Bots: core.NewSignalFunc(cx, []protocol.Bot{{ID: "b1"}}, nil), Groups: core.NewSignalFunc(cx, []protocol.BotGroup{{ID: "g1"}}, nil), SelectedBotID: core.NewSignal(cx, ""), SelectedGroupID: core.NewSignal(cx, "")}
	s.Shell = &ShellUIState{app: s, DetailOpen: core.NewSignal(cx, false)}
	return s
}

// A phone has no terminal, so what one waits for is told also while its conversation shows.
func TestAPhoneNeverLooksAtATerminal(t *testing.T) {
	s := NewMobileTestState(t)
	s.SplitPane = core.NewSignal(s.Scope, PaneKind(""))
	s.TerminalDesk = core.NewSignal[*TerminalDesk](s.Scope, nil)
	s.ActiveTerminalID = core.NewSignal(s.Scope, "term")
	s.SelectedWorkspaceID.Set("ws-1")
	s.ActiveNav.Set(NavWorkspace)
	s.ActivePane.Set(PaneTerminal)
	if !s.terminalVisible("ws-1", "term") {
		t.Fatal("a wide window does not show its terminal")
	}
	s.SinglePane.Set(true)
	if s.terminalVisible("ws-1", "term") {
		t.Error("the conversation counts as looking at the terminal, whose notice would not show")
	}
}
