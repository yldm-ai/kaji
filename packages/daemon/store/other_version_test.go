//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The records of an older daemon load, with the fields it did not know left empty, and so do those of a newer one, whose fields this daemon does not know.
func TestRecordsOfOtherVersionsLoad(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	const at = `"2026-12-01T09:00:00Z"`
	for _, row := range [][]any{
		{`INSERT INTO workflows(id, data, updated_at) VALUES ('wf', ?, 1)`, `{"id":"wf","name":"Nightly"}`},
		{`INSERT INTO schedules(id, data, updated_at) VALUES ('old', ?, 1)`, `{"id":"old","name":"Nightly","cron":"0 2 * * *","cwd":"/repo","provider":"demo","prompt":"work","paused":false,"lastRunAt":` + at + `,"lastStatus":"interrupted","createdAt":` + at + `,"updatedAt":` + at + `}`},
		{`INSERT INTO schedules(id, data, updated_at) VALUES ('new', ?, 2)`, `{"id":"new","name":"Hook","cron":"","cwd":"/repo","provider":"demo","prompt":"{{payload}}","paused":false,"createdAt":` + at + `,"updatedAt":` + at + `,"ofTomorrow":{"a":[1]}}`},
		{`INSERT INTO schedule_runs(id, schedule_id, data, started_at) VALUES ('run-old', 'old', ?, 1)`, `{"id":"run-old","scheduleId":"old","status":"running","startedAt":` + at + `}`},
		{`INSERT INTO schedule_runs(id, schedule_id, data, started_at) VALUES ('run-new', 'new', ?, 1)`, `{"id":"run-new","scheduleId":"new","status":"completed","startedAt":` + at + `,"ofTomorrow":"x"}`},
		{`INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES ('wfrun-old', 'wf', ?, 1)`, `{"id":"wfrun-old","workflowId":"wf","name":"Nightly","status":"failed","cwd":"/repo","steps":[],"startedAt":` + at + `}`},
		{`INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES ('wfrun-new', 'wf', ?, 2)`, `{"id":"wfrun-new","workflowId":"wf","name":"Nightly","status":"skipped","cwd":"/repo","steps":[],"skips":3,"startedAt":` + at + `,"ofTomorrow":true}`},
		{`INSERT INTO boards(id, project_id, data, created_at) VALUES ('old', 'p', ?, 1)`, `{"id":"old","projectId":"p","name":"Board","autoRun":{"enabled":true},"createdAt":` + at + `}`},
		{`INSERT INTO boards(id, project_id, data, created_at) VALUES ('new', 'p', ?, 2)`, `{"id":"new","projectId":"p","name":"Board","autoRun":{"enabled":true,"since":` + at + `,"ofTomorrow":1},"createdAt":` + at + `}`},
	} {
		if _, err := st.db.Exec(row[0].(string), row[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"old", "new"} {
		sc, ok, err := st.GetSchedule(id)
		if err != nil || !ok || sc.Name == "" {
			t.Errorf("schedule %s = %+v, %v, %v", id, sc, ok, err)
		}
		if runs, err := st.ListScheduleRuns(id, 10); err != nil || len(runs) != 1 {
			t.Errorf("runs of %s = %+v, %v", id, runs, err)
		}
		b, ok, err := st.GetBoard(id)
		if err != nil || !ok || !b.AutoRun.Enabled || (b.AutoRun.Since != nil) != (id == "new") {
			t.Errorf("board %s = %+v, %v, %v", id, b, ok, err)
		}
	}
	if runs, err := st.ListWorkflowRuns("wf", 10); err != nil || len(runs) != 2 || runs[0].Skips != 3 || runs[1].Skips != 0 || runs[1].Status != "failed" {
		t.Errorf("workflow runs = %+v, %v", runs, err)
	}
	if seen, err := st.SchedulesSeen(); err != nil || !seen.IsZero() {
		t.Errorf("an older daemon watched over the schedules at %v, %v", seen, err)
	}

	// What this daemon writes is read back whole.
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.MarkSchedulesSeen(now); err != nil {
		t.Fatal(err)
	}
	if seen, err := st.SchedulesSeen(); err != nil || !seen.Equal(now) {
		t.Errorf("seen = %v, %v", seen, err)
	}
	if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: "wfrun-3", WorkflowID: "wf", Status: "skipped", Skips: 1, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if run, ok, err := st.GetWorkflowRun("wfrun-3"); err != nil || !ok || run.Skips != 1 {
		t.Errorf("run = %+v, %v, %v", run, ok, err)
	}
}
