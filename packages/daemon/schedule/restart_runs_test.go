//go:build !js

package schedule

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// restart ends f's runner and returns the fixture of the daemon that comes up after it on the same database.
func (f *fixture) restart(t *testing.T) *fixture {
	t.Helper()
	f.runner.Close()
	am, err := session.NewManager(f.st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(f.st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return &fixture{st: f.st, sessions: am, runner: r}
}

// A run whose session waits for its usage limit goes on after a restart of the daemon, because the session does.
func TestRunWaitsForUsageLimitAcrossARestart(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "simulate the usage limit", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, waiting := f.sessions.PendingResume(ag.ID); waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the demo turn never stopped at its usage limit")
		}
	}

	next := f.restart(t)
	next.runner.ResumeRuns()
	if _, waiting := next.sessions.PendingResume(ag.ID); !waiting {
		t.Fatal("the session no longer waits for its limit")
	}
	if runs := next.runs(t, sc.ID); len(runs) != 1 || runs[0].Status != protocol.ScheduleRunRunning {
		t.Fatalf("the run of a session that waits for its limit = %+v", runs)
	}
	off := false
	if _, err := next.sessions.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: ag.ID, AutoResume: &off}); err != nil {
		t.Fatal(err)
	}
	next.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.LastStatus == protocol.ScheduleRunFailed })
}

// A turn that a closing daemon ended is continued by the next one, and so is the run it belongs to.
func TestRunGoesOnWithTheTurnAfterARestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ag := f.busySession(t)
	at := time.Now().Add(-time.Minute).UTC()
	sc, err := f.st.SaveSchedule(protocol.Schedule{ID: "sched-1", Name: "Once", At: &at, Prompt: "work", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveScheduleRun(protocol.ScheduleRun{ID: "run-1", ScheduleID: sc.ID, SessionID: ag.ID, Status: protocol.ScheduleRunRunning, StartedAt: at}); err != nil {
		t.Fatal(err)
	}
	// The agent has begun, or the next daemon would give it the prompt again.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		snap, _ := f.sessions.Get(ag.ID)
		if rows, err := f.st.TurnRows(ag.ID, snap.ActiveTurnID); err == nil && len(rows) > 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the demo agent did not begin")
		}
	}
	if n := f.sessions.CaptureRunningForRestart(); n != 1 {
		t.Fatalf("%d sessions marked", n)
	}

	next := f.restart(t)
	next.runner.ResumeRuns()
	if runs := next.runs(t, sc.ID); len(runs) != 1 || runs[0].Status != protocol.ScheduleRunRunning {
		t.Fatalf("before the turn goes on = %+v", runs)
	}
	next.sessions.ResumeRecoveredSessions("hello")
	done := next.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed })
	if runs := next.runs(t, sc.ID); len(runs) != 1 || runs[0].Status != protocol.ScheduleRunCompleted || done.RunCount != 1 {
		t.Fatalf("after the turn = %+v, schedule %+v", runs, done)
	}
}

// A run that ended with the daemon is the last run of its schedule, which says so.
func TestInterruptedRunIsTheLastStatus(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	sc, err := f.runner.Create(protocol.Schedule{Name: "daily", Prompt: "x", Cron: "0 0 1 1 *", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveScheduleRun(protocol.ScheduleRun{ID: "run-1", ScheduleID: sc.ID, Status: protocol.ScheduleRunRunning, StartedAt: at}); err != nil {
		t.Fatal(err)
	}
	got, err := f.restart(t).runner.Get(sc.ID)
	if err != nil || got.LastStatus != protocol.ScheduleRunInterrupted || got.LastRunAt == nil || !got.LastRunAt.Equal(at) {
		t.Fatalf("last status %q at %v, %v", got.LastStatus, got.LastRunAt, err)
	}
}
