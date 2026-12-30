package protocol

import (
	"testing"
	"time"
)

func TestStaleEvents(t *testing.T) {
	now := time.Now()
	old := now.Add(-StaleEventAge - time.Second)
	for name, tc := range map[string]struct {
		ev   HookEvent
		want bool
	}{
		"new":             {HookEvent{Type: HookSessionIdle, Time: now.Add(-StaleEventAge)}, false},
		"old":             {HookEvent{Type: HookSessionIdle, Time: old}, true},
		"without a time":  {HookEvent{Type: HookSessionIdle}, false},
		"summary":         {HookEvent{Type: HookEventsBacklog, Time: old}, false},
		"failed turn":     {HookEvent{Type: HookSessionFailed, Time: old}, true},
		"question":        {HookEvent{Type: HookSessionQuestion, Time: old}, true},
		"finished worker": {HookEvent{Type: HookSwarmWorkerFinished, Time: old, Swarm: &HookSwarm{Outcome: SwarmTaskFinished}}, true},
	} {
		if got := tc.ev.Stale(now); got != tc.want {
			t.Errorf("%s: stale = %v", name, got)
		}
	}
}

// The summary of old events has the severity of the worst of them, so that a reader who only looks at errors sees it, but is not important itself.
func TestBacklogSeverity(t *testing.T) {
	b := &HookBacklog{}
	ev := HookEvent{Type: HookEventsBacklog, Backlog: b}
	for _, step := range []struct {
		add  HookEvent
		want string
	}{
		{HookEvent{Type: HookSessionProgress}, SeverityInfo},
		{HookEvent{Type: HookSessionQuestion}, SeverityWarning},
		{HookEvent{Type: HookEventsBacklog, Backlog: &HookBacklog{Count: 2, Severity: SeverityError}}, SeverityError},
		{HookEvent{Type: HookSessionIdle}, SeverityError},
	} {
		if b.Add(&step.add); ev.Level() != step.want || ev.Important() {
			t.Errorf("after %s: %s, important %v", step.add.Type, ev.Level(), ev.Important())
		}
	}
}

func TestEventLatency(t *testing.T) {
	var took []time.Duration
	for i := range 100 {
		took = append(took, time.Duration(100-i)*time.Millisecond)
	}
	if l := NewEventLatency(took); *l != (EventLatency{Count: 100, P50Millis: 50, P95Millis: 95, MaxMillis: 100}) {
		t.Errorf("latency = %+v", l)
	}
	if NewEventLatency(nil) != nil {
		t.Error("a latency of nothing")
	}
}
