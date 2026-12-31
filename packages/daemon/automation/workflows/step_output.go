//go:build !js

package workflows

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// stepOutputLimit is how much of what a command prints a run keeps for the steps after it. A prompt or a variable that holds more is of no use to anybody.
	stepOutputLimit = 1 << 20
	// updateOutputBudget and listOutputBudget bound what the steps printed in one message to a client. The daemon closes a connection that has more than protocol.MaxOutboundBufferBytes to send, and updates can come faster than a client reads them.
	updateOutputBudget = 256 << 10
	listOutputBudget   = protocol.MaxOutboundBufferBytes / 4
	// minOutputShare is what every step may show, however many there are.
	minOutputShare = 1 << 10
)

// ForUpdate returns run as an update of it goes to the clients.
func ForUpdate(run protocol.WorkflowRun) protocol.WorkflowRun {
	return withinBudget([]protocol.WorkflowRun{run}, updateOutputBudget)[0]
}

// ForList returns runs as a list of them goes to a client.
func ForList(runs []protocol.WorkflowRun) []protocol.WorkflowRun {
	return withinBudget(runs, listOutputBudget)
}

// withinBudget cuts the middle out of long outputs when all of them together have more than budget bytes. The runs of the caller stay as they are.
func withinBudget(runs []protocol.WorkflowRun, budget int) []protocol.WorkflowRun {
	outputs, bytes := 0, 0
	for i := range runs {
		for j := range runs[i].Steps {
			if n := len(runs[i].Steps[j].Output); n > 0 {
				outputs++
				bytes += n
			}
		}
	}
	if bytes <= budget {
		return runs
	}
	share := max(budget/outputs, minOutputShare)
	runs = slices.Clone(runs)
	for i := range runs {
		runs[i].Steps = slices.Clone(runs[i].Steps)
		for j := range runs[i].Steps {
			if step := &runs[i].Steps[j]; len(step.Output) > share {
				kept := worktree.Accumulator{Limit: share}
				kept.Append(step.Output)
				step.Output = kept.String()
			}
		}
	}
	return runs
}
