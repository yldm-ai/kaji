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
