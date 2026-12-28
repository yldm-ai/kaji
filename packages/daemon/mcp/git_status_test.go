//go:build !js

package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent that asks for the status of a checkout that git cannot read must not take it for one without changes.
func TestGitStatusSaysThatGitFailed(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	ag, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, ag.ID)
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("no index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := callErr(t, cs, "git_status", map[string]any{"cwd": dir}); !strings.Contains(msg, "index file") {
		t.Errorf("git_status says %q", msg)
	}
}
