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

// goneBench is a terminal with a worker of its own that checks its files every checkEvery.
type goneBench struct {
	m             *Manager
	info          protocol.TerminalInfo
	home          string
	meta, socket  string
	shell, worker int
}

const (
	checkEvery = 100 * time.Millisecond
	// pastTheEnd is long enough for a worker that is to end, and for one that is not to have shown it.
	pastTheEnd = 3 * time.Second
)

func newGoneBench(t *testing.T) *goneBench {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	t.Setenv("KAJI_PTY_TEST_CHECK", checkEvery.String())
	// The address of a socket has to be short.
	root, err := os.MkdirTemp("/tmp", "kaji-pty")
	if err != nil {
		t.Fatal(err)
	}
	b := &goneBench{m: NewManager(nil), home: filepath.Join(root, "home")}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	b.m.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, b.home)
	b.info, err = b.m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	b.meta = filepath.Join(b.home, "terminals", b.info.ID+".json")
	b.socket = filepath.Join(b.home, "terminals", b.info.ID+".sock")
	b.shell = workerShellPID(b.meta)
	out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(b.shell)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if b.worker, err = strconv.Atoi(strings.TrimSpace(string(out))); err != nil || b.worker <= 1 || b.worker == os.Getpid() {
		t.Fatalf("the worker of shell %d is process %d, %v", b.shell, b.worker, err)
	}
	t.Cleanup(func() {
		if b.lives() {
			_ = syscall.Kill(b.shell, syscall.SIGKILL)
		}
	})
	return b
}

func (b *goneBench) lives() bool {
	return syscall.Kill(b.shell, 0) == nil && syscall.Kill(b.worker, 0) == nil
}

func (b *goneBench) staysAlive(t *testing.T) {
	t.Helper()
	for until := time.Now().Add(pastTheEnd); time.Now().Before(until); time.Sleep(checkEvery) {
		if !b.lives() {
			t.Fatal("the terminal ended")
		}
	}
}

func (b *goneBench) ends(t *testing.T) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); syscall.Kill(b.shell, 0) == nil || syscall.Kill(b.worker, 0) == nil; time.Sleep(checkEvery) {
		if time.Now().After(until) {
			t.Fatalf("shell %d or worker %d still runs", b.shell, b.worker)
		}
	}
}

// restored takes the terminal up as the next daemon does, and runs a command in it.
func (b *goneBench) restored(t *testing.T) {
	t.Helper()
	next := NewManager(nil)
	next.SetWorkerLauncher("", nil, b.home)
	t.Cleanup(next.CloseAll)
	if n := next.RestoreDetached(); n != 1 {
		t.Fatalf("the next daemon found %d terminals, want 1", n)
	}
	if err := next.WriteInput(b.info.ID, []byte("echo SA''ME:$$.\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, next, b.info.ID, "SAME:"+strconv.Itoa(b.shell)+".", 10*time.Second)
}

// Release checks deleted their homes with terminals open, and about fifty workers with a shell each were left for good.
func TestAWorkerWhoseHomeIsDeletedEnds(t *testing.T) {
	b := newGoneBench(t)
	b.m.DetachAll()
	if err := os.RemoveAll(b.home); err != nil {
		t.Fatal(err)
	}
	b.ends(t)
}

func TestAWorkerWithADaemonOutlivesItsFiles(t *testing.T) {
	b := newGoneBench(t)
	if err := os.RemoveAll(b.home); err != nil {
		t.Fatal(err)
	}
	b.staysAlive(t)
	b.m.DetachAll()
	b.ends(t)
}

func TestAWorkerWithoutItsSocketListensAgain(t *testing.T) {
	for _, connected := range []bool{false, true} {
		b := newGoneBench(t)
		if !connected {
			b.m.DetachAll()
		}
		if err := os.Remove(b.socket); err != nil {
			t.Fatal(err)
		}
		var mode os.FileMode
		for until := time.Now().Add(20 * time.Second); mode != 0o600; time.Sleep(checkEvery) {
			if time.Now().After(until) {
				t.Fatalf("connected %v: no socket for its user, mode %o", connected, mode)
			}
			if info, err := os.Lstat(b.socket); err == nil {
				mode = info.Mode().Perm()
			}
		}
		b.m.DetachAll()
		b.restored(t)
	}
}

// A home that is moved away and back, or is not there for a moment, still has its terminals.
func TestAWorkerWaitsForItsHome(t *testing.T) {
	t.Run("moved", func(t *testing.T) {
		b := newGoneBench(t)
		b.m.DetachAll()
		if err := os.Rename(b.home, b.home+"2"); err != nil {
			t.Fatal(err)
		}
		b.staysAlive(t)
		if err := os.Rename(b.home+"2", b.home); err != nil {
			t.Fatal(err)
		}
		b.restored(t)
	})
	t.Run("restored", func(t *testing.T) {
		b := newGoneBench(t)
		b.m.DetachAll()
		meta, err := os.ReadFile(b.meta)
		if err != nil {
			t.Fatal(err)
		}
		// Each absence is shorter than what ends a worker, and all of them together are longer.
		for range 4 {
			if err := os.RemoveAll(b.home); err != nil {
				t.Fatal(err)
			}
			time.Sleep(checkEvery * 4)
			if err := os.MkdirAll(filepath.Dir(b.meta), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.meta, meta, 0o600); err != nil {
				t.Fatal(err)
			}
			for until := time.Now().Add(20 * time.Second); ; time.Sleep(checkEvery) {
				if _, err := os.Lstat(b.socket); err == nil {
					break
				}
				if time.Now().After(until) || !b.lives() {
					t.Fatal("the worker does not listen in the new home")
				}
			}
		}
		b.restored(t)
	})
}
