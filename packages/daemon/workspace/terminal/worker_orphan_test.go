//go:build unix && !ios && !android

package terminal

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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

// TestOnlyTheRecordedShellIsEnded restores the record of a terminal whose worker is gone while a process has the shell's number. The process is ended when everything recorded fits, and left alone when a single thing does not: each case shows that its check alone is enough.
func TestOnlyTheRecordedShellIsEnded(t *testing.T) {
	const id, token = "t1", "tok"
	for _, tc := range []struct {
		name string
		// start changes the process, record what is known of the shell.
		start  func(cmd *exec.Cmd)
		record func(meta *workerMeta)
		ends   bool
	}{
		{name: "the shell itself", ends: true},
		{name: "another boot", record: func(meta *workerMeta) { meta.BootID = "00000000-0000-0000-0000-000000000000" }},
		{name: "another start time", record: func(meta *workerMeta) { meta.ShellCreateTime -= 60_000 }},
		{name: "no start time", record: func(meta *workerMeta) { meta.ShellCreateTime = 0 }},
		{name: "another executable", record: func(meta *workerMeta) { meta.ShellExe = "/bin/sleep" }},
		{name: "no executable", record: func(meta *workerMeta) { meta.ShellExe = "" }},
		{name: "another command line", record: func(meta *workerMeta) { meta.ShellArgs = []string{"/bin/sh"} }},
		{name: "no command line", record: func(meta *workerMeta) { meta.ShellArgs = nil }},
		{name: "another terminal", start: func(cmd *exec.Cmd) { cmd.Env = []string{"KAJI_TERMINAL_ID=t2", "KAJI_ACTIVITY_TOKEN=" + token} }},
		{name: "another token", start: func(cmd *exec.Cmd) { cmd.Env = []string{"KAJI_TERMINAL_ID=" + id, "KAJI_ACTIVITY_TOKEN=other"} }},
		{name: "no session leader", start: func(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.name == "another boot" && currentBootID() == "" {
				t.Skip("this system does not name its boots")
			}
			if runtime.GOOS == "darwin" && (tc.name == "another terminal" || tc.name == "another token") {
				t.Skip("macOS does not show the environment of its own shells")
			}
			state := t.TempDir()
			dir := filepath.Join(state, "terminals")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			// It says when it runs: until then the process can still be the test itself.
			cmd := exec.Command("/bin/sh", "-c", "echo; while :; do sleep 1; done")
			cmd.Env = []string{"KAJI_TERMINAL_ID=" + id, "KAJI_ACTIVITY_TOKEN=" + token}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if tc.start != nil {
				tc.start(cmd)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid
			ready := make([]byte, 1)
			_, readErr := out.Read(ready)
			ended := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(ended)
			}()
			t.Cleanup(func() {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				<-ended
			})
			if readErr != nil {
				t.Fatal(readErr)
			}
			// A path that no socket can have would be another error than a missing one.
			meta := workerMeta{
				Info:       protocol.TerminalInfo{ID: id, Rows: 24, Cols: 80},
				SocketPath: filepath.Join("/tmp", "kaji-none-"+strconv.Itoa(pid)+".sock"),
				workerState: workerState{
					Token:           token,
					ShellPID:        pid,
					ShellCreateTime: processCreateTime(pid),
					ShellExe:        "/bin/sh",
					ShellArgs:       cmd.Args,
					BootID:          currentBootID(),
				},
			}
			if tc.record != nil {
				tc.record(&meta)
			}
			b, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			metaPath := filepath.Join(dir, id+".json")
			if err := os.WriteFile(metaPath, b, 0o600); err != nil {
				t.Fatal(err)
			}
			m := NewManager(nil)
			m.SetWorkerLauncher("", nil, state)
			start := time.Now()
			if n := m.RestoreDetached(); n != 0 {
				t.Fatalf("restored %d terminals", n)
			}
			if took := time.Since(start); took > shellHangupGrace/2 {
				t.Errorf("the start of the daemon waited %v for a shell to end", took)
			}
			if tc.ends {
				select {
				case <-ended:
				case <-time.After(shellHangupGrace + 5*time.Second):
					t.Fatal("the shell of a lost worker goes on")
				}
			} else {
				select {
				case <-ended:
					t.Fatal("a process that is not the recorded shell was ended")
				case <-time.After(shellHangupGrace + time.Second):
				}
			}
			waitForRemoval(t, metaPath)
		})
	}
}

