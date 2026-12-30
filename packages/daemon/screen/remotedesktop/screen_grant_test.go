package remotedesktop

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestScreenGrantIsSeenWhileTheDaemonRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		allowed, asks := false, 0
		g := &screenGrant{ask: func() bool { asks++; return allowed }}
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				if g.Granted() {
					t.Error("granted before the user allowed it")
				}
			})
		}
		wg.Wait()
		if asks != 1 {
			t.Fatalf("%d processes for questions at the same time, want 1", asks)
		}
		allowed = true
		time.Sleep(screenGrantTTL)
		if !g.Granted() {
			t.Fatal("a grant given while the daemon runs is not seen")
		}
		time.Sleep(time.Hour)
		if !g.Granted() || asks != 2 {
			t.Fatalf("a grant once seen was asked for again: %d questions", asks)
		}
	})
}

func TestScreenGrantWithoutTheCLI(t *testing.T) {
	if (&screenGrant{}).Granted() {
		t.Fatal("granted although nobody could be asked")
	}
}
