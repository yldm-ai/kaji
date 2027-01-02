//go:build !js

package screens

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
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

func startWorkflows(t *testing.T, runs []protocol.WorkflowRun, ready func(*fakehost.Host), opts ...nsgotest.Option) *fakehost.App {
	t.Helper()
	list := []protocol.WorkflowSpec{{ID: "release", Name: "Release", YAMLSource: "name: Release\n"}}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowListReq, list)
		h.Always(protocol.MsgWorkflowRunsReq, runs)
		if ready != nil {
			ready(h)
		}
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		_, body := workflowsTab(cx, s)
		return body
	}, opts...)
	r.Post(func() {
		r.State.Workflows.Set(list)
		r.State.WorkflowRuns.Set(runs)
	})
	r.WaitFor("id:wf-run-release", 5*time.Second)
	return r
}

func TestAWorkflowIsDeletedAfterAsking(t *testing.T) {
	r := startWorkflows(t, nil, nil)
	r.Press("label:Delete")
	r.WaitFor("id:workflow-delete-dialog", 3*time.Second)
	if n := len(r.Host.Got(protocol.MsgWorkflowDeleteReq)); n != 0 {
		t.Fatalf("asked %d times to delete before the user said so", n)
	}
	r.Press("id:workflow-delete-confirm")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgWorkflowDeleteReq)) == 1 })
}

func TestADoubleTapRunsAWorkflowOnce(t *testing.T) {
	r := startWorkflows(t, nil, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowRunReq, protocol.WorkflowRun{ID: "one", WorkflowID: "release", Name: "Release", Status: "running"})
	})
	r.Press("id:wf-run-release")
	r.Press("id:wf-run-release")
	r.WaitUntil(5*time.Second, func() bool { return len(r.State.WorkflowRuns.GetUntracked()) == 1 })
	r.Press("id:wf-run-release")
	time.Sleep(100 * time.Millisecond)
	if n := len(r.Host.Got(protocol.MsgWorkflowRunReq)); n != 1 {
		t.Fatalf("started %d runs", n)
	}
}

// TestARunCanBeCancelledOnANarrowPhone has a run whose name and status fill the width of a phone.
func TestARunCanBeCancelledOnANarrowPhone(t *testing.T) {
	r := startWorkflows(t, []protocol.WorkflowRun{{ID: "one", WorkflowID: "release", Name: "Release-with-the-approval-of-a-person", Status: "waiting_gate", PendingGate: &protocol.WorkflowGateState{StepID: "gate"}}}, nil, nsgotest.Size(320, 568))
	cancel := r.Find("role:button Cancel").WindowFrame()
	if right := cancel.Origin.X + cancel.Size.Width; right > 320 {
		t.Fatalf("Cancel ends at %v of 320", right)
	}
	status := r.Find("id:wf-run-status").WindowFrame()
	if off := (status.Origin.Y + status.Size.Height/2) - (cancel.Origin.Y + cancel.Size.Height/2); off < -1 || off > 1 {
		t.Errorf("the status stands %v off the middle of Cancel", off)
	}
}

func TestSavingAWorkflowSaysThatItIsSaved(t *testing.T) {
	r := startWorkflows(t, nil, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowSaveReq, protocol.WorkflowSpec{ID: "release", Name: "Release"})
	})
	r.Press("label:YAML Workflow Editor")
	r.Press("text:Save YAML")
	r.WaitFor("text:Saved Release", 5*time.Second)
}

// TestAStepShowsItsReplyWithoutMarkdown sums up a reply in one line, and leaves the stars of a command alone.
func TestAStepShowsItsReplyWithoutMarkdown(t *testing.T) {
	r := startWorkflows(t, []protocol.WorkflowRun{{ID: "r1", WorkflowID: "release", Name: "Release", Status: "completed", StartedAt: time.Now(), Steps: []protocol.WorkflowStepRun{
		{StepID: "sum", Name: "Sum up", Kind: "session", Status: "completed", Output: "### Result\n\n**All** tests pass"},
		{StepID: "list", Name: "List", Kind: "shell", Status: "completed", Output: "**/*.go"},
	}}}, nil)
	r.WaitFor("text:Sum up (session): Result All tests pass", 5*time.Second)
	r.WaitFor("text:List (shell): **/*.go", 5*time.Second)
}
