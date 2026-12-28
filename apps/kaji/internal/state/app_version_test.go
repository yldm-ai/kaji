package state

import "testing"

func TestVersionText(t *testing.T) {
	for _, tc := range []struct{ version, build, want, release string }{
		{"0.2.2", "104", "0.2.2 (104)", "0.2.2.104"},
		{"0.2.2.104", "0.2.2.104", "0.2.2.104", "0.2.2.104"},
		{"0.2.2.104", "", "0.2.2.104", "0.2.2.104"},
		{"0.2.2.104-dev.3", "0.2.2.104-dev.3", "0.2.2.104-dev.3", "0.2.2.104-dev.3"},
		{"", "", "", ""},
	} {
		if got := versionText(tc.version, tc.build); got != tc.want {
			t.Errorf("versionText(%q, %q) = %q, want %q", tc.version, tc.build, got, tc.want)
		}
		if got := releaseText(tc.version, tc.build); got != tc.release {
			t.Errorf("releaseText(%q, %q) = %q, want %q", tc.version, tc.build, got, tc.release)
		}
	}
}
