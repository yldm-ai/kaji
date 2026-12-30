//go:build unix && !ios && !android

package terminal

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLeavingATerminalLeavesItsShell detaches as a daemon does before each update. The connection ends without an exit code then, as it does when a worker dies, but the shell goes on for the next daemon.
func TestLeavingATerminalLeavesItsShell(t *testing.T) {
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
	ended := make(chan struct{}, 4)
	m := NewManager(func(info protocol.TerminalInfo) {
		if !info.Active {
			ended <- struct{}{}
		}
	})
	m.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	shell := workerShellPID(filepath.Join(state, "terminals", info.ID+".json"))
	if shell <= 1 {
		t.Fatalf("the shell is process %d", shell)
	}
	m.DetachAll()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal was not left")
	}
	if err := syscall.Kill(shell, 0); err != nil {
		t.Errorf("the shell ended: %v", err)
	}
	next := NewManager(nil)
	next.SetWorkerLauncher(exe, nil, state)
	t.Cleanup(next.CloseAll)
	if n := next.RestoreDetached(); n != 1 {
		t.Errorf("the next daemon found %d terminals, want 1", n)
	}
}

// TestAStaleRecordEndsNoOtherProgram restores a terminal of before a restart of the computer, whose shell's number belongs to another program now.
func TestAStaleRecordEndsNoOtherProgram(t *testing.T) {
	// The address of a socket has to be short.
	state, err := os.MkdirTemp("/tmp", "kaji-pty")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	dir := filepath.Join(state, "terminals")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other := exec.Command("/bin/sleep", "60")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		_ = other.Process.Kill()
		<-ended
	})
	b, err := json.Marshal(workerMeta{Info: protocol.TerminalInfo{ID: "t1", Rows: 24, Cols: 80}, SocketPath: filepath.Join(dir, "t1.sock"), ShellPID: other.Process.Pid})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t1.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	m.SetWorkerLauncher("", nil, state)
	if n := m.RestoreDetached(); n != 0 {
		t.Fatalf("restored %d terminals", n)
	}
	select {
	case <-ended:
		t.Error("a program that is no shell of Kaji was ended")
	case <-time.After(300 * time.Millisecond):
	}
}
