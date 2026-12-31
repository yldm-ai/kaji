//go:build !js && !windows

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What somebody wrote in the editor must outlast a mistake in it.
func TestARefusedPromptKeepsWhatWasWritten(t *testing.T) {
	c, _ := startAreaDaemon(t, "")
	t.Setenv("TMPDIR", t.TempDir())
	const wrong = "---\ntitle: \"Review\nfields: [\n---\nTwo hours of careful wording.\n"
	editor := filepath.Join(t.TempDir(), "editor")
	written := writeTestFile(t, t.TempDir(), "written.md", wrong)
	if err := os.WriteFile(editor, []byte("#!/bin/sh\ncp '"+written+"' \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", editor)

	err := runCLIError(c.addr, "prompt", "edit", "careful")
	if err == nil {
		t.Fatal("a prompt that cannot be read was saved")
	}
	if !strings.HasPrefix(err.Error(), "prompt careful: front matter: ") {
		t.Errorf("the error does not name the prompt: %v", err)
	}
	kept := regexp.MustCompile(`kept in (\S+\.md)`).FindStringSubmatch(err.Error())
	if kept == nil {
		t.Fatalf("the error does not say where the text is: %v", err)
	}
	if got, err := os.ReadFile(kept[1]); err != nil || string(got) != wrong {
		t.Fatalf("kept %q, %v", got, err)
	}

	if err := os.WriteFile(kept[1], []byte("Two hours of careful wording."), 0o600); err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, c.addr, "prompt", "edit", "careful", "--file", kept[1])
	if out := runCLICapture(t, c.addr, "prompt", "show", "careful"); !strings.Contains(out, "careful wording") {
		t.Fatalf("saved: %s", out)
	}
}

// An editor that ends with an error may have saved before.
func TestAFailedEditorKeepsWhatWasWritten(t *testing.T) {
	c, _ := startAreaDaemon(t, "")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	editor := filepath.Join(t.TempDir(), "editor")
	t.Setenv("VISUAL", editor)
	for script, want := range map[string]string{
		"printf 'half of it' > \"$1\"; exit 3": "half of it",
		"exit 3":                               "",
		": > \"$1\"; exit 3":                   "",
	} {
		if err := os.WriteFile(editor, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		err := runCLIError(c.addr, "prompt", "edit", "careful")
		if err == nil || !strings.Contains(err.Error(), "exit status 3") {
			t.Fatalf("%s: %v", script, err)
		}
		kept := regexp.MustCompile(`kept in (\S+\.md)`).FindStringSubmatch(err.Error())
		if want == "" {
			if left, _ := os.ReadDir(tmp); kept != nil || len(left) != 0 {
				t.Errorf("%s: %v, and %v is left", script, err, left)
			}
			continue
		}
		if kept == nil {
			t.Fatalf("%s: the error does not say where the text is: %v", script, err)
		}
		if got, err := os.ReadFile(kept[1]); err != nil || string(got) != want {
			t.Errorf("%s: kept %q, %v", script, got, err)
		}
		if err := os.Remove(kept[1]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPromptRunTakesTheShortIDOfASession(t *testing.T) {
	p := lookingProvider{turns: make(chan providers.TurnRequest, 16)}
	c, cl := startAreaDaemon(t, "", p)
	ctx := t.Context()
	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "greet", Body: "Say hello"}); err != nil {
		t.Fatal(err)
	}
	ses, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "looking"}, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	runCLICapture(t, c.addr, "prompt", "run", "greet", "--session", strings.TrimPrefix(ses.ID, "se-")[:6])
	if turn := p.turn(t); !strings.Contains(turn.Prompt, "Say hello") {
		t.Fatalf("prompt = %q", turn.Prompt)
	}
}
