package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The external test package supplies the real page stack without an import cycle.
var MountTestPages func(*AppState) PageFixture

type PageFixture struct {
	Control  func()
	Settings func()
	Back     func() bool
	Names    func() []string
}

func (s *AppState) TerminalVisibleForTest(ws, id string) bool { return s.terminalVisible(ws, id) }

// NewMobileTestState is the state the compact layout's tabs and pages follow.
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
