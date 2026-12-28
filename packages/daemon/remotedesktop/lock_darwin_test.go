//go:build darwin && !ios

package remotedesktop

import "testing"

// TestMacLockIsFound checks that macOS has what locks its screen. It locks nothing.
func TestMacLockIsFound(t *testing.T) {
	if !loadLock() {
		t.Fatal("macOS does not have the lock screen's functions where they are looked for")
	}
	t.Logf("locked: %v", (&macBackend{}).Locked())
}
