//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScheduleRunsAreLimitedPerSchedule(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	save := func(schedule, status string, minute int) {
		t.Helper()
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: fmt.Sprintf("%s-%d", schedule, minute), ScheduleID: schedule, Status: status, StartedAt: base.Add(time.Duration(minute) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"other", "busy"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	save("other", protocol.ScheduleRunFailed, 0)
	save("busy", protocol.ScheduleRunRunning, 0)
	const saved = ScheduleRunLimit + 5
	for i := range saved {
		save("busy", protocol.ScheduleRunSkipped, i+1)
	}
	runs, err := st.ListScheduleRuns("busy", 2*saved)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != ScheduleRunLimit+1 || runs[0].ID != fmt.Sprintf("busy-%d", saved) {
		t.Errorf("%d runs are kept, newest %s", len(runs), runs[0].ID)
	}
	if last := runs[len(runs)-1]; last.Status != protocol.ScheduleRunRunning {
		t.Errorf("the run that is still going was forgotten; oldest is %s", last.ID)
	}
	if other, err := st.ListScheduleRuns("other", 10); err != nil || len(other) != 1 {
		t.Errorf("runs of another schedule: %d, %v", len(other), err)
	}
}

// A record that does not parse must not make the pruning, and with it every later save, fail.
func TestDamagedScheduleRunDoesNotStopTheNextOnes(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveSchedule(protocol.Schedule{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO schedule_runs(id, schedule_id, data, started_at) VALUES ('bad', 's', '{"id":', 1)`); err != nil {
		t.Fatal(err)
	}
	// Only a run beyond the limit is looked at, so the damaged one has to become the oldest of too many.
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range ScheduleRunLimit + 1 {
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: fmt.Sprintf("run-%d", i), ScheduleID: "s", Status: protocol.ScheduleRunCompleted, StartedAt: base.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatalf("save run %d next to the damaged one: %v", i, err)
		}
	}
	if runs, err := st.ListScheduleRuns("s", 1); err != nil || len(runs) != 1 || runs[0].ID != fmt.Sprintf("run-%d", ScheduleRunLimit) {
		t.Fatalf("newest run = %+v, %v", runs, err)
	}
}
