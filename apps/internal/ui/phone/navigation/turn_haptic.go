package navigation

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnHaptic is what a phone lets its owner feel as a turn ends in the conversation on screen, and 0 for nothing: a turn elsewhere has a notice, one the user stopped answered the press, and an app in the background keeps quiet.
func (sh *Stack) TurnHaptic(ev protocol.SessionStreamEvent) core.Haptic {
	s := sh.app
	if idiom := core.Untracked(s.Scope, s.Scope.Env().Idiom); idiom != core.IdiomPhone && idiom != core.IdiomTablet {
		return 0
	}
	if ev.SessionID != s.SelectedSessionID.GetUntracked() || core.Untracked(s.Scope, sh.PhoneTop).Page != PhoneThread || core.Untracked(s.Scope, s.Scope.Env().Lifecycle) != core.LifecycleActive {
		return 0
	}
	switch ev.Type {
	case protocol.StreamTurnCompleted:
		return core.HapticSuccess
	case protocol.StreamTurnFailed:
		return core.HapticError
	}
	return 0
}
