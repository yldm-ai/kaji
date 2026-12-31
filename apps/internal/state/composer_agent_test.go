package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The composer names, and its menus change, what the agent on screen runs, however it came there.
func TestComposerTakesTheSettingsOfTheOpenAgent(t *testing.T) {
	shows := func(t *testing.T, s *AppState, provider, model, mode, thinking string) {
		t.Helper()
		got := []string{s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(), s.ComposerThinking.GetUntracked()}
		for i, want := range []string{provider, model, mode, thinking} {
			if got[i] != want {
				t.Fatalf("the composer has %q, want %q", got, []string{provider, model, mode, thinking})
			}
		}
	}
	_, s, _ := startArchiveApp(t, "a", "b")
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "ag-a", WorkspaceID: "a", Provider: "claude", Model: "opus", Mode: "plan", ThinkingOption: "high"},
		{ID: "ag-b", WorkspaceID: "b", Provider: "codex", Model: "gpt-6-luna", Mode: "full-access", ThinkingOption: "low"},
		{ID: "ag-plain", WorkspaceID: "b", Provider: "pi"},
	})
	s.SelectWorkspace("a")
	shows(t, s, "claude", "opus", "plan", "high")
	s.SelectWorkspace("b")
	shows(t, s, "codex", "gpt-6-luna", "full-access", "low")

	// An agent that runs its provider's defaults takes nothing from the one shown before.
	s.SelectSession("ag-plain")
	shows(t, s, "pi", "", "default", "medium")
}

// The first session of a workspace runs as the bot that gets it, without the profile picked for one of the workspace before.
func TestTheBotsAgentTakesNoProfileOfTheWorkspaceBefore(t *testing.T) {
	app, s, _ := startArchiveApp(t, "a", "b")
	app.Post(func() {
		info := s.ServerInfo.GetUntracked()
		info.Features.BotSessions = true
		s.ServerInfo.Set(info)
		s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "claude", Enabled: true}, {Provider: "codex", Enabled: true}})
		careful := protocol.SessionProfile{ID: "careful", Provider: "claude"}
		s.Profiles.Set([]protocol.SessionProfile{careful})
		s.Bots.Bots.Set([]protocol.Bot{{ID: "main", IsPrimary: true, Provider: "codex"}})
		s.Sessions.Set(nil)
		s.SelectWorkspace("a")
		s.ApplyProfile(careful)
	})
	app.Settle()
	if got := s.SelectedProfileID.GetUntracked(); got != "careful" {
		t.Fatalf("the picked profile is %q", got)
	}
	app.Post(func() { s.SelectWorkspace("b") })
	app.Settle()
	if got := s.ComposerProvider.GetUntracked(); got != "codex" {
		t.Fatalf("the next session runs %q, want the bot's agent", got)
	}
	if got := s.SelectedProfileID.GetUntracked(); got != "" {
		t.Errorf("it would start with profile %q of the workspace before", got)
	}
}

// A workspace without a session starts with the agent of the host, not with the one of the session that was looked at before.
func TestAWorkspaceWithoutASessionTakesNoAgentOfTheOneBefore(t *testing.T) {
	app, s, _ := startArchiveApp(t, "a", "b")
	app.Post(func() {
		ready := func(id string) protocol.ProviderSnapshotEntry {
			return protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady}
		}
		s.Bots.Bots.Set(nil)
		s.Chat.Preferences.Set(ComposerPreferences{Provider: "claude"})
		s.Providers.Set([]protocol.ProviderSnapshotEntry{ready("demo"), ready("claude")})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "tour", WorkspaceID: "a", Provider: "demo"}})
		s.SelectWorkspace("a")
	})
	app.Settle()
	if got := s.ComposerProvider.GetUntracked(); got != "demo" {
		t.Fatalf("the session of the demo runs %q", got)
	}
	app.Post(func() { s.SelectWorkspace("b") })
	app.Settle()
	if got := s.ComposerProvider.GetUntracked(); got != "claude" {
		t.Fatalf("the next session runs %q, want the agent of the host", got)
	}
}
