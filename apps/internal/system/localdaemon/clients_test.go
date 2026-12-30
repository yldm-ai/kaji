//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"path/filepath"
	"testing"
)

// pairs are two clients that share a daemon, in the order they start. "next" stands for any client that came after the first two.
var pairs = [][2]string{{"", "studio"}, {"studio", ""}, {"", "next"}, {"next", "studio"}, {"next", "other"}}

// The releases of Kaji Desktop and Kaji Studio look for each other by these names.
func TestLockNames(t *testing.T) {
	for client, want := range map[string]string{"": "desktop.lock", "studio": "studio.lock", "next": "client-next.lock"} {
		if got := lockName(client); got != want {
			t.Errorf("the lock of %q is %s, want %s", client, got, want)
		}
	}
}

func TestSharedClients(t *testing.T) {
	for _, pair := range pairs {
		home := t.TempDir()
		a := joinClients(home, pair[0])
		if a.otherActive() {
			t.Fatal("first client is alone")
		}
		b := joinClients(home, pair[1])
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
	a := &Handle{mode: ModeManaged, clients: joinClients(home, "studio")}
	b := joinClients(home, "")
	defer b.own.Release()
	if !b.otherActive() {
		t.Fatal("Studio did not acquire its lock")
	}
	a.Detach()
	if b.otherActive() {
		t.Fatal("Studio still owns the old home")
	}
}

// An app whose daemon did not stop still counts as one that uses it.
func TestAFailedStopKeepsTheClient(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "kaji.pid"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &Handle{mode: ModeManaged, home: home, clients: joinClients(home, "studio")}
	defer a.Detach()
	b := joinClients(home, "")
	defer b.own.Release()
	if err := a.Stop(); err == nil {
		t.Fatal("the daemon was stopped without its record")
	}
	if !b.otherActive() {
		t.Fatal("the app gave up the daemon that it did not stop")
	}
}

func TestProductsAdoptTheSameService(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", current)
	for _, pair := range pairs[:3] {
		home, started := startPrevious(t, previous)
		first, err := Launch(LaunchOptions{Home: home, Client: pair[0], AppVersion: "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		second, err := Launch(LaunchOptions{Home: home, Client: pair[1], AppVersion: "1.0.0"})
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
