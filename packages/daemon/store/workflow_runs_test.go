//go:build !js

package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A workflow that runs every minute does not grow the database for good, and what somebody still has to see or answer stays however old it is.
func TestWorkflowRunsAreLimitedPerWorkflow(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"busy", "calm"} {
		if _, err := st.SaveWorkflow(protocol.WorkflowSpec{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	save := func(id, workflow, status string, unseen bool, minute int) {
		t.Helper()
		if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: id, WorkflowID: workflow, Status: status, Unseen: unseen, StartedAt: start.Add(time.Duration(minute) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	save("calm-1", "calm", "completed", false, 0)
	save("old-completed", "busy", "completed", false, 0)
	save("old-seen", "busy", "failed", false, 1)
	kept := []string{"old-queued", "old-running", "old-unseen", "old-waiting_gate"}
	save("old-queued", "busy", "queued", false, 2)
	save("old-running", "busy", "running", false, 3)
	save("old-unseen", "busy", "failed", true, 4)
	save("old-waiting_gate", "busy", "waiting_gate", false, 5)
	for i := range WorkflowRunLimit {
		save(fmt.Sprintf("busy-%04d", i), "busy", "completed", false, 10+i)
	}
	ids := idsIn(t, st, "workflow_runs")
	if len(ids) != WorkflowRunLimit+1+len(kept) || !slices.Equal(ids[WorkflowRunLimit:], append([]string{"calm-1"}, kept...)) {
		t.Fatalf("%d runs are left, the last ones %v", len(ids), ids[len(ids)-min(len(ids), 8):])
	}
	// Once somebody has seen the failure, it goes like the others.
	save("old-unseen", "busy", "failed", false, 4)
	if _, ok, err := st.GetWorkflowRun("old-unseen"); err != nil || ok {
		t.Fatalf("the seen failure is left: %v %v", ok, err)
	}
}
