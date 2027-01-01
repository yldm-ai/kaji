//go:build !js

package main

import (
	"strings"
	"testing"
)

// A list without entries says so, as an empty table is only a row of headers.
func TestEmptyListsSaySo(t *testing.T) {
	d := startCLIDaemon(t)
	saysSo := func(args string) {
		t.Helper()
		out := strings.TrimSpace(runCLICapture(t, d.Addr(), append(strings.Fields(args), "-o", "table")...))
		if !strings.HasPrefix(out, "No ") || strings.Contains(out, "\n") {
			t.Errorf("kaji %s = %q", args, out)
		}
	}
	for _, args := range []string{"bot ls", "bot group ls", "daemon computer-apps", "daemon invitations", "lock ls", "mcp ls", "mirror ls", "pr watches", "project ls", "push ls", "rule ls", "script running", "secret ls", "terminal ls", "workflow ls", "workflow runs", "workspace label ls", "workspace ls", "workspace topics ls"} {
		saysSo(args)
	}
	ws := d.workspace(t, t.TempDir())
	saysSo("workspace env ls " + ws.ID)
	saysSo("script ls --workspace " + ws.ID)
	repo := t.TempDir()
	testGit(t, repo, "init", "-q")
	saysSo("checkout --cwd " + repo + " branches")
	saysSo("checkout --cwd " + repo + " stash list")
	saysSo("file find nosuchfile --cwd " + repo)
	saysSo("file grep nosuchtext --cwd " + repo)
}
