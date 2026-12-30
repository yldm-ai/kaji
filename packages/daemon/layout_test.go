// Package daemon holds the subsystems of the daemon, grouped by what they are about. The test here keeps a new one from landing beside the groups.
package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// groups are the directories that hold subsystems and no code of their own. CLAUDE.md says what belongs into each.
var groups = []string{"agents", "automation", "fleet", "internal", "media", "release", "repo", "screen", "system", "workspace"}

// ungrouped are the packages that every group builds on or that put them together. plugins and server also have to keep their paths: installed daemons fetch the directory of plugins by its path, and set the version of what they build through the import path of server.
var ungrouped = []string{"config", "daemontest", "plugins", "server", "store"}

func TestSubsystemsAreGrouped(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && hasCode(t, filepath.Join(entry.Name(), "*.go")) && !slices.Contains(ungrouped, entry.Name()) {
			t.Errorf("packages/daemon/%s belongs into one of the groups %v", entry.Name(), groups)
		}
	}
	for _, group := range groups {
		if !hasCode(t, filepath.Join(group, "*", "*.go")) {
			t.Errorf("the group %s holds no package", group)
		}
	}
	for _, name := range ungrouped {
		if !hasCode(t, filepath.Join(name, "*.go")) {
			t.Errorf("packages/daemon/%s is gone", name)
		}
	}
}

func hasCode(t *testing.T, pattern string) bool {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return len(files) > 0
}
