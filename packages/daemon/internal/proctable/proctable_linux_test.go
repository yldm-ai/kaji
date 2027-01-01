package proctable

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/process"
)

// While the kernel removes a process, its files are still there and say that it has no parent. The first process of a container has none either, and runs.
func TestAProcessThatIsBeingRemovedHasEnded(t *testing.T) {
	proc := t.TempDir()
	ctx := context.WithValue(t.Context(), common.EnvKey, common.EnvMap{common.HostProcEnvKey: proc})
	for pid, state := range map[int32]string{7: "X", 8: "S"} {
		dir := filepath.Join(proc, strconv.Itoa(int(pid)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{
			"stat":   fmt.Sprintf("%d (sleep) %s 0 -1 -1 0 -1 4227084 83 0 0 0 0 0 0 0 30 10 1 0 100 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n", pid, state),
			"status": fmt.Sprintf("Name:\tsleep\nState:\t%s (x)\nTgid:\t%d\nPid:\t%d\nPPid:\t0\n", state, pid, pid),
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if parent, err := Parent(ctx, &process.Process{Pid: 7}); err == nil {
		t.Errorf("the parent of a process that is being removed is %d", parent)
	}
	if parent, err := Parent(ctx, &process.Process{Pid: 8}); err != nil || parent != 0 {
		t.Errorf("the parent of the first process of a container is %d, %v", parent, err)
	}
}
