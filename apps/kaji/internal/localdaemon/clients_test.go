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

func TestSwitchingHostsReleasesClient(t *testing.T) {
	home := t.TempDir()
	a := &Handle{mode: ModeManaged, clients: joinClients(home, true)}
	b := joinClients(home, false)
	defer b.own.Release()
	if !b.otherActive() {
		t.Fatal("Studio did not acquire its lock")
	}
	a.Detach()
	if b.otherActive() {
		t.Fatal("Studio still owns the old home")
	}
}

func TestProductsAdoptTheSameService(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", current)
	for _, firstStudio := range []bool{false, true} {
		home, started := startPrevious(t, previous)
		first, err := Launch(LaunchOptions{Home: home, Studio: firstStudio, AppVersion: "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		second, err := Launch(LaunchOptions{Home: home, Studio: !firstStudio, AppVersion: "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if first.PID() != started.PID || second.PID() != started.PID || second.PendingUpdate() != nil {
			t.Fatal("the second app must adopt the service without replacing it")
		}
		first.Close()
		if running(t, home).PID != started.PID {
			t.Fatal("first quit replaced the service")
		}
		second.SetKeepRunning(true)
		second.Close()
		if running(t, home).PID != started.PID {
			t.Fatal("the last client's keep-running preference was ignored")
		}
	}
}
