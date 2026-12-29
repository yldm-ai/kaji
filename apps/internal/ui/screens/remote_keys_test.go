package screens

import (
	"slices"
	"strings"
	"testing"
)

// TestRemoteShortcutsOfEachSystem presses what each system answers to. Windows takes the key that locks from its own keyboard alone, so its bar has none.
func TestRemoteShortcutsOfEachSystem(t *testing.T) {
	for os, want := range map[string]map[string]string{
		"darwin":  {"undo": "cmd+z", "windows": "ctrl+up", "search": "cmd+space", "screenshot": "cmd+shift+3", "close-window": "cmd+w", "lock": "ctrl+cmd+q"},
		"windows": {"undo": "ctrl+z", "windows": "cmd+tab", "search": "cmd+s", "screenshot": "cmd+shift+s", "close-window": "alt+f4", "lock": ""},
		"linux":   {"undo": "ctrl+z", "windows": "", "search": "", "screenshot": "", "close-window": "alt+f4", "lock": "cmd+l"},
	} {
		all := remoteShortcuts(os)
		for id, keys := range want {
			got := ""
			if i := slices.IndexFunc(all, func(s remoteShortcut) bool { return s.id == id }); i >= 0 {
				got = strings.Join(append(slices.Clone(all[i].mods), all[i].key), "+")
			}
			if got != keys {
				t.Errorf("%s: %s presses %q, want %q", os, id, got, keys)
			}
		}
	}
}
