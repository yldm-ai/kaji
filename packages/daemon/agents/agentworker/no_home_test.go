//go:build unix && !ios && !android

package agentworker_test

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// checkEvery is how often the workers of these tests look at their files.
const checkEvery = 100 * time.Millisecond

func onlyWorker(t *testing.T, f *fixture) int {
	t.Helper()
	pids := f.workers()
	if len(pids) != 1 {
		t.Fatalf("workers: %v", pids)
	}
	return pids[0]
}

func awaitEnd(t *testing.T, pid int) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(checkEvery) {
		if time.Now().After(until) {
			_ = syscall.Kill(pid, syscall.SIGTERM)
			t.Fatalf("worker %d still runs with nobody who can find it", pid)
		}
	}
}

// Checks deleted their homes, and workers that had finished work for a daemon stayed for a week.
func TestAWorkerWhoseHomeIsDeletedEnds(t *testing.T) {
	t.Setenv("KAJI_AGENT_TEST_CHECK", checkEvery.String())
	for _, finished := range []bool{true, false} {
		name := "working"
		if finished {
			name = "finished"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.awaitLines(f.session("steps"), 3)
			pid := onlyWorker(t, f)
			f.stop()
			if finished {
				f.release("go-steps")
				time.Sleep(500 * time.Millisecond)
			}
			if err := os.RemoveAll(f.home); err != nil {
				t.Fatal(err)
			}
			awaitEnd(t, pid)
		})
	}
}

func TestAWorkerWithADaemonOutlivesItsFiles(t *testing.T) {
	t.Setenv("KAJI_AGENT_TEST_CHECK", checkEvery.String())
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	pid := onlyWorker(t, f)
	if err := os.RemoveAll(filepath.Join(f.home, "agent-workers")); err != nil {
		t.Fatal(err)
	}
	// Longer than what ends a worker without a daemon.
	time.Sleep(30 * checkEvery)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the worker ended: %v", err)
	}
	f.release("go-steps")
	f.await(id, "the turn to end", idle)
	f.expect(id, stepsDone...)
	f.stop()
	awaitEnd(t, pid)
}

// A home with a long path has the socket in /tmp, where a cleaner removes it after some days.
func TestAWorkerWithoutItsSocketIsFoundByTheNextDaemon(t *testing.T) {
	t.Setenv("KAJI_AGENT_TEST_CHECK", checkEvery.String())
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	before := f.workers()
	sockets, _ := filepath.Glob(filepath.Join(f.home, "agent-workers", "*.sock"))
	if len(sockets) != 1 {
		t.Fatalf("sockets: %v", sockets)
	}
	if err := os.Remove(sockets[0]); err != nil {
		t.Fatal(err)
	}
	var mode os.FileMode
	for until := time.Now().Add(20 * time.Second); mode != 0o600; time.Sleep(checkEvery) {
		if time.Now().After(until) {
			t.Fatalf("no socket for its user, mode %o", mode)
		}
		if info, err := os.Lstat(sockets[0]); err == nil {
			mode = info.Mode().Perm()
		}
	}
	f.restart()
	f.release("go-steps")
	f.await(id, "the turn to end", idle)
	f.expect(id, stepsDone...)
	if after := f.workers(); len(before) != 1 || !slices.Equal(before, after) {
		t.Fatalf("the turn must stay in its worker: %v then %v", before, after)
	}
}
