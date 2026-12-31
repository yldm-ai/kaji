//go:build unix && !ios && !android

package proctable

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

func startSleep(t *testing.T) *process.Process {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return &process.Process{Pid: int32(cmd.Process.Pid)}
}

func TestTheTableKnowsAChild(t *testing.T) {
	ctx, before := t.Context(), time.Now()
	child := startSleep(t)
	all, err := All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	has := func(list []*process.Process, pid int32) bool {
		return slices.ContainsFunc(list, func(p *process.Process) bool { return p.Pid == pid })
	}
	if !has(all, child.Pid) || !has(all, 1) || !has(all, int32(os.Getpid())) {
		t.Fatalf("%d processes lack the child, the first one or this one", len(all))
	}
	if parent, err := Parent(ctx, child); err != nil || parent != int32(os.Getpid()) {
		t.Fatalf("Parent = %d, %v; want %d", parent, err, os.Getpid())
	}
	if name, err := Name(ctx, child); err != nil || name != "sleep" {
		t.Fatalf("Name = %q, %v", name, err)
	}
	if at, err := Started(ctx, child); err != nil || at.Before(before.Add(-2*time.Second)) || at.After(time.Now().Add(2*time.Second)) {
		t.Fatalf("Started = %v, %v; it was started at %v", at, err, before)
	}
	if Ended(ctx, child) {
		t.Fatal("a running child counts as ended")
	}
	children, err := Children(ctx, &process.Process{Pid: int32(os.Getpid())})
	if err != nil || !has(children, child.Pid) || has(children, 1) {
		t.Fatalf("Children = %v, %v", children, err)
	}
	if _, err := Parent(ctx, &process.Process{Pid: 1}); err != nil {
		t.Fatalf("the parent of a process of root: %v", err)
	}
}

func TestAZombieHasEnded(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process.Process{Pid: int32(cmd.Process.Pid)}
	for end := time.Now().Add(20 * time.Second); !Ended(t.Context(), p); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a zombie does not count as ended")
		}
	}
	_, _ = Started(t.Context(), p)
	_ = cmd.Wait()
	if _, err := Name(context.Background(), p); err == nil {
		t.Fatal("a process that is gone still has a name")
	}
	if _, err := Started(t.Context(), p); err == nil {
		t.Fatal("a process that is gone still has a start time")
	}
}
