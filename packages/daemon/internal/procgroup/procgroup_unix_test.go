//go:build unix && !js

package procgroup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startWithChild starts a shell that has started a program of its own and returns that program's process ID.
func startWithChild(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// ended waits until nobody holds the writing end of the pipe any more, which the child inherited.
func ended(t *testing.T, held io.Reader) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, held)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the child outlived its parent")
	}
}

func TestEndOfTheContextStopsChildren(t *testing.T) {
	for name, set := range map[string]func(*exec.Cmd){"group": KillOnCancel, "session": StopSession} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 60 & echo $!; wait")
			held, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			set(cmd)
			startWithChild(t, cmd)
			cancel()
			ended(t, held)
			if err := cmd.Wait(); err == nil {
				t.Fatal("a stopped command ended without an error")
			}
		})
	}
}

// The shell is gone when its context ends, and only what it left behind remains.
func TestKillReachesChildrenOfAnEndedCommand(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 60 & echo $!")
	held, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	Isolate(cmd)
	startWithChild(t, cmd)
	if _, err := cmd.Process.Wait(); err != nil {
		t.Fatal(err)
	}
	Kill(cmd)
	ended(t, held)
}

func TestIsolateKeepsOtherAttributes(t *testing.T) {
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Noctty: true}
	Isolate(cmd)
	if !cmd.SysProcAttr.Noctty || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("attributes %+v", cmd.SysProcAttr)
	}
}

func TestCommandsThatHaveNotStarted(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "/nonexistent/program")
	KillOnCancel(cmd)
	if err := cmd.Start(); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("start: %v", err)
	}
	Kill(cmd)
	KillSession(cmd)
}
