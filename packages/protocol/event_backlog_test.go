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
		"failed turn":     {HookEvent{Type: HookSessionFailed, Time: old}, false},
		"failed checks":   {HookEvent{Type: HookPRChecksFailed, Time: old}, false},
		"failed rollout":  {HookEvent{Type: HookRolloutHostFailed, Time: old}, false},
		"failed worker":   {HookEvent{Type: HookSwarmWorkerFinished, Time: old, Swarm: &HookSwarm{Outcome: SwarmTaskFailed}}, false},
		"finished worker": {HookEvent{Type: HookSwarmWorkerFinished, Time: old, Swarm: &HookSwarm{Outcome: SwarmTaskFinished}}, true},
	} {
		if got := tc.ev.Stale(now); got != tc.want {
			t.Errorf("%s: stale = %v", name, got)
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
