package state_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestStudioNoticesNameTheirProject: two projects that wait at the same time can be told apart, by the first line of what each was asked for.
func TestStudioNoticesNameTheirProject(t *testing.T) {
	t.Parallel()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(800, 600))
	for id, title := range map[string]string{"a": "Ship the refund flow\nwith tests", "b": "Polish the trailer"} {
		s.Bots.ApplyItemChanged(protocol.BotItem{ID: id, Title: title, Status: protocol.BotItemNeedsYou, UpdatedAt: time.Now(), Studio: &protocol.StudioMission{ManagerID: "manager", Provider: "demo", Phase: "decision"}})
	}
	app.WaitFor("text:Ship the refund flow", 3*time.Second)
	app.WaitFor("text:Polish the trailer", 3*time.Second)
}
