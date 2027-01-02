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

	"github.com/yldm-ai/kaji/packages/protocol"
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
		{"agy", "Signed in as user@example.com", nil, SignedIn},
		{"agy", "Error: not signed in; run 'agy login' to sign in", refused, SignedOut},
		{"agy", "unknown flag", refused, SignInUnknown},
		{"codex", "", errors.New("exec format error"), SignInUnknown},
		{"grok", "You are not authenticated.\nDefault model: grok-4.6\n", nil, SignedOut},
		{"grok", "You are logged in with grok.com.\n", nil, SignedIn},
		{"grok", "something else", nil, SignInUnknown},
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

func TestAntigravityIsolatedAccountLoginAndStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	acctDir := filepath.Join(home, ".antigravity-work")
	if err := os.MkdirAll(filepath.Join(acctDir, "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "login" ] && [ "$2" = "--status" ]; then
  if [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = "1" ] && [ -f "$HOME/.gemini/antigravity-cli/antigravity-oauth-token" ]; then
    echo "Signed in"
    exit 0
  fi
  echo "Error: not signed in; run 'agy login' to sign in" >&2
  exit 1
fi
exit 1
`
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	entry := protocol.ProviderSnapshotEntry{
		Provider:   "antigravity-work",
		Extends:    "antigravity",
		AccountDir: "~/.antigravity-work",
	}
	login, status, env, display := AgentLoginForProvider(entry)
	wantLogin := []string{"agy", "acp", "--login", "--gemini-dir", acctDir}
	if len(login) != len(wantLogin) {
		t.Fatalf("login = %v, want %v", login, wantLogin)
	}
	for i := range wantLogin {
		if login[i] != wantLogin[i] {
			t.Fatalf("login[%d] = %q, want %q", i, login[i], wantLogin[i])
		}
	}
	if display != "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy acp --login --gemini-dir ~/.antigravity-work" {
		t.Errorf("display = %q", display)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if got := askSignIn(ctx, status, env); got != SignedOut {
		t.Fatalf("without token: got %v, want SignedOut", got)
	}
	if err := os.WriteFile(filepath.Join(acctDir, "antigravity-cli", "antigravity-oauth-token"), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := askSignIn(ctx, status, env); got != SignedIn {
		t.Fatalf("with token: got %v, want SignedIn", got)
	}
}
