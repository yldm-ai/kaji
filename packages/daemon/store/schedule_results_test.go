//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A check that runs every minute must not push the result of another schedule out of the list.
func TestScheduleResultsLeaveOutQuietRuns(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"daily", "check"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, r := range []protocol.ScheduleRun{
		{ID: "old", ScheduleID: "daily", Status: protocol.ScheduleRunCompleted},
		{ID: "answer", ScheduleID: "daily", Status: protocol.ScheduleRunCompleted, Summary: "Two issues are new."},
		{ID: "failed", ScheduleID: "check", Status: protocol.ScheduleRunFailed, Silent: true, Error: "no network"},
		{ID: "skipped", ScheduleID: "check", Status: protocol.ScheduleRunSkipped},
		{ID: "silent", ScheduleID: "check", Status: protocol.ScheduleRunCompleted, Silent: true},
		{ID: "told", ScheduleID: "check", Status: protocol.ScheduleRunCompleted, Silent: true, Notified: true},
		{ID: "going", ScheduleID: "daily", Status: protocol.ScheduleRunRunning},
	} {
		r.StartedAt = base.Add(time.Duration(i) * time.Hour)
		if err := st.SaveScheduleRun(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO schedule_runs(id, schedule_id, data, started_at) VALUES ('bad', 'daily', '{"id":', ?)`, base.Add(8*time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	list := func(limit int) (ids string, quiet int) {
		t.Helper()
		runs, quiet, err := st.ListScheduleResults(base.Add(time.Hour), limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			ids += r.ID + " "
		}
		return ids, quiet
	}
	if ids, quiet := list(10); ids != "going told failed answer " || quiet != 2 {
		t.Errorf("results %q and %d quiet runs", ids, quiet)
	}
	if ids, _ := list(2); ids != "going told " {
		t.Errorf("the newest two results are %q", ids)
	}
}
