//go:build !js && !ios && !android

package localdaemon

import "testing"

func TestSharedClients(t *testing.T) {
	for _, firstStudio := range []bool{false, true} {
		home := t.TempDir()
		a := joinClients(home, firstStudio)
		if a.otherActive() {
			t.Fatal("first client is alone")
		}
		b := joinClients(home, !firstStudio)
		if !a.otherActive() || !b.otherActive() {
			t.Fatal("a client could stop the other's daemon")
		}
		h := &Handle{mode: ModeManaged, clients: a, keepRunning: true}
		h.Close()
		if b.otherActive() {
			t.Fatal("closing the first app did not release its lock")
		}
		b.own.Release()
	}
}
