//go:build unix && !ios && !android

package terminal

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestInputAboveAFrameReachesADetachedTerminal types more at once than the worker takes in one frame. A client may send up to 16 MiB in a message.
func TestInputAboveAFrameReachesADetachedTerminal(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	dir := t.TempDir()
	prog, got := filepath.Join(dir, "prog"), filepath.Join(dir, "got")
	input := bytes.Repeat([]byte("0123456789abcdef"), (maxFrame+1<<20)/16)
	// Without raw the terminal would keep only the start of a line this long.
	script := "#!/bin/sh\nstty raw -echo\necho READY\nhead -c " + strconv.Itoa(len(input)) + " > '" + got + "'\necho DONE\nsleep 60\n"
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	state, err := os.MkdirTemp("/tmp", "kaji-pty")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	ended := make(chan protocol.TerminalInfo, 4)
	m := NewManager(func(info protocol.TerminalInfo) {
		if !info.Active {
			ended <- info
		}
	})
	m.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	defer m.CloseAll()
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: prog})
	if err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, m, info.ID, "READY", 10*time.Second)
	if err := m.WriteInput(info.ID, input); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		select {
		case <-ended:
			t.Fatal("the terminal ended with the input")
		default:
		}
		if read, err := os.ReadFile(got); err == nil && len(read) >= len(input) {
			if !bytes.Equal(read, input) {
				t.Fatal("the program read something else than was typed")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the program did not get the whole input")
		}
	}
}

// Keys for a program that has ended are refused in words, not with the error of the closed socket behind the terminal.
func TestInputForAnEndedProgramIsRefused(t *testing.T) {
	b := newGoneBench(t)
	if err := b.m.WriteInput(b.info.ID, []byte("exit 3\n")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if list := b.m.List(""); len(list) == 1 && !list[0].Active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the terminal did not end")
		}
	}
	for range 3 {
		if err := b.m.WriteInput(b.info.ID, []byte("ls\n")); err == nil || !strings.Contains(err.Error(), "has ended") {
			t.Fatalf("WriteInput = %v, want that the program has ended", err)
		}
	}
}
