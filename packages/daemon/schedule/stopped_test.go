//go:build !js

package schedule

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session the user stopped stays so until the user writes to it or asks for the run.
func TestHeartbeatWaitsForAStoppedSession(t *testing.T) {
	f := newFixture(t)
	clk := f.useClock(t)
	ag := f.busySession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	stop := func() {
		t.Helper()
		if err := f.sessions.Stop(ag.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.sessions.WaitForFinish(t.Context(), ag.ID); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	f.runner.fire(sc.ID)
	got, _ := f.runner.Get(sc.ID)
	if got.Deferred == nil || got.Deferred.LastReason != protocol.ScheduleDeferStopped || got.RunCount != 0 {
		t.Fatalf("the heartbeat reached the stopped session: %+v", got)
	}
	if _, err := f.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.WaitForFinish(t.Context(), ag.ID); err != nil {
		t.Fatal(err)
	}
	f.runner.reconcile(clk.Advance(2*time.Minute), false)
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 && s.Deferred == nil })

	if _, err := f.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatalf("the run the user asks for: %v", err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 2 })
}

func TestTimeLimitLeavesTheUsersSubagents(t *testing.T) {
	f := newFixture(t)
	var later atomic.Int64
	f.runner.now = func() time.Time { return time.Now().UTC().Add(time.Duration(later.Load())) }
	ag := f.busySession(t)
	begin := func() string {
		t.Helper()
		s, err := f.sessions.Create(protocol.CreateSessionRequest{CallerSessionID: ag.ID, Prompt: "hang forever", Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	mine := begin()
	f.abortAndWait(t, ag.ID)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "hang forever", TargetSessionID: ag.ID, TimeLimitMinutes: 30, PreRun: &protocol.ScheduleHook{Command: "sleep 1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatal(err)
	}
	later.Store(int64(30*time.Minute - 3*time.Second))
	deadline := time.Now().Add(10 * time.Second)
	for f.sessions.OperationOf(ag.ID) == "" || func() bool { s, _ := f.sessions.Get(ag.ID); return s.Status != protocol.SessionStatusRunning }() {
		if time.Now().After(deadline) {
			t.Fatal("the run did not begin")
		}
		time.Sleep(10 * time.Millisecond)
	}
	its := begin()
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got := f.runs(t, sc.ID)[0]; got.Status != protocol.ScheduleRunFailed {
		t.Fatalf("run = %+v", got)
	}
	if _, err := f.sessions.WaitForFinish(t.Context(), its); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.sessions.Get(mine); s.Status != protocol.SessionStatusRunning {
		t.Fatalf("the user's subagent is %s", s.Status)
	}
	if f.sessions.Stopped(ag.ID) {
		t.Error("the session waits for the user, who stopped nothing")
	}
	if err := f.sessions.Stop(mine); err != nil {
		t.Fatal(err)
	}
}