func waitForRemoval(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is still there", path)
		}
	}
}

// TestALivingWorkerWithoutItsSocketIsKept restores while a cleaner of /tmp has taken the socket of a living worker. The worker opens it again, and the next daemon finds the terminal by the files that this one left.
func TestALivingWorkerWithoutItsSocketIsKept(t *testing.T) {
	b := newGoneBench(t)
	b.m.DetachAll()
	restore := func() int {
		m := NewManager(nil)
		m.SetWorkerLauncher("", nil, b.home)
		defer m.DetachAll()
		return m.RestoreDetached()
	}
	if err := os.Remove(b.socket); err != nil {
		t.Fatal(err)
	}
	if n := restore(); n != 0 {
		t.Skip("the worker opened its socket before the restore")
	}
	if _, err := os.Lstat(b.meta); err != nil {
		t.Fatalf("the record of a living worker is gone: %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); restore() != 1; time.Sleep(checkEvery) {
		if time.Now().After(deadline) {
			t.Fatal("the next daemon does not find the terminal")
		}
	}
	if !b.lives() {
		t.Error("the terminal ended")
	}
}

// TestAWorkerOfAMovedHomeIsLetGo restores in a home that was moved while its terminal ran. The worker does not open its socket there, so its files go, without which it ends by itself.
func TestAWorkerOfAMovedHomeIsLetGo(t *testing.T) {
	b := newGoneBench(t)
	b.m.DetachAll()
	moved := b.home + "-moved"
	if err := os.Rename(b.home, moved); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	m.SetWorkerLauncher("", nil, moved)
	if n := m.RestoreDetached(); n != 0 {
		t.Fatalf("restored %d terminals", n)
	}
	waitForRemoval(t, filepath.Join(moved, "terminals", filepath.Base(b.meta)))
	for deadline := time.Now().Add(pastTheEnd); b.lives(); time.Sleep(checkEvery) {
		if time.Now().After(deadline) {
			t.Fatal("the worker waits for a daemon that cannot find it")
		}
	}
}

// TestOverlappingRestoreLeavesLiveTerminal simulates a daemon handoff where the
// replacement manager connects to a live worker before the old manager calls
// DetachAll. Closing the old socket must not look like a dead worker or kill
// the shell.
func TestOverlappingRestoreLeavesLiveTerminal(t *testing.T) {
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

	oldEnded := make(chan protocol.TerminalInfo, 4)
	mgr1 := NewManager(func(info protocol.TerminalInfo) {
		if !info.Active {
			oldEnded <- info
		}
	})
	mgr1.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	info, err := mgr1.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr1.WriteInput(info.ID, []byte("export HANDOFF_VAR=alive_99\necho READY_HANDOFF\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, mgr1, info.ID, "READY_HANDOFF", 5*time.Second)

	metaPath := filepath.Join(state, "terminals", info.ID+".json")
	meta, ok := readWorkerMeta(metaPath)
	if !ok || meta.WorkerPID <= 1 || meta.ShellPID <= 1 {
		t.Fatalf("incomplete worker metadata: %+v, ok=%v", meta, ok)
	}
	if !workerAlive(meta) {
		t.Fatalf("expected live worker %d to pass workerAlive", meta.WorkerPID)
	}
	if !matchesDetachedShell(meta) {
		t.Fatalf("expected live shell %d to pass matchesDetachedShell", meta.ShellPID)
	}
	shell := meta.ShellPID

	// New manager restores before mgr1 detaches; the worker drops mgr1's connection.
	mgr2 := NewManager(nil)
	mgr2.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	t.Cleanup(mgr2.CloseAll)
	if n := mgr2.RestoreDetached(); n != 1 {
		t.Fatalf("the next daemon found %d terminals, want 1", n)
	}

	select {
	case <-oldEnded:
	case <-time.After(10 * time.Second):
		t.Fatal("the old manager did not observe disconnect")
	}

	if err := syscall.Kill(shell, 0); err != nil {
		t.Fatalf("shell %d died after overlapping handoff: %v", shell, err)
	}
	if _, err := os.Lstat(metaPath); err != nil {
		t.Fatalf("the record of a terminal that another daemon took over is gone: %v", err)
	}
	if err := mgr2.WriteInput(info.ID, []byte("echo STILL:$HANDOFF_VAR\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, mgr2, info.ID, "STILL:alive_99", 5*time.Second)
}

// TestLostWorkerReclaimsShellIgnoringSIGHUP checks that when a worker is killed
// unexpectedly, a verified shell that ignores SIGHUP is still reclaimed. Without
// "set +m" the shell would end by itself, as its job control needs the terminal.
func TestLostWorkerReclaimsShellIgnoringSIGHUP(t *testing.T) {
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
	if err := mgr.WriteInput(info.ID, []byte("set +m; trap '' HUP; echo TRAP_READY; while true; do sleep 1; done\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, mgr, info.ID, "TRAP_READY", 5*time.Second)

	meta, ok := readWorkerMeta(filepath.Join(state, "terminals", info.ID+".json"))
	if !ok || meta.WorkerPID <= 1 || meta.ShellPID <= 1 {
		t.Fatalf("incomplete worker metadata: %+v, ok=%v", meta, ok)
	}
	if !workerAlive(meta) || !matchesDetachedShell(meta) {
		t.Fatalf("expected worker %d and shell %d identity to match before SIGKILL", meta.WorkerPID, meta.ShellPID)
	}
	t.Cleanup(func() { _ = syscall.Kill(-meta.ShellPID, syscall.SIGKILL) })

	start := time.Now()
	if err := syscall.Kill(meta.WorkerPID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ended:
		if took := time.Since(start); took < shellHangupGrace {
			t.Errorf("the shell ended by itself after %v, so the test shows nothing", took)
		}
		if got.ExitCode == nil || *got.ExitCode != -1 {
			t.Errorf("exit code = %v, want -1", got.ExitCode)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal did not end")
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(meta.ShellPID, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("shell %d ignoring SIGHUP survived its lost PTY worker", meta.ShellPID)
		}
	}
	waitForRemoval(t, filepath.Join(state, "terminals", info.ID+".json"))
	waitForRemoval(t, meta.SocketPath)
}

// TestRestoreDetachedReclaimsVerifiedOrphanShell checks that RestoreDetached
// reclaims a verified Kaji shell whose worker died while no daemon was connected.
func TestRestoreDetachedReclaimsVerifiedOrphanShell(t *testing.T) {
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

	mgr1 := NewManager(nil)
	mgr1.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	info, err := mgr1.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr1.WriteInput(info.ID, []byte("set +m; trap '' HUP; echo ORPHAN_READY; while true; do sleep 1; done\n")); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, mgr1, info.ID, "ORPHAN_READY", 5*time.Second)

	metaPath := filepath.Join(state, "terminals", info.ID+".json")
	meta, ok := readWorkerMeta(metaPath)
	if !ok || meta.WorkerPID <= 1 || meta.ShellPID <= 1 {
		t.Fatalf("incomplete worker metadata: %+v, ok=%v", meta, ok)
	}
	if !workerAlive(meta) || !matchesDetachedShell(meta) {
		t.Fatalf("expected worker %d and shell %d identity to match before SIGKILL", meta.WorkerPID, meta.ShellPID)
	}
	t.Cleanup(func() { _ = syscall.Kill(-meta.ShellPID, syscall.SIGKILL) })

	mgr1.DetachAll()
	if err := syscall.Kill(meta.WorkerPID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// Wait until the worker process is completely gone and reaped so its
	// listening socket is closed before RestoreDetached scans stateDir.
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(meta.WorkerPID, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("worker %d did not exit", meta.WorkerPID)
		}
	}
	// Longer than its sleep, after which a shell that cannot go on would end.
	time.Sleep(1500 * time.Millisecond)
	if !matchesDetachedShell(meta) {
		t.Fatalf("shell %d ignoring SIGHUP did not remain alive after worker %d exited", meta.ShellPID, meta.WorkerPID)
	}

	mgr2 := NewManager(nil)
	mgr2.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
	if n := mgr2.RestoreDetached(); n != 0 {
		t.Fatalf("restored %d terminals after dead worker, want 0", n)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(meta.ShellPID, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("verified orphan shell %d was not reclaimed by RestoreDetached", meta.ShellPID)
		}
	}
	waitForRemoval(t, metaPath)
}
