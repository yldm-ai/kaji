//go:build linux && !android

package agentworker

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

// withoutBus leaves the user's systemd reachable only as on a server without dbus-user-session.
func withoutBus(t *testing.T) {
	own := systemd.Socket()
	if !exists(own) {
		t.Skip("the user's systemd has no socket of its own here")
	}
	dir := t.TempDir()
	if err := os.Symlink(filepath.Dir(own), filepath.Join(dir, "systemd")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	if systemd.UserBus() {
		t.Fatal("there is still a message bus")
	}
}

// asSystemService leaves root what a service of the system has: no runtime directory and no message bus of a user.
func asSystemService(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	if !systemd.OfSystem() {
		t.Skip("the systemd of the system takes nothing from this user")
	}
}

// systemctl runs a command on the systemd that Kaji asks.
func systemctl(args ...string) *exec.Cmd {
	if !systemd.OfSystem() {
		args = append([]string{"--user"}, args...)
	}
	return exec.Command("systemctl", args...)
}

// TestOwnSliceHoldsAWorkerAndItsPrograms moves a program that has started another one already, and has the kernel end a third for its memory.
func TestOwnSliceHoldsAWorkerAndItsPrograms(t *testing.T) {
	t.Run("over the bus", testOwnSlice)
	t.Run("without a bus", func(t *testing.T) {
		withoutBus(t)
		testOwnSlice(t)
	})
	t.Run("as a service of the system", func(t *testing.T) {
		asSystemService(t)
		testOwnSlice(t)
	})
}

func testOwnSlice(t *testing.T) {
	if !systemd.Available() {
		t.Skip("no systemd takes programs from this user")
	}
	// An agent of Kaji that runs this test has a scope already. The program would stay in it, and the limit below would end the agent with everything it runs.
	if group := ownCgroup(); group != "" {
		t.Skipf("this test runs in the scope of an agent, %s", group)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `sleep 60 & echo $!; read -r go; KAJI_FAKE_HUNGRY_BUILD=1 "$0"; echo ended; read -r go`, exe)
	detach(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		killGroup(cmd.Process.Pid)
		_ = cmd.Wait()
	})
	lines := bufio.NewScanner(out)
	if !lines.Scan() {
		t.Fatal("the shell started nothing")
	}
	if err := ownSlice(cmd.Process.Pid, "se-test"); err != nil {
		t.Skipf("systemd moves nothing here: %v", err)
	}
	group := cgroupOf(cmd.Process.Pid)
	if group == "" {
		t.Fatal("the program is in no cgroup of the workers")
	}
	if got := cgroupIn("/proc/"+lines.Text()+"/cgroup", cgroupRoot); got != group {
		t.Fatalf("its child is in %q, want %q", got, group)
	}
	// A daemon that attaches later leaves it where it is.
	if err := ownSlice(cmd.Process.Pid, "se-test"); err != nil || cgroupOf(cmd.Process.Pid) != group {
		t.Fatalf("moved again: %v", err)
	}

	limit := systemctl("set-property", "--runtime", filepath.Base(string(group)), "MemoryMax=64M", "MemorySwapMax=0")
	if msg, err := limit.CombinedOutput(); err != nil {
		t.Fatalf("limit the scope: %v: %s", err, msg)
	}
	if data, err := os.ReadFile(filepath.Join(string(group), "memory.max")); err != nil || string(data) != "67108864\n" {
		t.Skipf("this systemd does not limit memory: %q, %v", data, err)
	}
	if _, err := in.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	if !lines.Scan() || lines.Text() != "ended" {
		t.Fatalf("the program did not outlive the one that ran out of memory: it said %.80q, %v", lines.Text(), lines.Err())
	}
	if got := group.kills(); got != 1 {
		t.Fatalf("%d kills, want 1", got)
	}
	// systemd hears of the kill a moment later, and leaves the others alone.
	time.Sleep(500 * time.Millisecond)
	if cgroupOf(cmd.Process.Pid) != group {
		t.Fatal("the program went with the one that ran out of memory")
	}
}
