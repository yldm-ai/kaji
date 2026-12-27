package resources

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestListProcessesTellsHowLongAProcessRuns(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	started := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	procs, err := listProcesses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if p.PID == cmd.Process.Pid {
			if !startedThen(time.Now(), p.Elapsed, started) {
				t.Fatalf("a process started just now has run for %s", p.Elapsed)
			}
			return
		}
	}
	t.Fatal("the process is not in the list")
}
