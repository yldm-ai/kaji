package automation

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"strings"
	"testing"
)

func TestWorkflowUsesExecutionOrder(t *testing.T) {
	flow := spec(" verify ", protocol.Workspace{ID: "ws"}, []step{{Key: 2, Bot: "bot", Text: "Check", Previous: true}, {Key: 1, Gate: true, Text: "Continue?", Previous: true}, {Key: 3, Bot: "other", Text: "Explain"}})
	if flow.Trigger != "manual" || flow.Steps[0].WorkspaceID != "ws" || flow.Steps[0].Prompt != "Check" || flow.Steps[1].Kind != "gate" || !strings.Contains(flow.Steps[1].Prompt, "{{steps.step_1.output}}") || flow.Steps[2].Prompt != "Explain" {
		t.Fatal(flow)
	}
}

func TestWorkflowSubmissionSurvivesRemount(t *testing.T) {
	draft := workflowDraft{Name: "Check", Workspace: "w", Steps: []step{{Key: 1, Text: "Review"}}}
	submitted := draft.submission()
	if submitted.ID == "" || submitted.submission().ID != submitted.ID {
		t.Fatal("a retry created a new workflow")
	}
	if draft.ID != "" || draft.submission().ID == submitted.ID {
		t.Fatal("a new workflow inherited another submission")
	}
}
