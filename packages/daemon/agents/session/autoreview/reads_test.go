//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReads(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool, command string
		want          bool
	}{
		{"Read", "", true},
		{"Grep", "", true},
		{"WebFetch", "", true},
		{"Edit", "", false},
		{"Write", "", false},
		{"mcp__github__create_issue", "", false},
		{"Bash", "git status --short", true},
		{"Bash", "git log --oneline | head -5", true},
		{"Bash", "rg -n 'func main' . 2>/dev/null", true},
		{"Bash", "cd src && ls -la", true},
		{"Bash", "cd src && touch notes.txt", false},
		{"Bash", "cd missing && ls", false},
		{"Bash", "git checkout main", false},
		{"Bash", "go test ./...", false},
		{"Bash", "gofmt -w main.go", false},
		{"Bash", "touch notes.txt", false},
		{"Bash", "rm -rf build", false},
		{"Bash", "echo hi > notes.txt", false},
		{"Bash", "ls && rm notes.txt", false},
		{"Bash", "find . -delete", false},
		{"Bash", "tree -L 2 src", true},
		{"Bash", "tree -R -L 2 src", false},
		{"Bash", "yq .name package.yaml", true},
		{"Bash", "yq -s .name package.yaml", false},
		{"Bash", "yq --split-exp=.name package.yaml", false},
		{"Bash", "file main.go", true},
		{"Bash", "file -C -m magic", false},
		{"Bash", "ls $(touch notes.txt)", false},
		{"Bash", "cat .env", false},
		{"Bash", "cat .env && rm notes.txt", false},
		{"Bash", "cat /tmp/kaji-mcp-12345.json", false},
		{"Bash", "rg --files .env", false},
		{"Bash", "ag -g secret .env", false},
		{"Bash", "sudo ls", false},
		{"Bash", "", false},
	} {
		req := protocol.SessionPermissionRequest{ToolName: tc.tool, Command: tc.command}
		if _, got := Reads(req, dir); got != tc.want {
			t.Errorf("Reads(%s %q) = %v, want %v", tc.tool, tc.command, got, tc.want)
		}
	}

	// Read tool calls targeting credential files (including Kaji's ephemeral MCP config) must not be treated as safe reads.
	for _, path := range []string{".env", filepath.Join(dir, ".env.local"), "/tmp/kaji-mcp-999.json"} {
		req := protocol.SessionPermissionRequest{ToolName: "Read", FilePath: path, Input: map[string]any{"file_path": path}}
		if _, got := Reads(req, dir); got {
			t.Errorf("Reads(Read %q) = true, want false", path)
		}
	}
}
