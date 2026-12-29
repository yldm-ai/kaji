//go:build !js

package modals

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestGoalSoFarIsOnTheHostsClock opens a goal that began five minutes ago on a host whose clock is ahead.
func TestGoalSoFarIsOnTheHostsClock(t *testing.T) {
	const ahead = 10 * time.Minute
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return goalDialog(cx, s) }, fakehost.RealTime())
	r.SetClock(ahead)
	r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", Sequence: 1, Goal: &protocol.SessionGoal{Objective: "Ship it", Status: protocol.GoalActive, StartedAt: time.Now().Add(ahead - 5*time.Minute - 10*time.Second)}})
	r.WaitUntil(5*time.Second, func() bool {
		return core.Untracked(r.State.Scope, func() bool { return r.State.Session("busy") != nil })
	})
	r.Post(func() { r.State.OpenGoalDialog("busy", "") })
	r.WaitFor("id:goal-so-far", 5*time.Second)
	if got := r.Find("id:goal-so-far").Text; !strings.Contains(got, " · 5m") {
		t.Errorf("the goal says %q after five minutes", got)
	}
}
