package protocol

import "testing"

func TestMigrateRemoteDesktop(t *testing.T) {
	for _, tc := range []struct {
		goos           string
		before, wanted bool
	}{{"darwin", false, true}, {"windows", false, true}, {"linux", false, false}, {"linux", true, true}} {
		c := DaemonConfig{RemoteDesktop: tc.before}
		if !MigrateRemoteDesktop(&c, tc.goos) || c.RemoteDesktop != tc.wanted {
			t.Errorf("%s with %v became %v", tc.goos, tc.before, c.RemoteDesktop)
		}
		c.RemoteDesktop = false
		if MigrateRemoteDesktop(&c, tc.goos) || c.RemoteDesktop {
			t.Errorf("%s was changed again after it was switched off", tc.goos)
		}
	}
}

func TestMigrateRemoteDesktopForCloudNodes(t *testing.T) {
	// Fresh or v0 cloud node enables remote desktop and stamps v2.
	c := DaemonConfig{RemoteDesktop: false, RemoteDesktopVersion: 0}
	if !MigrateRemoteDesktopFor(&c, "linux", true) || !c.RemoteDesktop || c.RemoteDesktopVersion != 2 {
		t.Fatalf("v0 cloud node: %+v", c)
	}
	// Existing cloud node that was previously migrated at v1 (when Linux defaulted off) also gets enabled once.
	v1 := DaemonConfig{RemoteDesktop: false, RemoteDesktopVersion: 1}
	if !MigrateRemoteDesktopFor(&v1, "linux", true) || !v1.RemoteDesktop || v1.RemoteDesktopVersion != 2 {
		t.Fatalf("v1 cloud node: %+v", v1)
	}
	// Turning it off on a cloud node afterwards lasts.
	v1.RemoteDesktop = false
	if MigrateRemoteDesktopFor(&v1, "linux", true) || v1.RemoteDesktop {
		t.Fatalf("cloud node was re-enabled after switch-off: %+v", v1)
	}
	// A macOS/Windows host whose user switched remote desktop off at v1 must stay off.
	for _, osName := range []string{"darwin", "windows"} {
		desk := DaemonConfig{RemoteDesktop: false, RemoteDesktopVersion: 1}
		if MigrateRemoteDesktopFor(&desk, osName, false) || desk.RemoteDesktop {
			t.Fatalf("%s host was re-enabled after v1 switch-off: %+v", osName, desk)
		}
	}
}
