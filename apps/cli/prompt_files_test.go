//go:build !js

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A saved prompt takes files of this computer along, and goes from one host to another as a file.
func TestPromptFilesCLI(t *testing.T) {
	p := lookingProvider{turns: make(chan providers.TurnRequest, 16)}
	c, cl := startAreaDaemon(t, "", p)
	ctx := t.Context()
	src, work := t.TempDir(), t.TempDir()
	before, after := writeTestFile(t, src, "before.png", testPNG), writeTestFile(t, src, "after.png", testPNG+"2")
	notes := writeTestFile(t, src, "notes.txt", "read me")
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: work, Title: "Shots"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "compare", Title: "Compare", Body: "Compare {{shots}} ({{note}})", PromptRunSettings: protocol.PromptRunSettings{Provider: "looking"},
		Fields: []protocol.PromptField{{Name: "shots", Type: protocol.PromptFieldImage, Required: true}, {Name: "note"}}}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) []string {
		return append([]string{"prompt", "run", "compare", "--workspace", ws.Workspace.ID, "--new"}, args...)
	}
	c.refused("not an image", run("--field", "shots="+notes)...)
	c.refused("missing required", run("--field", "note=x")...)
	c.refused("no such file", run("--field", "shots="+filepath.Join(src, "gone.png"))...)

	runCLICapture(t, c.addr, run("--field", "shots="+before, "--field", "shots="+after, "--field", "note=side by side")...)
	turn := p.turn(t)
	if len(turn.Attachments) != 2 {
		t.Fatalf("the session got %+v", turn.Attachments)
	}
	for i, content := range []string{testPNG, testPNG + "2"} {
		a := turn.Attachments[i]
		if got, err := os.ReadFile(a.Path); err != nil || string(got) != content || a.Type != "image" || !strings.Contains(turn.Prompt, a.Name) {
			t.Fatalf("attachment %d = %+v with %q, %v in %q", i, a, got, err, turn.Prompt)
		}
	}
	if !strings.HasSuffix(turn.Prompt, "(side by side)") {
		t.Fatalf("prompt = %q", turn.Prompt)
	}

	history := func() []protocol.PromptUse {
		t.Helper()
		var uses []protocol.PromptUse
		if err := json.Unmarshal([]byte(runCLICapture(t, c.addr, "prompt", "history", "compare")), &uses); err != nil {
			t.Fatal(err)
		}
		return uses
	}
	if uses := history(); len(uses) != 1 || uses[0].Fields["note"] != "side by side" || len(protocol.PromptFieldPaths(uses[0].Fields["shots"])) != 2 {
		t.Fatalf("history = %+v", uses)
	}
	runCLICapture(t, c.addr, "prompt", "history", "compare", "--clear")
	if uses := history(); len(uses) != 0 {
		t.Fatalf("history after it was cleared = %+v", uses)
	}

	dir := filepath.Join(t.TempDir(), "prompts")
	var paths []string
	if err := json.Unmarshal([]byte(runCLICapture(t, c.addr, "prompt", "export", "--dir", dir)), &paths); err != nil || len(paths) != 1 || filepath.Base(paths[0]) != "compare.md" {
		t.Fatalf("exported %v, %v", paths, err)
	}
	c.refused("nothing was written", "prompt", "export", "review", "compare", "--dir", dir)
	if _, err := os.Stat(filepath.Join(dir, "review.md")); err == nil {
		t.Fatal("a refused export wrote a file")
	}
	runCLICapture(t, c.addr, "prompt", "export", "review", "compare", "--dir", dir, "--force")

	c.refused("this host has compare already", "prompt", "import", paths[0])
	other := writeTestFile(t, dir, "Release Notes.md", "Draft the release notes.\n")
	if err := cl.DeletePrompt(ctx, "compare"); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, c.addr, "prompt", "import", paths[0], other)
	list, err := cl.ListPrompts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]protocol.SavedPrompt{}
	for _, sp := range list.Prompts {
		have[sp.Name] = sp
	}
	if have["compare"].Title != "Compare" || len(have["compare"].Fields) != 2 || have["compare"].Provider != "looking" || have["release-notes"].Body != "Draft the release notes." {
		t.Fatalf("imported = %+v", list.Prompts)
	}
	runCLICapture(t, c.addr, "prompt", "import", "--replace", paths[0])
}
