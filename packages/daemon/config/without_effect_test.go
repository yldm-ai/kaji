package config

import (
	"slices"
	"testing"
)

func TestSettingsWithoutEffectAreNamedWhenTheyAreSwitchedOff(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := SettingsWithoutEffect(m.Config()); len(got) != 0 {
		t.Errorf("the defaults are said to have no effect: %q", got)
	}
	var want []string
	for _, path := range []string{"require_protected_security", "serve_web_ui"} {
		cfg, err := m.SetConfigValue(path, false)
		if err != nil {
			t.Fatal(err)
		}
		if want = append(want, SettingWithoutEffect(path)); !slices.Equal(SettingsWithoutEffect(cfg), want) || want[len(want)-1] == "" {
			t.Errorf("after %s: %q, want %q", path, SettingsWithoutEffect(cfg), want)
		}
	}
	if got := SettingWithoutEffect("listen_addr"); got != "" {
		t.Errorf("listen_addr: %q", got)
	}
}
