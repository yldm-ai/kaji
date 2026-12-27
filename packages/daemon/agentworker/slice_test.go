//go:build !js

package agentworker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCgroupCountsOnlyItsOwnKills(t *testing.T) {
	root := t.TempDir()
	const own = "/user.slice/user@1000.service/kaji.slice/kaji-agents.slice/kaji-agent-1.scope"
	if err := os.MkdirAll(filepath.Join(root, own), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, own, "memory.events"), []byte("low 0\nhigh 7\nmax 9\noom 3\noom_kill 2\noom_group_kill 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		file string
		want uint64
	}{
		"its own":                {"0::" + own + "\n", 2},
		"beside the daemon":      {"0::/user.slice/user@1000.service/app.slice/kaji.service\n", 0},
		"cgroups of version 1":   {"4:memory:" + own + "\n", 0},
		"one that is gone":       {"0::" + own + "0\n", 0},
		"a system without them ": {"", 0},
	} {
		file := filepath.Join(t.TempDir(), "cgroup")
		if err := os.WriteFile(file, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := cgroupIn(file, root).kills(); got != c.want {
			t.Errorf("%s: %d kills, want %d", name, got, c.want)
		}
	}
}
