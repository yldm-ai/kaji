//go:build !js

package providers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// systemPath is a PATH with the programs of the system but none of the agents, which package managers of Linux put into /usr/bin, where a real one would be started instead of the fake of a test.
func systemPath(t *testing.T) string {
	t.Helper()
	agents := []string{"claude", "codex", "opencode", "everyapi"}
	system := []string{"/usr/bin", "/bin"}
	installed := slices.ContainsFunc(system, func(dir string) bool {
		return slices.ContainsFunc(agents, func(name string) bool {
			_, err := os.Lstat(filepath.Join(dir, name))
			return err == nil
		})
	})
	if !installed {
		return strings.Join(system, string(os.PathListSeparator))
	}
	links := t.TempDir()
	for _, dir := range system {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if slices.Contains(agents, entry.Name()) {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, entry.Name()), filepath.Join(links, entry.Name())); err != nil && !os.IsExist(err) {
				t.Fatal(err)
			}
		}
	}
	return links
}
