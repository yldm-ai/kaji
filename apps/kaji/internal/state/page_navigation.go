package state

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PageNavigation lets a shell handle navigation requests and report what is visible.
type PageNavigation interface {
	Position() PagePosition
	HasPane(PaneKind) bool
	HasWorkspace() bool
	HomeSections([]SidebarSection, []string) ([]SidebarSection, []string)
	Compose(dictate bool)
	CloseCompose()
	OpenStudioOrders()
	OpenStudioOrder(string)
	LeaveOverlays()
	LeaveHostPages()
	TurnHaptic(protocol.SessionStreamEvent) core.Haptic
}

// PagePosition identifies a change of destination while an external request is pending.
type PagePosition struct {
	Tab, Page, ID string
	Detail        bool
}

// HasPane reports whether the active shell can show this workspace tool.
func (s *AppState) HasPane(k PaneKind) bool {
	return !s.SinglePane.Get() || s.Shell == nil || s.Shell.Pages == nil || s.Shell.Pages.HasPane(k)
}

func (s *AppState) HasLaunchSession() bool { return s.opts.LaunchSession != nil }

// SafeStart reports whether the user started a phone safely, after starts that broke.
func (s *AppState) SafeStart() bool { return s.opts.SafeStart }

func (s *AppState) HasPendingDestination() bool {
	return s.Lifecycle.pendingSessionLink.Get() != nil || s.Lifecycle.pressed.Get() != nil || len(s.Shares.Pending.Get()) > 0
}
