//go:build !js

package providers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const claudeRootRefusal = "--dangerously-skip-permissions cannot be used with root/sudo privileges for security reasons"

func TestClaudeRootRefusalSaysWhatToDo(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-claude-root.sh")
	// Wait for the prompt of an interactive turn, so that the turn has started when the process exits; a one-shot turn has no stdin and reads EOF.
	body := "#!/bin/sh\nread -r line\necho '" + claudeRootRefusal + "' >&2\nexit 1\n"
	if err := writeProgram(script, body); err != nil {
		t.Fatal(err)
	}
	allow := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	for name, req := range map[string]TurnRequest{
		"one-shot":    {SessionID: "se-root-once", Prompt: "hi", Mode: "full-access"},
		"interactive": {SessionID: "se-root-live", Prompt: "hi", Mode: "full-access", AskPermission: allow},
	} {
		t.Run(name, func(t *testing.T) {
			cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: script})
			t.Cleanup(func() { cl.CloseSession(req.SessionID) })
			req.Cwd = t.TempDir()
			_, err := cl.RunTurn(context.Background(), req, newRecordingSink())
			if err == nil {
				t.Fatal("a refused launch must fail the turn")
			}
			for _, want := range []string{claudeRootRefusal, "non-root user", "kaji run --env IS_SANDBOX=1", "providers.claude"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, err)
				}
			}
			// `kaji inspect` cuts the error at 200 characters.
			if i := strings.Index(err.Error(), "IS_SANDBOX=1"); i < 0 || i+len("IS_SANDBOX=1") > 200 {
				t.Errorf("IS_SANDBOX=1 must be within the first 200 characters: %v", err)
			}
		})
	}
}

func TestClaudeExitErrorKeepsOtherMessages(t *testing.T) {
	if got := claudeExitError("root cause: boom").Error(); got != "claude exited with error: root cause: boom" {
		t.Fatalf("unrelated error changed: %q", got)
	}
}

func TestClaudeDeprecatedAdvisorDefaultVersionHandling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		want    bool
	}{
		{name: "before minimum", version: "2.1.352", want: false},
		{name: "minimum", version: "2.1.353", want: true},
		{name: "newer", version: "2.2.0", want: true},
		{name: "prerelease minimum", version: "2.1.353-beta.1", want: false},
		{name: "unreadable", version: "development", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(claudeDeprecatedAdvisorEnv, "")
			bin := filepath.Join(t.TempDir(), "claude")
			if err := writeProgram(bin, "#!/bin/sh\necho 'Claude Code "+tc.version+"'\n"); err != nil {
				t.Fatal(err)
			}
			// An unset ambient value is the defaulting case; explicit profile and turn envs are applied afterward by the caller.
			_ = os.Unsetenv(claudeDeprecatedAdvisorEnv)
			cmd := exec.Command("true")
			applyClaudeDeprecatedAdvisorDefault(t.Context(), cmd, bin, nil)
			got := false
			for _, value := range cmd.Env {
				if value == claudeDeprecatedAdvisorEnv+"=1" {
					got = true
				}
			}
			if got != tc.want {
				t.Fatalf("default env present = %v, want %v; env=%v", got, tc.want, cmd.Env)
			}
		})
	}
}
