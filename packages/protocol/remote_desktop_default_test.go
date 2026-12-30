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
