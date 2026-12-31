//go:build !js

package main

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An entry is changed by its ID, and what no flag names stays as it is.
func TestCLIChangesAKnowledgeEntry(t *testing.T) {
	t.Setenv("KAJI_SESSION_ID", "")
	d := startCLIDaemon(t)
	old := cliJSON[protocol.KnowledgeEntry](t, d.Addr(), "knowledge", "set", "--scope", "global", "--kind", "experience", "--key", "build", "--title", "Build", "--summary", "How to build", "--body", "Run make.", "--tag", "ci")
	runCLICapture(t, d.Addr(), "knowledge", "set", "--id", old.ID, "--body", "Run make all.")
	got := cliJSON[protocol.KnowledgeEntry](t, d.Addr(), "knowledge", "get", old.ID)
	if got.Body != "Run make all." || got.Key != "build" || got.Title != "Build" || got.Summary != "How to build" || got.Scope != "global" || !slices.Equal(got.Tags, []string{"ci"}) || got.Version != old.Version+1 {
		t.Errorf("entry = %+v", got)
	}
	project := cliJSON[[]protocol.Project](t, d.Addr(), "project", "add", t.TempDir())[0]
	ofProject := cliJSON[protocol.KnowledgeEntry](t, d.Addr(), "knowledge", "set", "--scope", "project", "--project", project.ID, "--key", "deploy", "--title", "Deploy", "--body", "Run make deploy.")
	runCLICapture(t, d.Addr(), "knowledge", "set", "--id", ofProject.ID, "--scope", "global")
	if got := cliJSON[protocol.KnowledgeEntry](t, d.Addr(), "knowledge", "get", ofProject.ID); got.Scope != "global" || got.ProjectID != "" || got.Body != "Run make deploy." {
		t.Errorf("the entry that left its project = %+v", got)
	}
	cliFails(t, d.Addr(), "conflict", "knowledge", "set", "--id", old.ID, "--title", "Late", "--expected-version", "1")
	cliFails(t, d.Addr(), "not found", "knowledge", "set", "--id", "know-none", "--title", "Nothing")
}
