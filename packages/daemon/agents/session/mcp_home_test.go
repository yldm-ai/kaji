//go:build !js

package session

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The app keeps ~ as it was typed, since it does not know the home folder of this computer. No agent starts a server through a shell that would know it.
func TestMcpServersStartFromTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	typed := protocol.McpServerConfig{Type: "stdio", Command: "~/bin/server", Args: []string{"~", "~/notes", "--root=~/notes", "a~/b", "~dev/notes"}, Env: map[string]string{"NOTES": "~/notes"}}
	want := []string{home, filepath.Join(home, "notes"), "--root=~/notes", "a~/b", "~dev/notes"}
	check := func(what string, got protocol.McpServerConfig) {
		t.Helper()
		if got.Command != filepath.Join(home, "bin", "server") || !slices.Equal(got.Args, want) || got.Env["NOTES"] != "~/notes" {
			t.Errorf("%s: %+v", what, got)
		}
	}
	mgr.SetSharedMcpServers(func(string, string) map[string]protocol.McpServerConfig {
		return map[string]protocol.McpServerConfig{"shared": typed}
	})
	snap, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", McpServers: map[string]protocol.McpServerConfig{"own": typed}}})
	if err != nil {
		t.Fatal(err)
	}
	servers := mgr.turnMcpServers(snap)
	check("a shared server", servers["shared"])
	check("a server of the session", servers["own"])
	if typed.Args[1] != "~/notes" {
		t.Errorf("the stored server was changed: %+v", typed)
	}
}
