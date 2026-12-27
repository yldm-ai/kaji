package studio

import (
	"runtime/debug"
	"testing"
)

// TestLoadLean checks that two scenes that load at the same time leave Go's garbage collection as they found it.
func TestLoadLean(t *testing.T) {
	percent := func() int {
		p := debug.SetGCPercent(100)
		debug.SetGCPercent(p)
		return p
	}
	before := percent()
	first, second := loadLean(), loadLean()
	first()
	if got := percent(); got != 30 {
		t.Errorf("Go collects at %d percent while a scene still loads, want 30", got)
	}
	second()
	if got := percent(); got != before {
		t.Errorf("Go collects at %d percent after the scenes are loaded, want %d", got, before)
	}
}
