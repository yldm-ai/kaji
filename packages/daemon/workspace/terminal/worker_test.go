//go:build unix && !ios && !android

package terminal

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/localeenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPTYWorkerHelperProcess runs the detached PTY worker when spawned by TestDetachedPTYWorkerSurvivesManagerRestart.
func TestPTYWorkerHelperProcess(t *testing.T) {
	if os.Getenv("KAJI_PTY_WORKER_TEST_HELPER") != "1" {
		return
	}
	// Strip Go test flags before "--"
	var rawArgs []string
	for i, a := range os.Args {
		if a == "--" {
			rawArgs = os.Args[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("pty-worker", flag.ContinueOnError)
	var opts WorkerOptions
	fs.StringVar(&opts.SocketPath, "socket", "", "")
	fs.StringVar(&opts.MetaPath, "meta", "", "")
	fs.StringVar(&opts.Shell, "shell", "/bin/sh", "")
	fs.StringVar(&opts.Cwd, "cwd", "", "")
	fs.IntVar(&opts.Rows, "rows", 24, "")
	fs.IntVar(&opts.Cols, "cols", 80, "")
	_ = fs.Parse(rawArgs)
	if os.Getenv("KAJI_PTY_TEST_DELAY") == "1" {
		time.Sleep(3200 * time.Millisecond)
	}
	if d, err := time.ParseDuration(os.Getenv("KAJI_PTY_TEST_CHECK")); err == nil {
		workerCheckInterval = d
	}
	if err := RunWorker(opts); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestSlowWorkerAcceptsBurstInput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	t.Setenv("KAJI_PTY_TEST_DELAY", "1")
	// The shell reads whole characters only with a UTF-8 locale, which a daemon gives it and the environment of this test need not have.
	t.Setenv("LANG", os.Getenv("LANG"))
	if err := localeenv.Complete(); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	m.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, t.TempDir())
	defer m.CloseAll()
	info, err := m.Create(protocol.CreateTerminalRequest{WorkspaceID: "slow", Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Capture(info.ID); err != nil || strings.Contains(got, "ends when Kaji") {
		t.Fatalf("worker did not stay detached: %q, %v", got, err)
	}
	// Split a command across input frames, including a multi-byte character. A terminal echo alone must not satisfy the assertion.
	for _, b := range []byte("printf 'result:%s:%s\\n' '汉字' '0123456789'\r") {
		if err := m.WriteInputBySlot(info.Slot, "desktop", []byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	waitForCapture(t, m, info.ID, "result:汉字:0123456789", 5*time.Second)
}

func TestDetachedPTYWorkerSurvivesManagerRestart(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	stateDir := t.TempDir()
	workDir := t.TempDir()

	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	baseArgs := []string{"-test.run=TestPTYWorkerHelperProcess", "--"}

	// 1. Start Manager 1 with detached PTY worker launcher.
	mgr1 := NewManager(nil)
	mgr1.SetWorkerLauncher(exe, baseArgs, stateDir)

	info, err := mgr1.Create(protocol.CreateTerminalRequest{
		WorkspaceID: "ws-1",
		Title:       "Persistent Shell",
		Cwd:         workDir,
		Rows:        24,
		Cols:        80,
	}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatalf("mgr1.Create: %v", err)
	}

	// Set a shell environment variable inside the live PTY.
	if err := mgr1.WriteInput(info.ID, []byte("export KAJI_SURVIVED=yes_42\necho READY_ONE\n")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	waitForCapture(t, mgr1, info.ID, "READY_ONE", 5*time.Second)
	if err := mgr1.Resize(info.ID, 30, 120); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	// 2. Detach Manager 1 (simulates Daemon restart without killing terminals!).
	mgr1.DetachAll()

	// 3. Start brand-new Manager 2 and restore surviving detached terminals!
	announced := make(chan protocol.TerminalInfo, 1)
	mgr2 := NewManager(func(info protocol.TerminalInfo) {
		select {
		case announced <- info:
		default:
		}
	})
	mgr2.SetWorkerLauncher(exe, baseArgs, stateDir)
	restored := mgr2.RestoreDetached()
	if restored != 1 {
		t.Fatalf("expected 1 restored detached terminal, got %d", restored)
	}
	if got := <-announced; got.Title != "Persistent Shell" || !got.Named {
		t.Fatalf("the restored terminal was announced as %+v, without its given name", got)
	}

	// The restored terminal keeps the size it had, which its emulator needs to take the worker's screen snapshot.
	if got, ok := mgr2.Get(info.ID); !ok || got.Rows != 30 || got.Cols != 120 {
		t.Fatalf("restored size = %dx%d, want 30x120", got.Rows, got.Cols)
	}

	// Verify scrollback snapshot survived AND shell state (KAJI_SURVIVED) survived!
	waitForCapture(t, mgr2, info.ID, "READY_ONE", 3*time.Second)
	if err := mgr2.WriteInput(info.ID, []byte("echo CHECK:$KAJI_SURVIVED\n")); err != nil {
		t.Fatalf("mgr2.WriteInput: %v", err)
	}
	waitForCapture(t, mgr2, info.ID, "CHECK:yes_42", 5*time.Second)

	// 4. Explicit Kill terminates the detached worker cleanly.
	if err := mgr2.Kill(info.ID); err != nil {
		t.Fatalf("mgr2.Kill: %v", err)
	}
}

func waitForCapture(t *testing.T, mgr *Manager, id, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, err := mgr.Capture(id)
		if err == nil && strings.Contains(out, substr) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	out, _ := mgr.Capture(id)
	t.Fatalf("timed out waiting for %q in terminal capture; got:\n%s", substr, out)
}

// TestKillEndsATerminalWhoseProgramReadsNoInput closes a terminal after a paste that its program never reads, which fills every buffer on the way to it.
func TestKillEndsATerminalWhoseProgramReadsNoInput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	mgr := NewManager(nil)
	mgr.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, t.TempDir())
	info, err := mgr.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	procs := mgr.Processes()
	if len(procs) != 1 || procs[0].PID <= 0 {
		t.Fatalf("processes = %+v", procs)
	}
	pid := procs[0].PID
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := mgr.WriteInput(info.ID, []byte("echo SLE''EPS; exec sleep 300\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, mgr, info.ID, "SLEEPS", 5*time.Second)

	pasted := make(chan struct{})
	go func() {
		defer close(pasted)
		_ = mgr.WriteInput(info.ID, bytes.Repeat([]byte("a pasted line\n"), 200_000))
	}()
	select {
	case <-pasted:
	case <-time.After(time.Second):
		// Without a reader the paste may wait; the terminal must close all the same.
	}
	killed := make(chan error, 1)
	go func() { killed <- mgr.Kill(info.ID) }()
	select {
	case err := <-killed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("closing the terminal hangs")
	}
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the program goes on running after its terminal was closed")
		}
	}
}

// TestRestoredTerminalsKeepSlotsApart restores terminals that say they have the same slot, as an earlier version could leave them behind.
func TestRestoredTerminalsKeepSlotsApart(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	launch := func() *Manager {
		mgr := NewManager(nil)
		mgr.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, stateDir)
		return mgr
	}
	create := func(mgr *Manager) {
		t.Helper()
		if _, err := mgr.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"}); err != nil {
			t.Fatal(err)
		}
	}
	first := launch()
	create(first)
	create(first)
	first.DetachAll()
	metas, err := filepath.Glob(filepath.Join(stateDir, "terminals", "*.json"))
	if err != nil || len(metas) != 2 {
		t.Fatalf("metadata = %v, %v", metas, err)
	}
	for _, meta := range metas {
		updateWorkerMeta(meta, func(m *workerMeta) { m.Info.Slot = 255 })
	}

	second := launch()
	t.Cleanup(second.CloseAll)
	if n := second.RestoreDetached(); n != 2 {
		t.Fatalf("restored %d terminals, want 2", n)
	}
	create(second)
	assertDistinctSlots(t, second)
}

// TestWorkerSocketIsForItsUser starts a worker with a umask that keeps nothing from others, because whoever opens its socket types into the shell.
func TestWorkerSocketIsForItsUser(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	state := t.TempDir()
	m := NewManager(nil)
	m.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	defer m.CloseAll()
	info, err := m.Create(protocol.CreateTerminalRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Capture(info.ID); err != nil || strings.Contains(got, "ends when Kaji") {
		t.Fatalf("no worker: %q, %v", got, err)
	}
	socket := filepath.Join(state, "terminals", info.ID+".sock")
	if _, err := os.Stat(socket); err != nil {
		socket = filepath.Join("/tmp", "kaji-"+info.ID+".sock")
	}
	fi, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}
	if mode := fi.Mode().Perm(); mode != 0o600 {
		t.Errorf("others can open the terminal: %o", mode)
	}
}
