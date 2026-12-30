//go:build !js

package mcp

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKnowledgeMCPToolsCRUDAndOptimisticLock(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	st := srv.st
	proj := protocol.Project{ID: "proj-mcp-kb", Name: "KB", Path: t.TempDir()}
	if _, err := st.SaveProject(proj); err != nil {
		t.Fatal(err)
	}
	ws := protocol.Workspace{ID: "ws-mcp-kb", ProjectID: proj.ID, Cwd: proj.Path, Title: "Main"}
	if _, err := st.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	caller, err := am.Create(protocol.CreateSessionRequest{
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config:      protocol.SessionConfig{Provider: "demo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, caller.ID)

	var setOut struct {
		Entry protocol.KnowledgeEntry `json:"entry"`
	}
	call(t, cs, "knowledge_set", map[string]any{
		"kind":            "experience",
		"key":             "build-order",
		"title":           "Build order",
		"summary":         "Generate bindings before running tests",
		"body":            "Step 1: make generate\nStep 2: go test ./...",
		"tags":            []string{"build"},
		"expectedVersion": 0,
	}, &setOut)
	if setOut.Entry.ID == "" || setOut.Entry.Version != 1 || setOut.Entry.ProjectID != proj.ID {
		t.Fatalf("unexpected created entry: %+v", setOut.Entry)
	}

	var listOut struct {
		Entries []protocol.KnowledgeSummary `json:"entries"`
	}
	call(t, cs, "knowledge_list", map[string]any{"kind": "experience"}, &listOut)
	if len(listOut.Entries) != 1 || listOut.Entries[0].Key != "build-order" {
		t.Fatalf("unexpected list output: %+v", listOut.Entries)
	}

	var getOut struct {
		Entry protocol.KnowledgeEntry `json:"entry"`
	}
	call(t, cs, "knowledge_get", map[string]any{"id": setOut.Entry.ID}, &getOut)
	if getOut.Entry.Body != "Step 1: make generate\nStep 2: go test ./..." {
		t.Fatalf("unexpected get output: %+v", getOut.Entry)
	}

	// Update with matching expectedVersion=1 succeeds.
	call(t, cs, "knowledge_set", map[string]any{
		"id":              setOut.Entry.ID,
		"kind":            "experience",
		"key":             "build-order",
		"body":            "Updated instructions",
		"expectedVersion": 1,
	}, &setOut)
	if setOut.Entry.Version != 2 {
		t.Fatalf("expected version 2, got %+v", setOut.Entry)
	}

	// Stale expectedVersion=1 returns structured conflict payload.
	var conflictOut struct {
		Conflict       bool                    `json:"conflict"`
		CurrentVersion int                     `json:"currentVersion"`
		Current        protocol.KnowledgeEntry `json:"current"`
	}
	call(t, cs, "knowledge_set", map[string]any{
		"id":              setOut.Entry.ID,
		"kind":            "experience",
		"key":             "build-order",
		"body":            "Stale write",
		"expectedVersion": 1,
	}, &conflictOut)
	if !conflictOut.Conflict || conflictOut.CurrentVersion != 2 || conflictOut.Current.Body != "Updated instructions" {
		t.Fatalf("expected structured conflict, got %+v", conflictOut)
	}

	// Stale delete also returns structured conflict.
	var delConflict struct {
		Conflict       bool `json:"conflict"`
		CurrentVersion int  `json:"currentVersion"`
	}
	call(t, cs, "knowledge_delete", map[string]any{
		"id":              setOut.Entry.ID,
		"expectedVersion": 1,
	}, &delConflict)
	if !delConflict.Conflict || delConflict.CurrentVersion != 2 {
		t.Fatalf("expected delete conflict, got %+v", delConflict)
	}

	// Matching delete succeeds.
	var delOut struct {
		Deleted bool `json:"deleted"`
		Version int  `json:"version"`
	}
	call(t, cs, "knowledge_delete", map[string]any{
		"id":              setOut.Entry.ID,
		"expectedVersion": 2,
	}, &delOut)
	if !delOut.Deleted || delOut.Version != 3 {
		t.Fatalf("unexpected delete output: %+v", delOut)
	}
}
