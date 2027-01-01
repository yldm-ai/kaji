//go:build !js

package providers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func allowAll(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
	return protocol.PermissionAllowOnce, nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// writeCodexWithLogin writes an app-server whose first turn leaves a sign-in running. The sign-in goes on once approved exists and then writes signed-in, as gh does when somebody confirmed its code. It ends with the app-server, like a command of Codex, and like Codex a second app-server cannot open the thread meanwhile. The prompt of each turn goes to prompts, and the process it ran in to pids.
func writeCodexWithLogin(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake Codex is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "codex")
	writeScript(t, bin, `#!/bin/sh
cd '`+dir+`'
id() { printf '%s\n' "$1" | sed 's/.*"id":"\([0-9]*\)".*/\1/'; }
while read -r line; do
  case $line in
  *'"method":"thread/'*)
    if [ -e writer ] && kill -0 "$(cat writer)" 2>/dev/null; then
      echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"error\":{\"code\":-32600,\"message\":\"thread th already has an active writer\"}}"
      continue
    fi
    echo $$ > writer
    echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{\"thread\":{\"id\":\"th\"}}}" ;;
  *'"method":"turn/start"'*)
    printf '%s\n' "$line" >> prompts
    echo $$ >> pids
    echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{\"turn\":{\"id\":\"tu\"}}}"
    if [ ! -e started ]; then
      touch started
      echo '{"method":"item/started","params":{"threadId":"th","turnId":"tu","item":{"type":"commandExecution","id":"login","command":"/bin/bash -lc '"'gh auth login'"'","status":"inProgress"}}}'
      (
        while [ ! -e approved ]; do kill -0 $$ 2>/dev/null || exit; sleep 0.05; done
        touch signed-in
        echo '{"method":"item/completed","params":{"threadId":"th","turnId":"tu","item":{"type":"commandExecution","id":"login","command":"gh auth login","status":"completed","exitCode":0,"aggregatedOutput":"Logged in as kaji"}}}'
      ) &
      login=$!
    fi
    # A turn goes on until somebody stops it.
    [ -e hold ] && { touch holding; continue; }
    echo '{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}' ;;
  *'"id"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{}}" ;;
  esac
done
[ -n "$login" ] && kill $login 2>/dev/null
exit 0
`)
	return bin
}

func codexProcessGone(sessionID string) func() bool {
	return func() bool {
		return !slices.ContainsFunc(HarnessProcesses(), func(p HarnessProcess) bool { return p.SessionID == sessionID })
	}
}

// A sign-in that waits for somebody to confirm its code goes on after the turn, over another turn too, and the agent is told of it.
func TestCodexSignInSurvivesTheTurn(t *testing.T) {
	dir := t.TempDir()
	c := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeCodexWithLogin(t, dir)})
	t.Cleanup(func() { c.CloseSession("se-login") })
	reporter := &recordingReporter{}
	var resume *protocol.SessionPersistenceHandle
	turn := func(prompt string) {
		t.Helper()
		// The manager ends the context of a turn once it is over.
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		res, err := c.RunTurn(ctx, TurnRequest{SessionID: "se-login", Cwd: dir, Prompt: prompt, Resume: resume, AskPermission: allowAll, Background: reporter}, newRowSink())
		if err != nil {
			t.Fatal(err)
		}
		resume = res.Persistence
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }

	turn("sign in")
	bg := reporter.lastBackground()
	if len(bg) != 1 || bg[0].Command != "gh auth login" || bg[0].Kind != protocol.BackgroundWorkKindShell || !bg[0].CanStop {
		t.Fatalf("after the turn runs %+v", bg)
	}
	// Longer than a process that is asked to end may take.
	time.Sleep(harnessExitGrace + 500*time.Millisecond)
	turn("go on with the rest")
	if pids := strings.Fields(read("pids")); len(pids) != 2 || pids[0] != pids[1] {
		t.Fatalf("the turns ran in %v, want one process", pids)
	}
	if exists(filepath.Join(dir, "signed-in")) {
		t.Fatal("signed in before the approval")
	}
	if err := os.WriteFile(filepath.Join(dir, "approved"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the sign-in", func() bool { return exists(filepath.Join(dir, "signed-in")) })
	eventually(t, "its end to be told", func() bool { return len(reporter.lastBackground()) == 0 })
	eventually(t, "the app-server to end", codexProcessGone("se-login"))
	turn("and now?")
	if got := read("prompts"); !strings.Contains(got, "exit code 0") || !strings.Contains(got, "Logged in as kaji") {
		t.Fatalf("the third turn was not told how the sign-in ended: %s", got)
	}
}

// Closing a session or stopping the command still ends it.
func TestCodexLeftCommandCanBeEnded(t *testing.T) {
	for name, end := range map[string]func(*CodexProvider) error{
		"close": func(c *CodexProvider) error { c.CloseSession("se-login"); return nil },
		"stop":  func(c *CodexProvider) error { return c.StopBackgroundWork(t.Context(), "se-login", "login") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeCodexWithLogin(t, dir)})
			if _, err := c.RunTurn(t.Context(), TurnRequest{SessionID: "se-login", Cwd: dir, Prompt: "sign in", AskPermission: allowAll, Background: &recordingReporter{}}, newRowSink()); err != nil {
				t.Fatal(err)
			}
			if err := end(c); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the app-server to end", codexProcessGone("se-login"))
			if err := c.StopBackgroundWork(t.Context(), "se-login", "login"); err == nil {
				t.Fatal("a command that ended could be stopped")
			}
		})
	}
}

