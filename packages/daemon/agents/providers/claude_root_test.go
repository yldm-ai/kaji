//go:build !js

package providers

import (
	"context"
	"os"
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

// Claude Code gets the advisor's variable unless somebody set it, and is started once for a turn, so no turn waits for it twice.
func TestClaudeDeprecatedAdvisorDefault(t *testing.T) {
	bin := scriptedAgent(t, `echo "$CLAUDE_CODE_ENABLE_DEPRECATED_ADVISOR" >> "$OUT"
echo '{"type":"result","subtype":"success","session_id":"s"}'
`)
	for _, tc := range []struct{ name, ambient, turn, want string }{
		{name: "default", want: "1"},
		{name: "daemon's environment", ambient: "0", want: "0"},
		{name: "turn's environment", turn: "0", want: "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(claudeDeprecatedAdvisorEnv, tc.ambient)
			if tc.ambient == "" {
				_ = os.Unsetenv(claudeDeprecatedAdvisorEnv)
			}
			out := filepath.Join(t.TempDir(), "out")
			env := map[string]string{"OUT": out}
			if tc.turn != "" {
				env[claudeDeprecatedAdvisorEnv] = tc.turn
			}
			cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
			if _, err := cl.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Env: env}, newRecordingSink()); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(out); string(got) != tc.want+"\n" {
				t.Errorf("starts of Claude Code saw %q, want one with %q", got, tc.want)
			}
		})
	}
}

// As root Claude Code refuses to skip permissions, so a session with full access asks for each tool and Kaji allows it. See .agents/notes/implemented/bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md.
func TestFullAccessAsRootDoesNotAsk(t *testing.T) {
	old := claudeEUID
	claudeEUID = func() int { return 0 }
	t.Cleanup(func() { claudeEUID = old })
	t.Setenv("IS_SANDBOX", "")
	bin := scriptedAgent(t, `say() {
	echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"'$1'"}]}}'
	echo '{"type":"result","subtype":"success","session_id":"s"}'
}
case "$* $IS_SANDBOX" in
*bypassPermissions*" ") echo '`+claudeRootRefusal+`' >&2; exit 1;;
*bypassPermissions*) read -r line; say skipped; cat >/dev/null; exit;;
esac
read -r line
echo '{"type":"control_request","request_id":"p1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"}}}'
while read -r line; do
	case "$line" in
	*'"behavior":"allow"'*) say allowed;;
	*'"behavior":"deny"'*) say denied;;
	esac
done
`)
	for _, tc := range []struct {
		name, mode string
		env        map[string]string
		readOnly   bool
		asked      bool
		want       string
	}{
		{name: "full access", mode: "full-access", want: "allowed"},
		{name: "full access in a sandbox", mode: "full-access", env: map[string]string{"IS_SANDBOX": "1"}, want: "skipped"},
		{name: "the mode that asks", mode: "default", asked: true, want: "denied"},
		{name: "a turn that only reads", mode: "full-access", readOnly: true, asked: true, want: "denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
			t.Cleanup(func() { cl.CloseSession("se-root") })
			asked := false
			res, err := cl.RunTurn(t.Context(), TurnRequest{
				SessionID: "se-root", Cwd: t.TempDir(), Prompt: "hi", Mode: tc.mode, Env: tc.env, ReadOnly: tc.readOnly,
				AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
					asked = true
					return protocol.PermissionDeny, nil
				},
			}, newRecordingSink())
			if err != nil || asked != tc.asked || res.LastText != tc.want {
				t.Errorf("asked=%v reply=%q err=%v, want asked=%v reply=%q", asked, res.LastText, err, tc.asked, tc.want)
			}
		})
	}
}

// A turn that only writes a text starts without what a whole agent carries, and not in plan mode, where Claude Code answers for Haiku with Sonnet.
func TestClaudeTextOnlyTurnCarriesNothing(t *testing.T) {
	bin := scriptedAgent(t, `printf '%s\n' "$@" "mds=$CLAUDE_CODE_DISABLE_CLAUDE_MDS" > "$OUT"
echo '{"type":"result","subtype":"success","session_id":"s"}'
`)
	deny := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionDeny, nil
	}
	lean := strings.Join(claudeTextArgs, "\n") + "\n--settings\n{\"disableAllHooks\":true}\n"
	for _, tc := range []struct {
		name               string
		text, instructions bool
		mode, mds          string
	}{
		{name: "agent", mode: "plan"},
		{name: "text", text: true, mode: "default", mds: "1"},
		{name: "text that follows instructions", text: true, instructions: true, mode: "default"},
	} {
		for kind, ask := range map[string]func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error){"one-shot": nil, "interactive": deny} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				t.Setenv("CLAUDE_CODE_DISABLE_CLAUDE_MDS", "")
				out := filepath.Join(t.TempDir(), "out")
				cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
				t.Cleanup(func() { cl.CloseSession("a") })
				req := TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Model: "haiku", Mode: "plan", TextOnly: tc.text, Instructions: tc.instructions, AskPermission: ask, Env: map[string]string{"OUT": out}}
				if _, err := cl.RunTurn(t.Context(), req, newRecordingSink()); err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				got := string(b)
				if strings.Contains(got, lean) != tc.text || !strings.Contains(got, "--permission-mode\n"+tc.mode+"\n") || !strings.HasSuffix(got, "mds="+tc.mds+"\n") {
					t.Errorf("started with\n%s", got)
				}
			})
		}
	}
}
