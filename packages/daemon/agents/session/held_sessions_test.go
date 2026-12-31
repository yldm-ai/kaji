//go:build !js

package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestImportedSessionIsNotOfferedAgain(t *testing.T) {
	mgr, _ := newRetryManager(t, 0, retryTry{say: "ok"})
	list := func() []protocol.ProviderSessionSummary {
		return mgr.WithoutHeldSessions([]protocol.ProviderSessionSummary{{Provider: "limit-test", ProviderSessionID: "past-1"}, {Provider: "limit-test", ProviderSessionID: "past-2"}, {Provider: "other", ProviderSessionID: "past-1"}})
	}
	if got := list(); len(got) != 3 {
		t.Fatalf("before the import: %+v", got)
	}
	createLimitSession(t, mgr, protocol.CreateSessionRequest{ResumeFrom: &protocol.SessionPersistenceHandle{Provider: "limit-test", ProviderSessionID: "past-1"}})
	if got := list(); len(got) != 2 || got[0].ProviderSessionID != "past-2" || got[1].Provider != "other" {
		t.Errorf("after the import: %+v", got)
	}
}

// EveryAPI's Claude Code goes on with the sessions that Claude Code lists.
func TestSessionImportedIntoAnotherProviderIsNotOfferedAgain(t *testing.T) {
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	if err := os.MkdirAll(filepath.Join(claude, "projects", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claude, "projects", "app", "past-1.jsonl"), []byte(`{"type":"user","message":{"role":"user","content":"Fix the total"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr, _ := newRetryManager(t, 0)
	handle := &protocol.SessionPersistenceHandle{Provider: protocol.EveryAPIClaudeProviderID, ProviderSessionID: "past-1"}
	if _, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: handle.Provider}, ResumeFrom: handle}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.WithoutHeldSessions([]protocol.ProviderSessionSummary{{Provider: "claude", ProviderSessionID: "past-1"}, {Provider: "codex", ProviderSessionID: "past-1"}}); len(got) != 1 || got[0].Provider != "codex" {
		t.Errorf("offered: %+v", got)
	}
}
