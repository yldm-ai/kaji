package screens

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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

// TestRemoteKeysOfAnotherLayout types on a Russian keyboard: a text gets its letter, and a shortcut the Latin one that the other computer knows it by.
func TestRemoteKeysOfAnotherLayout(t *testing.T) {
	for _, c := range []struct {
		key, code string
		held      core.Modifiers
		want      string
	}{
		{"с", "KeyC", core.Modifiers{}, "с"},
		{"с", "KeyC", core.Modifiers{Control: true}, "c"},
		{"с", "KeyC", core.Modifiers{Platform: true}, "c"},
		{"q", "KeyA", core.Modifiers{Control: true}, "q"},
		{"ctrl", "ControlLeft", core.Modifiers{Control: true}, ""},
	} {
		if got := remoteKeyName(core.KeyEvent{Key: c.key, Code: c.code, Modifiers: c.held}); got != c.want {
			t.Errorf("%s with %+v is %q, want %q", c.key, c.held, got, c.want)
		}
	}
}
