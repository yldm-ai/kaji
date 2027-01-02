//go:build linux && !android

package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/internal/systemd"
)

func TestTheKernelEndsOthersBeforeTheDaemon(t *testing.T) {
	file := filepath.Join(t.TempDir(), "oom_score_adj")
	for was, want := range map[string]string{"200\n": "0", "100\n": "0", "0\n": "0\n", "-500\n": "-500\n"} {
		if err := os.WriteFile(file, []byte(was), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sparedFirst(file); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(file); string(got) != want {
			t.Errorf("%q became %q, want %q", was, got, want)
		}
	}
}

// A unit of an earlier Kaji is what RenderUnit writes now without its OOMPolicy.
func TestAnEarlierUnitOutlivesItsBuilds(t *testing.T) {
	unit := RenderUnit(testSpec)
	earlier := strings.Replace(unit, "OOMPolicy=continue\n", "", 1)
	if earlier == unit {
		t.Fatal("RenderUnit writes no OOMPolicy")
	}
	if got := withOOMPolicy(earlier); got != unit {
		t.Errorf("the earlier unit became\n%s\nwant\n%s", got, unit)
	}
	for name, unit := range map[string]string{"current": unit, "of an administrator": strings.Replace(unit, "OOMPolicy=continue", "OOMPolicy=kill", 1), "by hand": "[Service]\nExecStart=/usr/local/bin/kaji daemon run\n"} {
		if got := withOOMPolicy(unit); got != unit {
			t.Errorf("the unit %s changed to\n%s", name, got)
		}
	}
}

func TestUnitsAboveTheDaemon(t *testing.T) {
	for self, want := range map[string][]string{
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/kaji.service\n": {"app.slice", "kaji.service"},
		"0::/system.slice/kaji.service\n":                                           {"system.slice", "kaji.service"},
		"0::/user.slice/user-1000.slice/session-4.scope\n":                          nil,
		"0::/\n":                         nil,
		"4:memory:/a\n1:name=systemd:/a": nil,
	} {
		if got := unitsAbove(self); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", self, got, want)
		}
	}
}

func TestReserve(t *testing.T) {
	const gb = 1 << 30
	for total, want := range map[uint64]uint64{1 * gb: gb / 8, 4 * gb: gb / 2, 64 * gb: gb} {
		if got := reserve(total); got != want {
			t.Errorf("of %d: %d, want %d", total, got, want)
		}
	}
}

func TestRootIsAskedForWhatIsMissing(t *testing.T) {
	const want = 512 << 20
	for name, c := range map[string]struct {
		kept [3]string
		asks bool
	}{
		"all":            {[3]string{"536870912\n", "max\n", "1073741824\n"}, false},
		"nothing":        {[3]string{"0\n", "0\n", "0\n"}, true},
		"one above":      {[3]string{"0\n", "536870912\n", "536870912\n"}, true},
		"too little":     {[3]string{"536870912\n", "536870912\n", "4096\n"}, true},
		"no such cgroup": {[3]string{}, true},
	} {
		root := t.TempDir()
		dir := root
		for i, unit := range userUnits(1000) {
			dir = filepath.Join(dir, unit)
			if c.kept[i] == "" {
				break
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "memory.min"), []byte(c.kept[i]), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := missingReserve(root, 1000, want)
		if (got != "") != c.asks {
			t.Errorf("%s: asks root to run %q", name, got)
		}
		if c.asks && got != "for u in user.slice user-1000.slice user@1000.service; do sudo systemctl set-property $u MemoryMin=512M; done" {
			t.Errorf("%s: the command is %q", name, got)
		}
	}
}

// TestKeepMemoryOfARealService has a systemd run a service in a slice of its own, and reserves memory for it as the daemon does for itself.
func TestKeepMemoryOfARealService(t *testing.T) {
	if !systemd.Available() {
		t.Skip("no systemd takes programs from this user")
	}
	systemctl := func(args ...string) string {
		t.Helper()
		if !systemd.OfSystem() {
			args = append([]string{"--user"}, args...)
		}
		out, err := exec.Command("systemctl", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("systemctl %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	start := func() (units []string, pid int) {
		t.Helper()
		id := "kajitest" + uuid.NewString()[:8]
		units = []string{id + ".slice", id + ".service"}
		args := []string{"--unit=" + units[1], "--slice=" + units[0], "sleep", "60"}
		if !systemd.OfSystem() {
			args = append([]string{"--user"}, args...)
		}
		if out, err := exec.Command("systemd-run", args...).CombinedOutput(); err != nil {
			t.Skipf("systemd runs nothing here: %v: %s", err, out)
		}
		t.Cleanup(func() {
			systemctl("stop", units[1], units[0])
			systemctl("revert", units[0])
		})
		pid, err := strconv.Atoi(systemctl("show", "-P", "MainPID", units[1]))
		if err != nil {
			t.Fatal(err)
		}
		return units, pid
	}
	kept := func(unit string) string { return systemctl("show", "-P", "MemoryMin", unit) }

	units, pid := start()
	// What another process of the service asks for is not for this service.
	if err := keepMemory(units, pid+1); err != nil {
		t.Fatal(err)
	}
	if got := kept(units[1]); got != "0" {
		t.Fatalf("the service of another program keeps %s", got)
	}
	for range 2 {
		if err := keepMemory(units, pid); err != nil {
			t.Fatal(err)
		}
		for _, unit := range units {
			if n, err := strconv.ParseUint(kept(unit), 10, 64); err != nil || n == 0 || n > 1<<30 {
				t.Errorf("%s keeps %s", unit, kept(unit))
			}
		}
	}

	// What an administrator chose stays.
	units, pid = start()
	systemctl("set-property", "--runtime", units[1], "MemoryMin=5M")
	if err := keepMemory(units, pid); err != nil {
		t.Fatal(err)
	}
	if got := kept(units[1]); got != "5242880" {
		t.Errorf("the administrator's 5 MB became %s", got)
	}
}
