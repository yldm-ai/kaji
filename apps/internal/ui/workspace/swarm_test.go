package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSwarmTasksStandInTheOrderOfTheirTurn puts work first, then the queue by priority as the scheduler takes it, then what is done.
func TestSwarmTasksStandInTheOrderOfTheirTurn(t *testing.T) {
	sw := protocol.SwarmInfo{Tasks: []protocol.SwarmTaskState{
		{TaskID: "done", State: protocol.SwarmStateDone, Priority: 9},
		{TaskID: "later", State: protocol.SwarmStateWaiting},
		{TaskID: "last", State: protocol.SwarmStateWaiting},
		{TaskID: "runs", State: protocol.SwarmStateRunning, Priority: -1},
		{TaskID: "next", State: protocol.SwarmStateWaiting, Priority: 5},
	}}
	got := ""
	for _, task := range SwarmTasks(sw) {
		got += task.TaskID + " "
	}
	if got != "runs next later last done " {
		t.Errorf("order: %s", got)
	}
	if sw.Tasks[0].TaskID != "done" {
		t.Error("the list of the state was sorted in place")
	}
}

func TestSwarmTasksPutRunningFirstAndDoneLast(t *testing.T) {
	sw := protocol.SwarmInfo{Tasks: []protocol.SwarmTaskState{
		{TaskID: "d1", State: protocol.SwarmStateDone},
		{TaskID: "w1", State: protocol.SwarmStateWaiting, Priority: 1},
		{TaskID: "r1", State: protocol.SwarmStateRunning},
		{TaskID: "w2", State: protocol.SwarmStateWaiting, Priority: 5},
		{TaskID: "w3", State: protocol.SwarmStateWaiting, Priority: 5},
		{TaskID: "r2", State: protocol.SwarmStateRunning},
	}}
	got := SwarmTasks(sw)
	want := []string{"r1", "r2", "w2", "w3", "w1", "d1"}
	for i, id := range want {
		if got[i].TaskID != id {
			t.Fatalf("slot %d: got %s, want %s (full: %+v)", i, got[i].TaskID, id, got)
		}
	}
}
