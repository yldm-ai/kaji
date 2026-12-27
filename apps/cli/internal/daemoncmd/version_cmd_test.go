//go:build !js

package daemoncmd

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRolloutOutcome(t *testing.T) {
	old := &protocol.DaemonRollout{State: protocol.RolloutFailed, Error: "an earlier one", StartedAt: time.Unix(1, 0)}
	next := func(state, reason string) *protocol.DaemonRollout {
		return &protocol.DaemonRollout{From: "0.1.0.1", To: "0.1.0.2", State: state, Error: reason, StartedAt: time.Unix(2, 0)}
	}
	for _, tc := range []struct {
		name, action string
		now          protocol.DaemonVersions
		text, err    string
		done         bool
	}{
		{name: "an earlier rollout says nothing", action: protocol.DaemonDeploy, now: protocol.DaemonVersions{Rollout: old}},
		{name: "running", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Rollout: next(protocol.RolloutRunning, "")}},
		{name: "done", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Rollout: next(protocol.RolloutDone, "")}, text: "0.1.0.2 took over from 0.1.0.1", done: true},
		{name: "waiting", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Rollout: next(protocol.RolloutWaiting, "busy: 1 kiln job")}, text: "waits, because the daemon is busy: 1 kiln job", done: true},
		{name: "failed", action: protocol.DaemonRollBack, now: protocol.DaemonVersions{Rollout: next(protocol.RolloutFailed, "not ready")}, err: "not ready", done: true},
		{name: "checking", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Rollout: old, Update: &protocol.AutoUpdateStatus{State: protocol.AutoUpdateChecking}}},
		{name: "nothing newer", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Rollout: old, Update: &protocol.AutoUpdateStatus{State: protocol.AutoUpdateCurrent, Latest: "0.1.0.1"}}, text: "0.1.0.1 is the newest release", done: true},
		{name: "no network", action: protocol.DaemonUpdate, now: protocol.DaemonVersions{Update: &protocol.AutoUpdateStatus{State: protocol.AutoUpdateError, Detail: "offline"}}, err: "offline", done: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, done, err := rolloutOutcome(protocol.DaemonVersions{Rollout: old}, tc.now, tc.action)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if done != tc.done || got != tc.err || !strings.Contains(text, tc.text) {
				t.Fatalf("%q, %v, %q", text, done, got)
			}
		})
	}
}