// A later turn that is stopped leaves the sign-in of an earlier one alone, and a turn with other settings replaces the process and says what ended with it.
func TestCodexSignInAndLaterTurns(t *testing.T) {
	dir := t.TempDir()
	c := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeCodexWithLogin(t, dir)})
	t.Cleanup(func() { c.CloseSession("se-later") })
	reporter := &recordingReporter{}
	req := TurnRequest{SessionID: "se-later", Cwd: dir, Prompt: "sign in", AskPermission: allowAll, Background: reporter}
	res, err := c.RunTurn(t.Context(), req, newRowSink())
	if err != nil {
		t.Fatal(err)
	}
	req.Resume = res.Persistence

	hold := filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for !exists(filepath.Join(dir, "holding")) {
			time.Sleep(10 * time.Millisecond)
		}
		if bg := reporter.lastBackground(); len(bg) != 1 || bg[0].CanStop {
			t.Errorf("during a turn in its process the sign-in is %+v", bg)
		}
		cancel()
	}()
	if _, err := c.RunTurn(ctx, req, newRowSink()); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if bg := reporter.lastBackground(); len(bg) != 1 || !bg[0].CanStop {
		t.Fatalf("after the stopped turn runs %+v", bg)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}

	// Another model is a parameter of the turn, another environment is not.
	req.Model = "gpt-5.6-sol"
	req.Env = map[string]string{"KEY": "other"}
	if _, err := c.RunTurn(t.Context(), req, newRowSink()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "prompts"))
	if !strings.Contains(string(b), "gh auth login: ended with its Codex process before it was finished") {
		t.Fatalf("the turn was not told what ended: %s", b)
	}
	if bg := reporter.lastBackground(); len(bg) != 0 {
		t.Fatalf("still listed: %+v", bg)
	}
}

// A turn that was stopped takes its commands along.
func TestCodexStoppedTurnLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(t.TempDir(), "codex")
	writeScript(t, bin, `#!/bin/sh
id() { printf '%s\n' "$1" | sed 's/.*"id":"\([0-9]*\)".*/\1/'; }
while read -r line; do
  case $line in
  *'"method":"thread/'*) echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{\"thread\":{\"id\":\"th\"}}}" ;;
  *'"method":"turn/start"'*)
    echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{\"turn\":{\"id\":\"tu\"}}}"
    echo '{"method":"item/started","params":{"threadId":"th","item":{"type":"commandExecution","id":"login","command":"gh auth login","status":"inProgress"}}}'
    touch '`+dir+`/running' ;;
  *'"id"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":\"$(id "$line")\",\"result\":{}}" ;;
  esac
done
`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for !exists(filepath.Join(dir, "running")) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	reporter := &recordingReporter{}
	_, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(ctx, TurnRequest{SessionID: "se-stopped", Cwd: dir, Prompt: "sign in", AskPermission: allowAll, Background: reporter}, newRowSink())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if bg := reporter.lastBackground(); len(bg) != 0 {
		t.Fatalf("a stopped turn left %+v", bg)
	}
}

// The commands of an ACP agent run in Kaji itself and go on as well.
func TestACPCommandSurvivesTheTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell line")
	}
	dir := t.TempDir()
	ts := newACPTerminals(dir, os.Environ())
	if _, err := ts.create("while [ ! -e approved ]; do sleep 0.05; done; echo Logged in; touch signed-in", nil, "", 0, func(env []string) []string { return env }); err != nil {
		t.Fatal(err)
	}
	var left leftRunning
	t.Cleanup(func() { left.close("") })
	reporter := &recordingReporter{}
	ts.leave(&left, "se-acp", reporter)
	ts.closeAll()
	if bg := reporter.lastBackground(); len(bg) != 1 || !bg[0].CanStop {
		t.Fatalf("after the turn runs %+v", bg)
	}
	if err := os.WriteFile(filepath.Join(dir, "approved"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the sign-in", func() bool { return exists(filepath.Join(dir, "signed-in")) })
	eventually(t, "its end to be told", func() bool { return len(reporter.lastBackground()) == 0 })
	if note := left.note("se-acp"); !strings.Contains(note, "exit code 0") || !strings.Contains(note, "Logged in") {
		t.Fatalf("note = %q", note)
	}
	if note := left.note("se-acp"); note != "" {
		t.Fatalf("told twice: %q", note)
	}
}

// Another model needs another process of Claude Code, which ends the commands of the one before it. The next prompt says which, so that the agent does not wait for them.
func TestClaudeReplacedProcessNamesItsCommands(t *testing.T) {
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: writeClaudeSessionWrapper(t)})
	t.Cleanup(func() { cl.CloseSession("se-1") })
	req := TurnRequest{SessionID: "se-1", Cwd: t.TempDir(), Prompt: "first", AskPermission: allowAll, Background: &recordingReporter{}}
	if _, err := cl.RunTurn(t.Context(), req, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	req.Model = "another"
	if _, err := cl.acquireSession(cl.conf.BinaryPath, nil, req); err != nil {
		t.Fatal(err)
	}
	note := EndedWorkNote(cl.sessions.takeEnded("se-1"))
	if !strings.Contains(note, "- sleep 100") {
		t.Fatalf("note = %q", note)
	}
	if again := cl.sessions.takeEnded("se-1"); len(again) != 0 {
		t.Fatalf("told twice: %v", again)
	}
}
