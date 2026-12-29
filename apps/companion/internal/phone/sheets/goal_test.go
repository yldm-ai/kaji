//go:build !js

package sheets

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneGoalSoFarIsOnTheHostsClock opens a goal that began five minutes ago on a host whose clock is ahead.
func TestPhoneGoalSoFarIsOnTheHostsClock(t *testing.T) {
	const ahead = 10 * time.Minute
	r := fakehost.Start(t, nil, dialogs(core.IdiomPhone), fakehost.RealTime(), nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en"}))
	r.SetClock(ahead)
	r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", Sequence: 1, Goal: &protocol.SessionGoal{Objective: "Ship it", Status: protocol.GoalActive, StartedAt: time.Now().Add(ahead - 5*time.Minute - 10*time.Second)}})
	r.WaitUntil(5*time.Second, func() bool {
		return core.Untracked(r.State.Scope, func() bool { return r.State.Session("busy") != nil })
	})
	r.Post(func() { r.State.OpenGoalDialog("busy", "") })
	r.WaitFor("id:goal-tokens", 5*time.Second)
	if !r.Exists("id:goal-dialog >> text:/ · 5m/") {
		t.Errorf("the goal does not say five minutes: %q", r.Texts())
	}
}
