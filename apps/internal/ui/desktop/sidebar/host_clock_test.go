//go:build !js

package sidebar

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOverviewIsOnTheHostsClock has a session that has worked for five minutes on hosts whose clocks are off.
func TestOverviewIsOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				s.UseWorkbench()
				return core.View{Style: core.Style{Width: core.Pt(310), Height: core.Pt(800)}, Children: []core.Node{dragdrop.Area{Children: []core.Node{View{App: s}}}}}
			}, fakehost.RealTime())
			r.SetClock(ahead)
			began := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", Title: "Fix the build", Sequence: 1, Status: protocol.SessionStatusRunning, TurnStartedAt: &began, UpdatedAt: began})
			r.WaitFor("id:overview-running-busy", 5*time.Second)
			if !r.Exists(`id:overview-running-busy >> text:"5m"`) {
				t.Errorf("the row does not say five minutes: %q", r.Find("id:overview-running-busy >> text:/[0-9]+m/").Text)
			}
		})
	}
}
