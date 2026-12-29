//go:build !js

package config

import (
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// `kaji daemon config set` refuses what git would refuse for the next worktree, as the app does.
func TestSetRefusesBranchDefaultsGitDoesNotTake(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{"worktrees.branch_prefix": "mei/", "worktrees.base": "develop"} {
		if _, err := mgr.SetConfigValue(path, value); err != nil {
			t.Fatalf("%s %q: %v", path, value, err)
		}
	}
	before, err := os.ReadFile(mgr.configPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path  string
		value any
	}{
		{"worktrees.branch_prefix", "my work/"},
		{"worktrees.branch_prefix", "-x/"},
		{"worktrees.branch_prefix", "a//"},
		{"worktrees.branch_prefix", strings.Repeat("a", protocol.MaxBranchPrefix+1)},
		{"worktrees.base", "a..b"},
		{"worktrees.base", "HEAD"},
		{"worktrees", map[string]any{"base": "a..b"}},
	} {
		if _, err := mgr.SetConfigValue(c.path, c.value); err == nil || !strings.Contains(err.Error(), c.path) {
			t.Errorf("%s %q: %v", c.path, c.value, err)
		}
	}
	if after, err := os.ReadFile(mgr.configPath()); err != nil || string(after) != string(before) {
		t.Errorf("a refused value changed config.yaml: %v\n%s", err, after)
	}

	// A bad name in a file written before the check stops neither the start nor other settings.
	if err := os.WriteFile(mgr.configPath(), []byte(strings.Replace(string(before), "mei/", "my work/", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if mgr, err = Open(mgr.HomeDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetConfigValue("worktrees.base", "main"); err != nil {
		t.Errorf("another setting beside a bad prefix: %v", err)
	}
	if _, err := mgr.UnsetConfigValue("worktrees.branch_prefix"); err != nil {
		t.Errorf("removing the bad prefix: %v", err)
	}
}
