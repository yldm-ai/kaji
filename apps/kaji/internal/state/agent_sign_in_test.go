package state

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestReadSignIn(t *testing.T) {
	refused := &exec.ExitError{}
	for _, c := range []struct {
		program, out string
		err          error
		want         SignIn
	}{
		{"claude", `{"loggedIn": true, "authMethod": "claude.ai"}`, nil, SignedIn},
		{"claude", "Warning: an old setting\n" + `{"loggedIn": false}`, refused, SignedOut},
		{"claude", "Error: no such file", refused, SignInUnknown},
		{"claude", `{"authMethod": "claude.ai"}`, nil, SignInUnknown},
		{"claude", `{"loggedIn": true}`, context.DeadlineExceeded, SignInUnknown},
		{"codex", "Logged in using ChatGPT", nil, SignedIn},
		{"codex", "WARNING: something else\nNot logged in", refused, SignedOut},
		{"codex", "Error loading configuration", refused, SignInUnknown},
		{"everyapi", "ok", nil, SignedIn},
		{"everyapi", "错误: 未登录 — 先运行 'everyapi auth login'", refused, SignedOut},
		{"everyapi", "flag provided but not defined", refused, SignInUnknown},
		{"codex", "", errors.New("exec format error"), SignInUnknown},
	} {
		if got := readSignIn(c.program, c.out, c.err); got != c.want {
			t.Errorf("%s %q: %v, want %v", c.program, c.out, got, c.want)
		}
	}
}

func TestClaudeAuthNeedsARecentRelease(t *testing.T) {
	for version, want := range map[string]bool{
		"2.1.41 (Claude Code)":  true,
		"2.1.358 (Claude Code)": true,
		"2.1.40 (Claude Code)":  false,
		"1.0.128 (Claude Code)": false,
		"unknown":               false,
	} {
		if got := hasClaudeAuth(version); got != want {
			t.Errorf("%s: %v, want %v", version, got, want)
		}
	}
}

func TestAskSignInRunsNoPromptOnAnOldClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo \"$KAJI_TEST_CLAUDE (Claude Code)\"; exit; fi\n: > '" + asked + "'\necho '{\"loggedIn\": false}'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, status := AgentLoginCommand("claude")
	ask := func(version string) SignIn {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		return askSignIn(ctx, status, []string{"KAJI_TEST_CLAUDE=" + version})
	}
	if got := ask("2.1.0"); got != SignInUnknown {
		t.Errorf("old release: %v", got)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("an old release was given the words as a prompt")
	}
	if got := ask("2.1.358"); got != SignedOut {
		t.Errorf("recent release: %v", got)
	}
}
