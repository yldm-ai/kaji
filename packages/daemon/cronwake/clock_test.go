//go:build !js

package cronwake

import (
	"testing"
	"time"
)

// A clock that is set back leaves the cron waiting for a time that is far away now, as a sleep does.
func TestAClockSetBackCountsAsAGap(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if !Slept(base, base.Add(-3*time.Hour)) {
		t.Fatal("the fires that wait for the old clock are not set again")
	}
	if Slept(base, base.Add(Tick-time.Second)) {
		t.Fatal("a small correction counted as a gap")
	}
}
