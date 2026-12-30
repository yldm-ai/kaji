//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass22SlabCloneAndFleetReadOnlyParity(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Board cards slab cloning isolation (StartedAt, FinishedAt, Issue, Attachments).
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := st.SaveBoard(protocol.Board{ID: "b1", ProjectID: "p1", Name: "Main"}); err != nil {
		t.Fatal(err)
	}
	t1, t2 := now, now.Add(time.Minute)
	if _, err := st.SaveBoardCard(protocol.BoardCard{
		ID:          "c1",
		BoardID:     "b1",
		Title:       "Card 1",
		StartedAt:   &t1,
		FinishedAt:  &t2,
		Issue:       &protocol.BoardCardIssue{Number: 42, URL: "https://example.com/42"},
		Attachments: []protocol.SessionAttachment{{Name: "a.png", Path: "/tmp/a.png"}},
	}); err != nil {
		t.Fatal(err)
	}
	cards1, err := st.ListBoardCards("b1")
	if err != nil || len(cards1) != 1 {
		t.Fatalf("ListBoardCards: %d, %v", len(cards1), err)
	}
	*cards1[0].StartedAt = now.Add(time.Hour)
	cards1[0].Issue.Number = 999
	cards1[0].Attachments[0].Name = "mutated"

	cards2, err := st.ListBoardCards("b1")
	if err != nil || len(cards2) != 1 {
		t.Fatalf("ListBoardCards #2: %d, %v", len(cards2), err)
	}
	if !cards2[0].StartedAt.Equal(t1) || cards2[0].Issue.Number != 42 || cards2[0].Attachments[0].Name != "a.png" {
		t.Fatalf("board card slab leaked mutation: %+v", cards2[0])
	}

	// 2. Saved prompts slab cloning isolation (Fields, Options, Shadows).
	if _, err := st.SaveSavedPrompt(protocol.SavedPrompt{
		ID:     "pr1",
		Name:   "Review",
		Body:   "Check {{mode}}",
		Scope:  protocol.PromptScopeDaemon,
		Fields: []protocol.PromptField{{Name: "mode", Options: []string{"fast", "deep"}}},
	}); err != nil {
		t.Fatal(err)
	}
	prompts1, err := st.ListSavedPrompts()
	if err != nil || len(prompts1) != 1 {
		t.Fatalf("ListSavedPrompts: %d, %v", len(prompts1), err)
	}
	prompts1[0].Fields[0].Options[0] = "mutated"

	prompts2, err := st.ListSavedPrompts()
	if err != nil || len(prompts2) != 1 {
		t.Fatalf("ListSavedPrompts #2: %d, %v", len(prompts2), err)
	}
	if prompts2[0].Fields[0].Options[0] != "fast" {
		t.Fatalf("saved prompt slab leaked mutation: %+v", prompts2[0])
	}
	srcPrompts := []protocol.SavedPrompt{{
		ID:      "pr-direct",
		Fields:  []protocol.PromptField{{Name: "mode", Options: []string{"fast", "deep"}}},
		Shadows: []protocol.PromptScope{protocol.PromptScopeBuiltin},
	}}
	clonedPrompts := cloneSavedPrompts(srcPrompts)
	clonedPrompts[0].Fields[0].Options[0] = "mutated"
	clonedPrompts[0].Shadows[0] = protocol.PromptScopeRepo
	if srcPrompts[0].Fields[0].Options[0] != "fast" || srcPrompts[0].Shadows[0] != protocol.PromptScopeBuiltin {
		t.Fatalf("cloneSavedPrompts leaked mutation: %+v", srcPrompts[0])
	}

	// 3. Workflows slab cloning isolation.
	if _, err := st.SaveWorkflow(protocol.WorkflowSpec{
		ID:   "wf1",
		Name: "CI",
		Steps: []protocol.WorkflowStep{
			{ID: "s1", Kind: "shell", Outputs: []string{"out1"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	wfs1, err := st.ListWorkflows()
	if err != nil || len(wfs1) != 1 {
		t.Fatalf("ListWorkflows: %d, %v", len(wfs1), err)
	}
	wfs1[0].Steps[0].ID = "mutated"
	wfs1[0].Steps[0].Outputs[0] = "mutated"

	wfs2, err := st.ListWorkflows()
	if err != nil || len(wfs2) != 1 {
		t.Fatalf("ListWorkflows #2: %d, %v", len(wfs2), err)
	}
	if wfs2[0].Steps[0].ID != "s1" || wfs2[0].Steps[0].Outputs[0] != "out1" {
		t.Fatalf("workflow slab leaked mutation: %+v", wfs2[0])
	}

	// 4. FleetMembersReadOnly parity & invalidation.
	if err := st.MergeFleetMember(protocol.FleetMember{ServerID: "srv-1", Name: "Box 1", JoinedAt: 100}); err != nil {
		t.Fatal(err)
	}
	ro1, err := st.FleetMembersReadOnly()
	if err != nil || ro1["srv-1"].Name != "Box 1" {
		t.Fatalf("FleetMembersReadOnly #1: %+v, %v", ro1, err)
	}
	if err := st.MergeFleetMember(protocol.FleetMember{ServerID: "srv-2", Name: "Box 2", JoinedAt: 200}); err != nil {
		t.Fatal(err)
	}
	ro2, err := st.FleetMembersReadOnly()
	if err != nil || len(ro2) != 2 || ro2["srv-2"].Name != "Box 2" {
		t.Fatalf("FleetMembersReadOnly #2: %+v, %v", ro2, err)
	}
}
