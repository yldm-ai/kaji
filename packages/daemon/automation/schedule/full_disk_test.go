//go:build !js

package schedule

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fullDisk is a runner whose schedules and runs can no longer be saved while the disk is full.
type fullDisk struct {
	*fixture
	db *sql.DB
}

func newFullDisk(t *testing.T) *fullDisk {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	db, err := sql.Open("sqlite", filepath.Join(dir, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &fullDisk{fixture: &fixture{st: st, sessions: am, runner: r}, db: db}
}

func (f *fullDisk) set(t *testing.T, full bool) {
	t.Helper()
	for _, table := range []string{"schedules", "schedule_runs"} {
		for _, op := range []string{"INSERT", "UPDATE"} {
			query := "DROP TRIGGER full_" + table + op
			if full {
				query = "CREATE TRIGGER full_" + table + op + " BEFORE " + op + " ON " + table + " BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END"
			}
			if _, err := f.db.Exec(query); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// look lets the runner read the clock n times, each time after the run before has ended.
func (f *fullDisk) look(t *testing.T, n int) {
	t.Helper()
	for range n {
		f.runner.reconcile(time.Now(), false)
		f.idle(t)
	}
}

func (f *fullDisk) idle(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); f.runner.Runtime().SlotsInUse > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the run never ended")
		}
	}
}

func (f *fullDisk) prompts(t *testing.T, sessionID string) int {
	t.Helper()
	rows, _, err := f.st.FetchTimelineTail(sessionID, 500, false)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, row := range rows {
		if row.Item.Type == protocol.TimelineUserMessage {
			n++
		}
	}
	return n
}

// A run that cannot be saved does not start, and starts once when there is room again.
func TestOneTimeRunWaitsForRoomOnTheDisk(t *testing.T) {
	f := newFullDisk(t)
	ag := f.idleSession(t)
	before := f.prompts(t, ag.ID)
	at := time.Now().Add(-time.Hour).UTC()
	if _, err := f.st.SaveSchedule(protocol.Schedule{ID: "sched-1", At: &at, Prompt: "hello", TargetSessionID: ag.ID}); err != nil {
		t.Fatal(err)
	}
	f.set(t, true)
	f.look(t, 4)
	if n := f.prompts(t, ag.ID) - before; n != 0 {
		t.Fatalf("%d prompts of runs that nobody could record", n)
	}
	f.set(t, false)
	f.look(t, 3)
	if n := f.prompts(t, ag.ID) - before; n != 1 {
		t.Fatalf("the session got %d prompts of a run that was to happen once", n)
	}
	if sc, err := f.runner.Get("sched-1"); err != nil || !sc.Completed || sc.RunCount != 1 {
		t.Fatalf("schedule = %+v, %v", sc, err)
	}
}

// A disk that fills up while a run is at work must not make it seem to be still ahead.
func TestOneTimeRunWhoseEndCannotBeSavedIsNotRepeated(t *testing.T) {
	f := newFullDisk(t)
	ag := f.idleSession(t)
	before := f.prompts(t, ag.ID)
	at := time.Now().Add(-time.Hour).UTC()
	sc, err := f.st.SaveSchedule(protocol.Schedule{ID: "sched-1", At: &at, Prompt: "hello", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	run := protocol.ScheduleRun{ID: "run-1", ScheduleID: sc.ID, SessionID: ag.ID, Status: protocol.ScheduleRunRunning, StartedAt: time.Now().UTC()}
	if err := f.st.SaveScheduleRun(run); err != nil {
		t.Fatal(err)
	}
	f.set(t, true)
	f.runner.finish(sc.ID, run, protocol.ScheduleRunCompleted, "done", "", false)
	f.look(t, 3)
	f.set(t, false)
	f.look(t, 3)
	if n := f.prompts(t, ag.ID) - before; n != 0 {
		t.Fatalf("the run was repeated %d times", n)
	}
	got, err := f.runner.Get(sc.ID)
	if err != nil || !got.Completed || got.RunCount != 1 || got.LastStatus != protocol.ScheduleRunCompleted {
		t.Fatalf("schedule = %+v, %v", got, err)
	}
	if runs := f.runs(t, sc.ID); len(runs) != 1 || runs[0].Status != protocol.ScheduleRunCompleted {
		t.Fatalf("runs = %+v", runs)
	}
	if n := f.runner.EndedRuns()[protocol.ScheduleRunCompleted]; n != 1 {
		t.Fatalf("a run whose end was saved late counts %d times", n)
	}
}
