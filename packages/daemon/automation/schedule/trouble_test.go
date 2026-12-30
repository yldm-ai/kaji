//go:build !js

package schedule

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A run that fails before it has a session is told by its schedule, once, until someone has seen it or a run succeeds.
func TestScheduleTellsAFailureThatNoSessionShows(t *testing.T) {
	f := newFixture(t)
	var told atomic.Int32
	f.runner.SetTroubleListener(func(sc protocol.Schedule) {
		if sc.Trouble != nil {
			told.Add(1)
		}
	})
	dir := t.TempDir()
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Prompt: "hello", Provider: "no-such-agent", Cwd: dir, Cron: "0 0 1 7 *"})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	first := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if first.Trouble == nil || first.Trouble.Error == "" || first.Trouble.Status != protocol.ScheduleRunFailed || first.Trouble.At.IsZero() {
		t.Fatalf("after the failure: %+v", first.Trouble)
	}
	f.runner.fire(sc.ID)
	second := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 2 })
	if second.Trouble == nil || second.Trouble.RunID == first.Trouble.RunID || told.Load() != 1 {
		t.Fatalf("after the second failure: %+v, told %d times", second.Trouble, told.Load())
	}
	// It outlives the daemon.
	next := f.restart(t)
	if got, _ := next.runner.Get(sc.ID); got.Trouble == nil || got.Trouble.RunID != second.Trouble.RunID {
		t.Fatalf("after a restart: %+v", got.Trouble)
	}
	if err := next.runner.MarkSeen(sc.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := next.runner.Get(sc.ID); got.Trouble != nil || got.RunCount != 2 {
		t.Fatalf("after it was seen: %+v", got)
	}

	next.runner.fire(sc.ID)
	failed := next.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 3 })
	if failed.Trouble == nil {
		t.Fatal("a failure after the last look is not told")
	}
	failed.Provider = "demo"
	if got, err := next.runner.Update(failed); err != nil || got.Trouble != nil {
		t.Fatalf("after the change: %+v, %v", got.Trouble, err)
	}
	next.runner.fire(sc.ID)
	if done := next.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 4 }); done.Trouble != nil || done.LastStatus != protocol.ScheduleRunCompleted {
		t.Fatalf("after a run that went well: %+v", done)
	}
}

func TestTroubleOf(t *testing.T) {
	failed := protocol.ScheduleRun{ID: "run-1", Status: protocol.ScheduleRunFailed, Error: "broken\nmore"}
	with := func(change func(*protocol.ScheduleRun)) protocol.ScheduleRun {
		run := failed
		change(&run)
		return run
	}
	heartbeat := protocol.Schedule{TargetSessionID: "se-1"}
	blocked := &protocol.ScheduleHookResult{Decision: "block"}
	for name, c := range map[string]struct {
		sc    protocol.Schedule
		run   protocol.ScheduleRun
		shown bool
		want  bool
	}{
		"failed":                           {run: failed, want: true},
		"interrupted":                      {run: with(func(r *protocol.ScheduleRun) { r.Status = protocol.ScheduleRunInterrupted }), want: true},
		"completed":                        {run: with(func(r *protocol.ScheduleRun) { r.Status = protocol.ScheduleRunCompleted })},
		"its session says so":              {run: failed, shown: true},
		"started by hand":                  {run: with(func(r *protocol.ScheduleRun) { r.Manual = true })},
		"stopped by hand":                  {run: with(func(r *protocol.ScheduleRun) { r.Error = runStopped })},
		"gate failed":                      {run: with(func(r *protocol.ScheduleRun) { r.Hook, r.Notified = blocked, true }), want: true},
		"gate failed for a moment":         {run: with(func(r *protocol.ScheduleRun) { r.Hook = blocked })},
		"gate failed, the session says so": {sc: heartbeat, run: with(func(r *protocol.ScheduleRun) { r.Hook, r.Notified = blocked, true })},
	} {
		if got := troubleOf(c.sc, c.run, c.shown); (got != nil) != c.want || got != nil && got.Error != "broken" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// The folder of a schedule that is gone ends it, and it says why.
func TestScheduleOfALostFolderSaysSo(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Prompt: "hello", Provider: "demo", Cwd: dir, Cron: "0 0 1 7 *"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	if got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed }); got.Trouble == nil {
		t.Fatalf("the schedule ended without a word: %+v", got)
	}
}
