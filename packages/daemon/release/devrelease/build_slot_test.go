//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBuildSlotPoolCapsConcurrentBuilds(t *testing.T) {
	dir := t.TempDir()
	serverPool := &BuildSlotPool{Dir: dir, Limit: 1, Poll: 10 * time.Millisecond}
	phonePool := &BuildSlotPool{Dir: dir, Limit: 1, Poll: 10 * time.Millisecond}

	first, ok, err := serverPool.TryAcquire("server-rollout")
	if err != nil || !ok {
		t.Fatalf("first TryAcquire = (%v, %v, %v), want acquired", first, ok, err)
	}
	defer first.Release()

	if second, ok, err := phonePool.TryAcquire("ios-phone-simulator"); err != nil || ok || second != nil {
		t.Fatalf("second TryAcquire while full = (%v, %v, %v), want busy", second, ok, err)
	}
	if got := phonePool.Holders(); !strings.Contains(got, "server-rollout") {
		t.Fatalf("Holders() = %q, want mention of server-rollout", got)
	}

	// Acquire waits until the first build releases its slot.
	waited := make(chan string, 1)
	acquired := make(chan *BuildSlot, 1)
	go func() {
		slot, err := phonePool.Acquire(context.Background(), "ios-phone-simulator", func(holders string) {
			waited <- holders
		})
		if err != nil {
			t.Errorf("Acquire failed: %v", err)
			return
		}
		acquired <- slot
	}()

	select {
	case holders := <-waited:
		if !strings.Contains(holders, "server-rollout") {
			t.Fatalf("wait callback holders = %q, want server-rollout", holders)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Acquire did not notify waiter while slot was held")
	}

	select {
	case s := <-acquired:
		s.Release()
		t.Fatal("Acquire succeeded before first slot was released")
	case <-time.After(50 * time.Millisecond):
	}

	first.Release()

	select {
	case s := <-acquired:
		defer s.Release()
		if s.Index != 0 {
			t.Fatalf("acquired slot index = %d, want 0", s.Index)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Acquire did not unblock after first slot released")
	}
}

func TestBuildSlotPoolMultipleSlotsAndCancel(t *testing.T) {
	dir := t.TempDir()
	pool := &BuildSlotPool{Dir: dir, Limit: 2, Poll: 10 * time.Millisecond}

	s1, ok, err := pool.TryAcquire("build-1")
	if err != nil || !ok {
		t.Fatalf("s1 = (%v, %v, %v)", s1, ok, err)
	}
	defer s1.Release()

	s2, ok, err := pool.TryAcquire("build-2")
	if err != nil || !ok {
		t.Fatalf("s2 = (%v, %v, %v)", s2, ok, err)
	}
	defer s2.Release()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if s3, err := pool.Acquire(ctx, "build-3", nil); err == nil {
		s3.Release()
		t.Fatal("expected context deadline exceeded when all 2 slots are held")
	}
}

func TestResolveMaxConcurrentBuilds(t *testing.T) {
	t.Setenv(MaxConcurrentBuildsEnv, "")
	if got := ResolveMaxConcurrentBuilds(0); got != DefaultMaxConcurrentBuilds {
		t.Fatalf("default = %d, want %d", got, DefaultMaxConcurrentBuilds)
	}
	t.Setenv(MaxConcurrentBuildsEnv, "3")
	if got := ResolveMaxConcurrentBuilds(0); got != 3 {
		t.Fatalf("env = %d, want 3", got)
	}
	if got := ResolveMaxConcurrentBuilds(2); got != 2 {
		t.Fatalf("explicit = %d, want 2", got)
	}
}
