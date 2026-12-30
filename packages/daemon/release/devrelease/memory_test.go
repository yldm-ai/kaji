//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Commands of all kinds share one budget, whatever each of them would have found free alone.
func TestBudgetIsShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := NewBudget(func(context.Context) uint64 { return 8 })
		if n := b.Lanes(t.Context(), 9, 2); n != 4 {
			t.Errorf("%d lanes, want 4", n)
		}
		var held, most atomic.Int64
		var all sync.WaitGroup
		for i := range 60 {
			each := []int{1, 2, 3}[i%3]
			all.Go(func() {
				n, giveBack, err := b.Take(t.Context(), i%5, uint64(each))
				if err != nil || n < 1 || n > max(1, i%5) {
					t.Errorf("took %d of %d, %v", n, i%5, err)
					return
				}
				now := held.Add(int64(n * each))
				for old := most.Load(); now > old && !most.CompareAndSwap(old, now); old = most.Load() {
				}
				time.Sleep(time.Second)
				held.Add(int64(-n * each))
				giveBack()
				giveBack() // counts once
			})
		}
		all.Wait()
		if most.Load() != 8 || b.held != 0 {
			t.Errorf("at most %d were taken of 8, and %d are left over", most.Load(), b.held)
		}
	})
}

func TestBudgetWaitsForMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var free atomic.Uint64
		free.Store(10)
		b := NewBudget(func(context.Context) uint64 { return free.Load() })
		_, first, err := b.Take(t.Context(), 1, 4)
		if err != nil {
			t.Fatal(err)
		}
		// Another program grew. Nobody says when it shrinks again.
		free.Store(3)
		began := time.Now()
		time.AfterFunc(time.Minute, func() { free.Store(4) })
		_, second, err := b.Take(t.Context(), 1, 4)
		if d := time.Since(began); err != nil || d < time.Minute || d > time.Minute+2*time.Second {
			t.Fatalf("waited %s, %v", d, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, _, err := b.Take(ctx, 1, 4); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a third one had room: %v", err)
		}
		first()
		second()
		// One that is too large for the budget runs alone instead of never.
		n, third, err := b.Take(t.Context(), 5, 100)
		if err != nil || n != 1 {
			t.Fatalf("took %d, %v", n, err)
		}
		third()
	})
}

func TestSingleLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := SingleLane()
		if n := b.Lanes(t.Context(), 9, 1); n != 1 {
			t.Errorf("%d lanes", n)
		}
		var running atomic.Int64
		var all sync.WaitGroup
		for range 9 {
			all.Go(func() {
				n, giveBack, err := b.Take(t.Context(), 9, 1)
				if err != nil || n != 1 || running.Add(1) != 1 {
					t.Errorf("took %d beside others, %v", n, err)
				}
				time.Sleep(time.Second)
				running.Add(-1)
				giveBack()
			})
		}
		all.Wait()
	})
}
