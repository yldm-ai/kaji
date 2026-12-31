//go:build darwin || linux

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What a program wrote somewhere else keeps its colors on a terminal and does nothing else there, such as writing to the clipboard.
func TestOutputOfProgramsDrivesNoTerminal(t *testing.T) {
	const output = "\x1b]52;c;aGk=\x07\x1b[31mred\x1b[2J done"
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchWorkspacesReq: []protocol.Workspace{{ID: "ws-1", Cwd: t.TempDir()}},
		protocol.MsgScriptListReq:      []protocol.ScriptStatus{{ScriptID: "web", Name: "web", OutputTail: output}},
		protocol.MsgProviderInstallReq: map[string]string{"output": output},
	})
	for _, args := range [][]string{
		{"script", "logs", "web", "--workspace", "ws-1"},
		{"provider", "install", "claude"},
	} {
		got := runCLIOnTerminal(t, append([]string{"--host", addr}, args...)...)
		if !strings.Contains(got, "\x1b[31mred") || !strings.Contains(got, " done") {
			t.Errorf("kaji %v printed %q", args, got)
		}
		if strings.Contains(got, "\x1b]52") || strings.Contains(got, "\x1b[2J") {
			t.Errorf("kaji %v lets the output drive the terminal: %q", args, got)
		}
		// A file or another program still gets all of it.
		if piped, err := runCLI(t, append([]string{"--host", addr}, args...)...); err != nil || !strings.Contains(piped, output) {
			t.Errorf("kaji %v wrote %q, %v", args, piped, err)
		}
	}
}

// runCLIOnTerminal runs a command whose standard output is a terminal, and returns what arrives there.
func runCLIOnTerminal(t *testing.T, args ...string) string {
	t.Helper()
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	screen, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	orig := os.Stdout
	os.Stdout = tty
	shown := make(chan string, 1)
	go func() {
		var got strings.Builder
		buf := make([]byte, 4096)
		for !strings.Contains(got.String(), endOfScreen) {
			n, err := screen.Read(buf)
			got.Write(buf[:n])
			if err != nil {
				break
			}
		}
		text, _, _ := strings.Cut(got.String(), endOfScreen)
		shown <- text
	}()
	root := newRootCmd()
	root.SetArgs(args)
	err = root.Execute()
	os.Stdout = orig
	// What nobody has read yet is lost when the terminal closes, so it stays open until all of it arrived.
	_, _ = tty.WriteString(endOfScreen)
	got := <-shown
	_ = tty.Close()
	if err != nil {
		t.Fatalf("kaji %v: %v", args, err)
	}
	return got
}

const endOfScreen = "<end of the screen>"
