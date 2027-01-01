//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An error can hold the output of the program that failed, which keeps its colors on a terminal and does nothing else there, such as writing to the clipboard.
func TestErrorsDriveNoTerminal(t *testing.T) {
	const output = "\x1b]52;c;aGk=\x07\x1b[31mred\x1b[2J done"
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgProviderInstallReq: scriptedReply(func(json.RawMessage) (any, error) {
			return nil, errors.New("install claude: " + output + " (exit status 1)")
		}),
		protocol.MsgPluginExecCommandReq: protocol.PluginCommandResult{Stdout: "out", Stderr: output},
		protocol.MsgProjectImportReq: scriptedReply(func(json.RawMessage) (any, error) {
			return nil, errors.New("clone: " + output)
		}),
		protocol.MsgReviewChecksReq: protocol.ReviewChecksResponse{RepoError: output},
		// The name of a computer and the error of a file in a repository come from elsewhere too.
		protocol.MsgTaskBoardReq:  protocol.TaskBoard{Hosts: []protocol.TaskHost{{Name: output}}},
		protocol.MsgPromptListReq: protocol.PromptListResponse{RepoError: output},
	})
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"provider", "install", "claude"}, 1},
		{[]string{"plugin", "run", "lint"}, 0},
		{[]string{"project", "import", "acme/shop", "acme/ledger"}, 1},
		{[]string{"review", "checks", "--workspace", "ws-1"}, 0},
		{[]string{"tasks", "board"}, 0},
		{[]string{"prompt", "ls"}, 0},
	} {
		got, code := cliErrors(t, true, append([]string{"--host", addr}, c.args...)...)
		if code != c.code || !strings.Contains(got, "\x1b[31mred") || !strings.Contains(got, " done") {
			t.Errorf("kaji %v ended with %d and wrote %q", c.args, code, got)
		}
		if strings.Contains(got, "\x1b]52") || strings.Contains(got, "\x1b[2J") {
			t.Errorf("kaji %v lets the output drive the terminal: %q", c.args, got)
		}
		// A file or another program still gets all of it.
		if got, code := cliErrors(t, false, append([]string{"--host", addr}, c.args...)...); code != c.code || !strings.Contains(got, output) {
			t.Errorf("kaji %v ended with %d and wrote %q to a file", c.args, code, got)
		}
	}
}

func TestARepeatedRequestIsRefusedInWords(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:   protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusIdle},
		protocol.MsgSendSessionMsgReq: scriptedReply(func(json.RawMessage) (any, error) { return nil, errors.New("session_request_key_conflict") }),
	})
	got, code := cliErrors(t, false, "--host", addr, "send", "se-1", "b", "--message-id", "m-1", "--no-wait")
	if code != 1 || strings.Contains(got, "conflict") || !strings.Contains(got, "was used before") {
		t.Errorf("ended with %d and wrote %q", code, got)
	}
}

// cliErrors runs the command in a process of its own and returns its exit status and what it wrote to its standard error, which is a terminal when asked for.
func cliErrors(t *testing.T, terminal bool, args ...string) (string, int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, args...)
	cmd.Env = append(os.Environ(), asCommandEnv+"=1", "KAJI_HOME="+t.TempDir())
	var got bytes.Buffer
	cmd.Stderr = &got
	shown := make(chan struct{})
	if terminal {
		screen, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer screen.Close()
		defer tty.Close()
		cmd.Stderr = tty
		go func() {
			defer close(shown)
			buf := make([]byte, 4096)
			for !strings.Contains(got.String(), endOfErrors) {
				n, err := screen.Read(buf)
				got.Write(buf[:n])
				if err != nil {
					return
				}
			}
		}()
		// What nobody has read yet is lost when the terminal closes, so it stays open until all of it arrived.
		err = cmd.Run()
		_, _ = tty.WriteString(endOfErrors)
		<-shown
	} else {
		err = cmd.Run()
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	text, _, _ := strings.Cut(got.String(), endOfErrors)
	return text, cmd.ProcessState.ExitCode()
}

const endOfErrors = "<end of the errors>"
