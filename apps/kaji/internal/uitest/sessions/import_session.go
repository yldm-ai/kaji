//go:build !js

package sessions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ImportGoesToItsFolder imports a session that was begun in Claude Code while the workspace of another folder is open: the list has it by its first question and leaves out what Kaji ran, and it opens in a workspace of its own folder.
func ImportGoesToItsFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	// Short neutral paths keep the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "import-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	open, other := filepath.Join(root, "website"), filepath.Join(root, "harbor")
	transcripts := filepath.Join(home, ".claude", "projects", "harbor")
	for _, dir := range []string{open, other, transcripts} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for id, line := range map[string]map[string]any{
		"past-1": {"entrypoint": "cli", "message": map[string]any{"role": "user", "content": "Move the buoys closer to the pier"}},
		"past-2": {"entrypoint": "sdk-cli", "message": map[string]any{"role": "user", "content": "Write a title for this conversation"}},
	} {
		line["type"], line["cwd"] = "user", other
		b, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(transcripts, id+".jsonl"), append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	app, d := fixture.StartTestApp(t, 1280, 820)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	site, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: open, Title: "Website"})
	if err != nil {
		t.Fatal(err)
	}
	fixture.RevealRow(app, site.Workspace.ID)
	app.Press("id:ws-row-" + site.Workspace.ID)
	fixture.ResumeSessionFromPalette(app)
	app.WaitFor("id:import-session-dialog >> text:Move the buoys closer to the pier", 15*time.Second)
	if app.Exists("id:import-session-claude:past-2") {
		t.Error("the list offers what a program ran")
	}
	app.Settle()
	app.Screenshot("import-session/list")
	app.Press("id:import-session-claude:past-1")
	app.WaitForGone("id:import-session-dialog", 10*time.Second)

	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var harbor string
	for _, w := range list {
		if w.Cwd == other {
			harbor = w.ID
		}
	}
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if harbor == "" || len(sessions) != 1 || sessions[0].WorkspaceID != harbor || sessions[0].Title != "Move the buoys closer to the pier" {
		t.Fatalf("workspaces %+v, sessions %+v", list, sessions)
	}
	if left, err := cl.ListProviderSessions(ctx, ""); err != nil || len(left) != 0 {
		t.Errorf("offered again: %+v, %v", left, err)
	}
	app.Settle()
	app.Screenshot("import-session/opened")
}
