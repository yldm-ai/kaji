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
