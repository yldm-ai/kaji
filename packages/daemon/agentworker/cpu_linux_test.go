//go:build linux && !android

package agentworker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAgentsLeaveCPUToTheDaemon(t *testing.T) {
	for cores, want := range map[int]uint64{1: 750_000, 2: 1_500_000, 4: 3_000_000, 24: 23_000_000} {
		if got := agentsQuota(cores); got != want {
			t.Errorf("%d cores: %d, want %d", cores, got, want)
		}
	}
}

func TestOnlyADelegatedCPUIsLimitedBySystemd(t *testing.T) {
	manager := t.TempDir()
	group := cgroup(filepath.Join(manager, agentsParent, agentsSlice, "kaji-agent-1.scope"))
	for controllers, want := range map[string]bool{"memory pids\n": false, "cpuset memory\n": false, "cpu memory pids\n": true} {
		if err := os.WriteFile(filepath.Join(manager, "cgroup.controllers"), []byte(controllers), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := controlsCPU(group); got != want {
			t.Errorf("%q: %v, want %v", controllers, got, want)
		}
	}
	if controlsCPU("/sys/fs/cgroup/somewhere.scope") {
		t.Error("a cgroup outside of the slice")
	}
}

// TestSpareCoreHoldsForChildren keeps a shell off one core, with the program it runs already and one it starts later.
func TestSpareCoreHoldsForChildren(t *testing.T) {
	var own unix.CPUSet
	if err := unix.SchedGetaffinity(0, &own); err != nil {
		t.Fatal(err)
	}
	if own.Count() < spareCoreFrom {
		t.Skipf("only %d of %d cores are allowed here", own.Count(), runtime.NumCPU())
	}
	spare := 0
	for !own.IsSet(spare) {
		spare++
	}
	cmd := exec.Command("sh", "-c", "sleep 30 & read -r go; sleep 30 & wait")
	detach(cmd)
	in, err := cmd.StdinPipe()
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
	waitFor := func(n int) []uint32 {
		t.Helper()
		for range 100 {
			if ids := withChildren(cmd.Process.Pid); len(ids) == n {
				return ids
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%d processes, want %d", len(withChildren(cmd.Process.Pid)), n)
		return nil
	}
	waitFor(2)
	if err := spareCore(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	for _, id := range waitFor(3) {
		var set unix.CPUSet
		if err := unix.SchedGetaffinity(int(id), &set); err != nil {
			t.Fatal(err)
		}
		if set.IsSet(spare) || set.Count() != own.Count()-1 {
			t.Errorf("process %d may use %d cores, the spare one %v", id, set.Count(), set.IsSet(spare))
		}
	}
	if err := unix.SchedGetaffinity(0, &own); err != nil || !own.IsSet(spare) {
		t.Errorf("the daemon lost its core: %v", err)
	}
}
