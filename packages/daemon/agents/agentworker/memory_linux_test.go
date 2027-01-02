//go:build linux && !android

package agentworker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/internal/memlimit"
	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

func TestAgentsLeaveMemoryToTheDaemon(t *testing.T) {
	const gb = 1 << 30
	for limit, want := range map[uint64]uint64{memlimit.None: unsetProperty, 8 * gb: 7 * gb, 2 * gb: 7 * gb / 4} {
		if got := agentsMemory(limit); got != want {
			t.Errorf("of %d: %d, want %d", limit, got, want)
		}
	}
}

// TestLimitSliceFollowsTheLimitAboveIt uses a slice of its own: the real one holds the agents that work on this computer.
func TestLimitSliceFollowsTheLimitAboveIt(t *testing.T) {
	t.Run("over the bus", testLimitSlice)
	t.Run("without a bus", func(t *testing.T) {
		withoutBus(t)
		testLimitSlice(t)
	})
	t.Run("as a service of the system", func(t *testing.T) {
		asSystemService(t)
		testLimitSlice(t)
	})
}

func testLimitSlice(t *testing.T) {
	if !systemd.Available() {
		t.Skip("no systemd takes programs from this user")
	}
	newSlice := func() string {
		slice := "kajitest" + uuid.NewString()[:8] + ".slice"
		t.Cleanup(func() { _ = systemctl("revert", slice).Run() })
		return slice
	}
	read := func(slice string) uint64 {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), sliceTimeout)
		defer cancel()
		conn, err := systemd.Connect(ctx)
		if err != nil {
			t.Skipf("systemd does not answer here: %v", err)
		}
		defer conn.Close()
		p, err := conn.GetUnitTypePropertyContext(ctx, slice, "Slice", "MemoryMax")
		if err != nil {
			t.Fatal(err)
		}
		v, _ := p.Value.Value().(uint64)
		return v
	}

	slice := newSlice()
	read(slice)
	for _, limit := range []uint64{64 << 20, 64 << 20, 128 << 20, unsetProperty, 32 << 20} {
		if err := limitSlice(slice, limit); err != nil {
			t.Fatal(err)
		}
		if got := read(slice); got != limit {
			t.Fatalf("limit %d, want %d", got, limit)
		}
	}

	for _, set := range []string{"MemoryMax=96M", "MemoryHigh=96M"} {
		slice := newSlice()
		if msg, err := systemctl("set-property", slice, set).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", set, err, msg)
		}
		before := read(slice)
		if err := limitSlice(slice, 64<<20); err != nil {
			t.Fatal(err)
		}
		if got := read(slice); got != before {
			t.Errorf("%s of the administrator: MemoryMax is %d, was %d", set, got, before)
		}
	}
}

func TestTheKernelEndsAgentsBeforeTheDaemon(t *testing.T) {
	own, err := os.ReadFile("/proc/self/oom_score_adj")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if err := endFirst(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	var daemon, agent int
	got, err := os.ReadFile(fmt.Sprintf("/proc/%d/oom_score_adj", cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Sscan(string(own), &daemon)
	fmt.Sscan(string(got), &agent)
	if want := max(daemon, agentsEndScore); agent != want {
		t.Fatalf("the agent has %d, want %d", agent, want)
	}
	if after, _ := os.ReadFile("/proc/self/oom_score_adj"); string(after) != string(own) {
		t.Fatalf("the daemon has %q now, had %q", after, own)
	}
}
