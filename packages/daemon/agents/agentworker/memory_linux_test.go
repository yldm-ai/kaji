//go:build linux && !android

package agentworker

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/internal/memlimit"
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

func TestOnlyWSLHasTheKernelOfMicrosoft(t *testing.T) {
	for release, want := range map[string]bool{"6.18.58.1-microsoft-standard-WSL2\n": true, "4.4.0-19041-Microsoft": true, "6.12.57+deb13-amd64": false, "": false} {
		if got := isWSL(release); got != want {
			t.Errorf("%q: %v, want %v", release, got, want)
		}
	}
}

func testLimitSlice(t *testing.T) {
	if !hasSystemd() {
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
		conn, err := systemdConn(ctx)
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
