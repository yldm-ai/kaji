//go:build unix && !ios && !android

package terminal

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLostWorkerIsNoSuccess kills the worker of a terminal, which then cannot say how its program ended.
func TestLostWorkerIsNoSuccess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	state, err := os.MkdirTemp("/tmp", "kaji-pty")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	ended := make(chan protocol.TerminalInfo, 4)
	mgr := NewManager(func(info protocol.TerminalInfo) {
		if !info.Active {
			ended <- info
		}
	})
	mgr.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	t.Cleanup(mgr.CloseAll)
	info, err := mgr.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.WriteInput(info.ID, []byte("echo PARENT=$PPID.\n")); err != nil {
		t.Fatal(err)
	}
	var worker int
	for deadline := time.Now().Add(10 * time.Second); worker == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell did not name its parent")
		}
		out, _ := mgr.Capture(info.ID)
		for _, part := range strings.Split(out, "PARENT=")[1:] {
			digits, _, _ := strings.Cut(part, ".")
			if pid, err := strconv.Atoi(digits); err == nil {
				worker = pid
			}
		}
	}
	// Only the worker, a copy of this test binary, may be killed.
	if out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(worker)).Output(); err != nil || !strings.Contains(string(out), "TestPTYWorkerHelperProcess") {
		t.Fatalf("process %d is %q, %v; want the worker", worker, out, err)
	}
	// The shell is a child of the worker. It must not survive when the worker
	// disappears, or commands already running in the PTY keep the host loaded.
	shellOut, err := exec.Command("pgrep", "-P", strconv.Itoa(worker)).Output()
	if err != nil || strings.TrimSpace(string(shellOut)) == "" {
		t.Fatalf("worker %d has no shell child: %q, %v", worker, shellOut, err)
	}
	shell, _, _ := strings.Cut(strings.TrimSpace(string(shellOut)), "\n")
	shellPID, err := strconv.Atoi(strings.TrimSpace(shell))
	if err != nil {
		t.Fatalf("shell pid %q: %v", shell, err)
	}
	if err := syscall.Kill(worker, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ended:
		if got.ExitCode == nil || *got.ExitCode != -1 {
			code := "none"
			if got.ExitCode != nil {
				code = strconv.Itoa(*got.ExitCode)
			}
			t.Errorf("exit code = %s, want -1", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal did not end")
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(shellPID, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("shell %d survived its lost PTY worker", shellPID)
		}
	}
}
