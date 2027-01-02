//go:build unix && !ios && !android

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLostWorkerKeepsWhatIsToGoOn kills the worker of a terminal. What the user detached with nohup or disown goes on, and a shell that cleans up on SIGHUP gets to finish that.
func TestLostWorkerKeepsWhatIsToGoOn(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	for _, tc := range []struct {
		name, command string
		survives      bool
	}{
		{"cleanup on hangup", "trap 'sleep 0.5; echo done > bye; exit' HUP; sleep 300 & echo $! > job; while :; do sleep 0.1; done", false},
		{"nohup", "nohup sleep 300 >/dev/null 2>&1 & echo $! > job", true},
		{"disown", "sleep 300 & echo $! > job; disown", true},
		{"exec nohup", "echo $$ > job; exec nohup sleep 300 >/dev/null 2>&1", true},
		{"exec nohup with the same shell", "echo 'sleep 300; exit' > job.sh; echo $$ > job; exec nohup " + bash + " job.sh sleep 300 >/dev/null 2>&1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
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
			t.Cleanup(m.CloseAll)
			dir := t.TempDir()
			info, err := m.Create(protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: bash})
			if err != nil {
				t.Fatal(err)
			}
			shell := workerShellPID(filepath.Join(state, "terminals", info.ID+".json"))
			if shell <= 1 {
				t.Fatalf("the shell is process %d", shell)
			}
			out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(shell)).Output()
			if err != nil {
				t.Fatal(err)
			}
			worker, err := strconv.Atoi(strings.TrimSpace(string(out)))
			if err != nil || worker <= 1 || worker == os.Getpid() {
				t.Fatalf("the worker is process %q, %v", out, err)
			}
			if err := m.WriteInput(info.ID, []byte(tc.command+"\n")); err != nil {
				t.Fatal(err)
			}
			job := 0
			running := func() bool {
				out, err := exec.Command("ps", "-o", "stat=,command=", "-p", strconv.Itoa(job)).Output()
				line := strings.TrimSpace(string(out))
				return err == nil && !strings.HasPrefix(line, "Z") && strings.Contains(line, "sleep 300")
			}
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				b, _ := os.ReadFile(filepath.Join(dir, "job"))
				if job, _ = strconv.Atoi(strings.TrimSpace(string(b))); job > 1 && running() {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the job did not start")
				}
			}
			t.Cleanup(func() {
				if running() {
					_ = syscall.Kill(job, syscall.SIGKILL)
				}
			})
			// The shell reads the rest of its line, such as disown, before the worker ends.
			time.Sleep(300 * time.Millisecond)
			if err := syscall.Kill(worker, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("the terminal did not end")
			}
			if tc.survives {
				// Longer than a shell has to end by itself, after which it is killed.
				time.Sleep(shellHangupGrace + time.Second)
				if !running() {
					t.Errorf("process %d ended with the worker", job)
				}
				return
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(dir, "bye")); err == nil {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("shell %d was killed before it had cleaned up", shell)
				}
			}
		})
	}
}
