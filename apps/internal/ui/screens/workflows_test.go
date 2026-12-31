package screens

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRunOfAWorkflow presses Run in a list that fills the window: one run starts, in the folder of the workflow and not in the workspace that is open, and it comes into view with its gate.
func TestRunOfAWorkflow(t *testing.T) {
	var list []protocol.WorkflowSpec
	for i := range 20 {
		list = append(list, protocol.WorkflowSpec{ID: fmt.Sprintf("w%d", i), Name: fmt.Sprintf("Workflow %d", i), Cwd: "/work/shop"})
	}
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowListReq, list)
		h.Answer(protocol.MsgWorkflowRunReq, func(json.RawMessage) (any, string) {
			<-answer
			return protocol.WorkflowRun{ID: "r1", WorkflowID: "w0", Name: "Workflow 0", Status: "waiting_gate", StartedAt: time.Now(),
				PendingGate: &protocol.WorkflowGateState{StepID: "ask", Prompt: "Ship?", Choices: []string{"Approve", "Reject"}},
				Steps:       []protocol.WorkflowStepRun{{StepID: "ask", Name: "Ask", Kind: "gate", Status: "waiting"}, {StepID: "ship", Name: "Ship", Kind: "shell", Status: "pending"}}}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		actions, body := workflowsTab(cx, s)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{actions, body}}
	})
	r.State.Workspaces.Set([]protocol.Workspace{{ID: "ws", Cwd: "/work/other"}})
	r.State.SelectedWorkspaceID.Set("ws")
	r.State.Workflows.Set(list)
	r.WaitFor("id:wf-run-w0", 5*time.Second)
	r.Press("id:wf-run-w0")
	r.Press("id:wf-run-w0")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgWorkflowRunReq)) > 0 })
	close(answer)
	r.WaitFor("id:workflow-gate-card", 5*time.Second)
	r.WaitFor("text:Ship (shell) · Waiting", 5*time.Second)
	got := r.Host.Got(protocol.MsgWorkflowRunReq)
	var req struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(got[0], &req); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || req.Cwd != "/work/shop" {
		t.Errorf("two presses asked %d times, for a run in %q; want one in the folder of the workflow", len(got), req.Cwd)
	}
	r.WaitUntil(5*time.Second, func() bool {
		gate, page := r.Find("id:workflow-gate-card").WindowFrame(), r.Find("id:screen-workflows").WindowFrame()
		return gate.Origin.Y >= page.Origin.Y && gate.Origin.Y+gate.Size.Height <= page.Origin.Y+page.Size.Height
	})
}
