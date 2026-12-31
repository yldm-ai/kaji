//go:build !js

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the user asks for on a form or a button says so when there is no connection, instead of doing nothing.
func TestActionsSayWhenThereIsNoConnection(t *testing.T) {
	for name, act := range map[string]func(*AppState){
		"create a bot":       func(s *AppState) { s.Bots.CreateBot(protocol.BotCreateRequest{Name: "Scout"}, nil) },
		"create a group":     func(s *AppState) { s.Bots.CreateGroup(protocol.BotGroup{Name: "Docs"}, nil) },
		"scan an import":     func(s *AppState) { s.Bots.ScanImport("/bots/scout", "") },
		"apply an import":    func(s *AppState) { s.Bots.ApplyImport(protocol.BotImportApplyRequest{SourceDir: "/bots/scout"}) },
		"rename a workspace": func(s *AppState) { s.SaveWorkspaceDetails("a", WorkspaceDetailsDraft{Title: "Login"}) },
		"rename a terminal":  func(s *AppState) { s.RenameTerminal("t", "Server") },
		"run a schedule":     func(s *AppState) { s.RunScheduleNow("s") },
		"start a script": func(s *AppState) {
			s.Workspaces.Set([]protocol.Workspace{{ID: "a", Cwd: "/work"}})
			s.SelectedWorkspaceID.Set("a")
			s.StartScript("dev")
		},
		"archive a subagent":    func(s *AppState) { s.ArchiveSubagent("child") },
		"compact a session":     func(s *AppState) { s.CompactSession("session-a", "") },
		"set up a workspace":    func(s *AppState) { s.RunWorkspaceSetup("a") },
		"limit a session":       func(s *AppState) { s.SetSessionUsageLimit("session-a", "", nil, true) },
		"unarchive a workspace": func(s *AppState) { s.UnarchiveWorkspace("a") },
	} {
		t.Run(name, func(t *testing.T) {
			app, s, _ := startSurfaceApp(t)
			s.mu.Lock()
			cl := s.client
			s.client = nil
			s.mu.Unlock()
			t.Cleanup(func() { _ = cl.Close() })
			app.Post(func() { act(s) })
			app.WaitFor("text:"+locales.DaemonNotConnected(s.Scope), 2*time.Second)
		})
	}
}
