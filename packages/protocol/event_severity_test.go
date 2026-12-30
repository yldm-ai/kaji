package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEventSeverity(t *testing.T) {
	pressure := func(level, kind string) *HookHost {
		return &HookHost{Level: level, Pressure: &HostPressure{Kind: kind}}
	}
	for _, tc := range []struct {
		ev   HookEvent
		want string
	}{
		{HookEvent{Type: HookSessionProgress}, SeverityDebug},
		{HookEvent{Type: HookSessionStarted}, SeverityDebug},
		{HookEvent{Type: HookSessionState, State: HookStateRunning}, SeverityDebug},
		{HookEvent{Type: HookSessionPhase}, SeverityInfo},
		{HookEvent{Type: HookSessionIdle}, SeverityInfo},
		{HookEvent{Type: HookSessionResolved}, SeverityInfo},
		{HookEvent{Type: HookRolloutDone}, SeverityInfo},
		{HookEvent{Type: HookHostOnline}, SeverityInfo},
		{HookEvent{Type: HookHostPressure, Host: &HookHost{Level: PressureNone}}, SeverityInfo},
		{HookEvent{Type: HookEventsBacklog}, SeverityInfo},
		{HookEvent{Type: "from.the_future"}, SeverityInfo},
		{HookEvent{Type: HookSessionQuestion}, SeverityWarning},
		{HookEvent{Type: HookSessionPermission}, SeverityWarning},
		{HookEvent{Type: HookSessionState, State: HookStateNeedsInput}, SeverityWarning},
		{HookEvent{Type: HookSessionStuck, Stuck: &ControlStuck{Reason: StuckNoProgress}}, SeverityWarning},
		{HookEvent{Type: HookHostPressure, Host: pressure(PressureWarning, PressureDisk)}, SeverityWarning},
		{HookEvent{Type: HookHostOffline}, SeverityWarning},
		{HookEvent{Type: HookSessionFailed, Turn: &HookTurn{Continues: true}}, SeverityWarning},
		{HookEvent{Type: HookSessionStuck, Stuck: &ControlStuck{Reason: StuckNoAnswer}}, SeverityError},
		{HookEvent{Type: HookSessionFailed}, SeverityError},
		{HookEvent{Type: HookSessionState, State: HookStateFailed}, SeverityError},
		{HookEvent{Type: HookRolloutFailed}, SeverityError},
		{HookEvent{Type: HookRolloutHostFailed}, SeverityError},
		{HookEvent{Type: HookPRChecksFailed}, SeverityError},
		{HookEvent{Type: HookHostPressure, Host: pressure(PressureSevere, PressureMemory)}, SeverityError},
		{HookEvent{Type: HookHostPressure, Host: pressure(PressureSevere, PressureDisk)}, SeverityCritical},
	} {
		if got := tc.ev.Level(); got != tc.want {
			t.Errorf("%s %s: %s, want %s", tc.ev.Type, tc.ev.State, got, tc.want)
		}
		tc.ev.Time = time.Now().Add(-5 * time.Hour)
		ends := slices.Contains([]string{HookSessionResolved, HookHostPressure, HookHostOnline}, tc.ev.Type)
		if important := ends || slices.Contains([]string{SeverityWarning, SeverityError, SeverityCritical}, tc.want); important != tc.ev.Important() || tc.ev.Stale(time.Now()) != (tc.ev.Type != HookEventsBacklog) {
			t.Errorf("%s %s: important %v, stale %v", tc.ev.Type, tc.ev.State, tc.ev.Important(), tc.ev.Stale(time.Now()))
		}
	}
	for _, typ := range ControlTestTypes {
		if ev := (HookEvent{Type: typ}); strings.HasSuffix(typ, "failed") && ev.Level() != SeverityError {
			t.Errorf("%s: %s", typ, ev.Level())
		}
	}
}

// The end of something has the condition of its beginning, and only that.
func TestEventCondition(t *testing.T) {
	a, b := &HookSession{ID: "a"}, &HookSession{ID: "b"}
	x, y := &HookPullRequest{URL: "https://example.com/1"}, &HookPullRequest{URL: "https://example.com/2"}
	for _, tc := range []struct {
		one, other HookEvent
		same       bool
	}{
		{HookEvent{Type: HookSessionQuestion, Session: a}, HookEvent{Type: HookSessionResolved, Session: a}, true},
		{HookEvent{Type: HookSessionQuestion, Session: a}, HookEvent{Type: HookSessionResolved, Session: b}, false},
		{HookEvent{Type: HookHostOffline, ServerID: "h"}, HookEvent{Type: HookHostOnline, ServerID: "h"}, true},
		{HookEvent{Type: HookHostOffline, ServerID: "h"}, HookEvent{Type: HookHostOnline, ServerID: "i"}, false},
		{HookEvent{Type: HookHostOffline, ServerID: "h"}, HookEvent{Type: HookHostPressure, ServerID: "h"}, false},
		{HookEvent{Type: HookProviderLost, Provider: &HookProvider{ID: "p"}}, HookEvent{Type: HookProviderReady, Provider: &HookProvider{ID: "p"}}, true},
		{HookEvent{Type: HookProviderLost, Provider: &HookProvider{ID: "p"}}, HookEvent{Type: HookProviderReady, Provider: &HookProvider{ID: "q"}}, false},
		{HookEvent{Type: HookDaemonConfigError}, HookEvent{Type: HookDaemonConfigFixed}, true},
		{HookEvent{Type: HookPRConflict, PullRequest: x}, HookEvent{Type: HookPRConflictSolved, PullRequest: x}, true},
		{HookEvent{Type: HookPRChecksFailed, PullRequest: x}, HookEvent{Type: HookPRChecksPassed, PullRequest: x}, true},
		{HookEvent{Type: HookPRChecksFailed, PullRequest: x}, HookEvent{Type: HookPRChecksPassed, PullRequest: y}, false},
		{HookEvent{Type: HookPRChecksFailed, PullRequest: x}, HookEvent{Type: HookPRConflict, PullRequest: x}, false},
	} {
		if one, other := tc.one.Condition(), tc.other.Condition(); one == "" || other == "" || (one == other) != tc.same {
			t.Errorf("%s %q and %s %q, want the same: %v", tc.one.Type, one, tc.other.Type, other, tc.same)
		}
	}
	if c := (&HookEvent{Type: HookSessionFailed, Session: a}).Condition(); c != "" {
		t.Errorf("session.failed has the condition %q", c)
	}
}
