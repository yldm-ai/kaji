package state

import "testing"

// A restart into an update leaves the daemon alone, whatever the user chose for a quit, and a restart that did not come changes nothing.
func TestARestartIntoAnUpdateKeepsTheDaemon(t *testing.T) {
	lc := &DaemonLifecycle{manage: true}
	if keep, _, _ := lc.prefs(); keep {
		t.Fatal("a quit keeps the daemon")
	}
	lc.setRestarting(true)
	if keep, manage, _ := lc.prefs(); !keep || !manage {
		t.Error("the restart stops the daemon")
	}
	lc.setRestarting(false)
	if keep, _, _ := lc.prefs(); keep {
		t.Error("the quit after a restart that did not come keeps the daemon")
	}
}
