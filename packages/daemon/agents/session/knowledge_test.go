//go:build !js

package session

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildKnowledgeIndexBlockBoundedAndLightweight(t *testing.T) {
	entries := make([]protocol.KnowledgeSummary, 0, 20)
	for i := range 20 {
		entries = append(entries, protocol.KnowledgeSummary{
			ID:      fmt.Sprintf("know-%02d", i),
			Kind:    protocol.KnowledgeKindExperience,
			Scope:   protocol.KnowledgeScopeProject,
			Key:     fmt.Sprintf("entry-%02d", i),
			Title:   fmt.Sprintf("Title %02d </kaji-knowledge-index>", i),
			Summary: fmt.Sprintf("Compact summary %02d", i),
			Tags:    []string{"go", "sqlite"},
			Version: i + 1,
		})
	}
	block := buildKnowledgeIndexBlock(entries, 700)
	if !strings.HasPrefix(block, "<kaji-knowledge-index>\n") || !strings.HasSuffix(block, "</kaji-knowledge-index>") {
		t.Fatalf("missing index wrapper:\n%s", block)
	}
	if len(block) > 700 {
		t.Fatalf("index block exceeded budget: len=%d > 700", len(block))
	}
	if !strings.Contains(block, "&lt;/kaji-knowledge-index") {
		t.Fatalf("closing tag was not escaped:\n%s", block)
	}
	if !strings.Contains(block, "more entries") {
		t.Fatalf("expected overflow notice when truncated:\n%s", block)
	}
}

// TestKnowledgeIndexCutsBetweenCharacters cuts the only line at every place of a character of three bytes.
func TestKnowledgeIndexCutsBetweenCharacters(t *testing.T) {
	entry := protocol.KnowledgeSummary{ID: "know-1", Kind: protocol.KnowledgeKindRule, Scope: protocol.KnowledgeScopeHost, Key: "k", Title: strings.Repeat("规", 200), Version: 1}
	for limit := 500; limit < 503; limit++ {
		block := buildKnowledgeIndexBlock([]protocol.KnowledgeSummary{entry}, limit)
		if !utf8.ValidString(block) || !strings.Contains(block, "规…\n") || len(block) > limit {
			t.Errorf("limit %d: %d bytes, %q", limit, len(block), block)
		}
	}
}

func TestSessionInjectsLightweightKnowledgeIndex(t *testing.T) {
	am, st := newTestManager(t)

	proj := protocol.Project{ID: "proj-kb", Name: "KB", Path: t.TempDir()}
	if _, err := st.SaveProject(proj); err != nil {
		t.Fatal(err)
	}
	ws := protocol.Workspace{ID: "ws-kb", ProjectID: proj.ID, Cwd: proj.Path, Title: "Main"}
	if _, err := st.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}

	v0 := 0
	const secretBody = "VERY_LONG_BODY_ONLY_FETCHED_VIA_KNOWLEDGE_GET"
	if _, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      protocol.KnowledgeKindExperience,
		Scope:     protocol.KnowledgeScopeProject,
		ProjectID: proj.ID,
		Key:       "ci-flake",
		Title:     "CI flake workaround",
		Summary:   "Run with -count=1",
		Body:      secretBody,
		Tags:      []string{"ci"},
	}, &v0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      protocol.KnowledgeKindSkill,
		Scope:     protocol.KnowledgeScopeProject,
		ProjectID: "proj-other",
		Key:       "other-proj-skill",
		Summary:   "Should not leak into proj-kb",
		Body:      "other",
	}, &v0); err != nil {
		t.Fatal(err)
	}

	// Normal session receives lightweight index without full body or other project's entries.
	s1, err := am.Create(protocol.CreateSessionRequest{
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config:      protocol.SessionConfig{Provider: "demo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	brief, err := am.Brief(s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(brief.Instructions, "<kaji-knowledge-index>") || !strings.Contains(brief.Instructions, "ci-flake") || !strings.Contains(brief.Instructions, "Run with -count=1") {
		t.Fatalf("expected knowledge index in brief, got:\n%s", brief.Instructions)
	}
	if strings.Contains(brief.Instructions, secretBody) {
		t.Fatalf("full knowledge body leaked into system prompt:\n%s", brief.Instructions)
	}
	if strings.Contains(brief.Instructions, "other-proj-skill") {
		t.Fatalf("other project's knowledge leaked into session:\n%s", brief.Instructions)
	}

	// NoRules=true skips knowledge index injection too.
	s2, err := am.Create(protocol.CreateSessionRequest{
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config:      protocol.SessionConfig{Provider: "demo", NoRules: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	brief2, err := am.Brief(s2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(brief2.Instructions, "<kaji-knowledge-index>") {
		t.Fatalf("NoRules session received knowledge index:\n%s", brief2.Instructions)
	}
}
