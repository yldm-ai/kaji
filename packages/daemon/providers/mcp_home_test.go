//go:build !js && !windows

package providers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMCPProbeStartsAServerFromTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "bin", "server"), []byte("#!/bin/sh\n: > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// It is no real server, so the probe fails after the start.
	_, err := ProbeMCPServer(t.Context(), t.TempDir(), protocol.McpServerConfig{Type: "stdio", Command: "~/bin/server", Args: []string{"~/started"}}, nil)
	if _, missing := os.Stat(filepath.Join(home, "started")); missing != nil {
		t.Fatalf("the server did not start: %v", err)
	}
}
