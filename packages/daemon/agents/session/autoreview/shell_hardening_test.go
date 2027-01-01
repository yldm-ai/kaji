//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestShellHardeningCDAndOptions(t *testing.T) {
	root, outside := testWorkspace(t)
	if err := os.MkdirAll(filepath.Join(root, "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1"), 0o600); err != nil {
		t.Fatal(err)
	}

	reviewCases := []struct {
		name    string
		command string
		want    Outcome
	}{
		{"cd unknown flag desyncs cwd", "cd -Z a/b/c && cat ../../../elsewhere/secret.txt", Review},
		{"cd after mv tracks stale path", "mv a b && cd b && cat ../elsewhere/secret.txt", Review},
		{"cd into symlink outside workspace", "cd escape && ls", Review},
		{"go test spoofs -args via -skip value", "go test -skip -args -ldflags=-extld=/bin/sh ./...", Review},
		{"go build spoofs -args via -tags value", "go build -tags -args -o .claude/settings.local.json ./...", Review},
		{"git pathspec attr:!exclude must not bypass credential guard", "git diff -- ':(attr:!exclude).env'", Ask},
		{"git pathspec !exclude in magic prefix", "git diff -- ':(icase,attr:!exclude).env'", Ask},
	}
	for _, tc := range reviewCases {
		res := classifyShell(tc.command, root, []string{root})
		if res.Outcome != tc.want {
			t.Errorf("%s (%q): outcome = %v (%s), want %v", tc.name, tc.command, res.Outcome, res.Reason, tc.want)
		}
	}

	allowCases := []struct {
		name    string
		command string
	}{
		{"cd with -P stays inside workspace", "cd -P a/b && ls"},
		{"cd with -- stays inside workspace", "cd -- a/b && ls"},
		{"git pathspec exact exclude magic still allowed", "git diff -- ':(exclude).env'"},
		{"git pathspec shorthand ! magic still allowed", "git diff -- ':!.env'"},
		{"git pathspec comma exclude still allowed", "git diff -- ':(icase,exclude).env'"},
		{"go test with real -args flag still allowed", "go test ./... -args -v"},
	}
	for _, tc := range allowCases {
		res := classifyShell(tc.command, root, []string{root})
		if res.Outcome != Allow {
			t.Errorf("%s (%q): outcome = %v (%s), want Allow", tc.name, tc.command, res.Outcome, res.Reason)
		}
	}
}

func TestCommandRulesHardening(t *testing.T) {
	root, outside := testWorkspace(t)
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a relative symlink inside sub pointing outside the workspace.
	if err := os.Symlink(outside, filepath.Join(root, "sub", "rel-escape")); err != nil {
		t.Fatal(err)
	}

	exactCases := []struct {
		name    string
		command string
	}{
		{"relative symlink escape in argument", "cat sub/rel-escape/file"},
		{"short flag joined parent dir traversal", "git -C.. status"},
		{"short flag joined nested path", "go test -o../out ./..."},
		{"git mv into agent config directory", "git mv foo.json .claude/settings.local.json"},
		{"gh targeting remote repository with -R", "gh pr comment 1 -R other/repo -b hi"},
		{"gh targeting remote repository with --repo", "gh pr view 1 --repo=other/repo"},
		{"gh targeting another hostname", "gh pr view 1 --hostname=ghe.example.com"},
	}
	for _, tc := range exactCases {
		got := CommandRules(protocol.SessionPermissionRequest{ToolName: "Bash", Command: tc.command}, root)
		if len(got) != 1 || !got[0].Exact || got[0].Command != tc.command {
			t.Errorf("%s (%q): CommandRules = %+v, want exact-only rule", tc.name, tc.command, got)
		}
	}
}
