//go:build !js

package worktree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// projectWithLink makes a repository whose folder app has name as a link to a file with content, which lies in the repository or outside of it, and gives the folder.
func projectWithLink(t *testing.T, name, content string, inside bool) string {
	t.Helper()
	repo := t.TempDir()
	dir, target := filepath.Join(repo, "app"), filepath.Join(repo, "shared", "file")
	if !inside {
		target = filepath.Join(t.TempDir(), "file")
	}
	link := filepath.Join(dir, filepath.FromSlash(name))
	for _, folder := range []string{filepath.Join(repo, ".git"), filepath.Dir(target), filepath.Dir(link)} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	return dir
}

func TestProjectFilesStayInTheRepository(t *testing.T) {
	for name, content := range map[string]string{
		"kaji.yaml":  "worktree:\n  setup: private-command\nship:\n  mode: trunk\n",
		"paseo.json": `{"worktree":{"setup":"private-command"}}`,
	} {
		for _, inside := range []bool{true, false} {
			dir := projectWithLink(t, name, content, inside)
			cfg, err := Load(dir)
			if inside && (err != nil || len(cfg.Setup) != 1) {
				t.Errorf("%s: a link inside the repository gave %+v, %v", name, cfg, err)
			}
			if !inside && (err == nil || len(cfg.Setup) != 0 || strings.Contains(fmt.Sprint(err), "private")) {
				t.Errorf("%s: a link out of the repository gave %+v, %v", name, cfg, err)
			}
		}
	}
	dir := projectWithLink(t, "kaji.yaml", "ship:\n  mode: private\n", false)
	if ship, err := LoadShip(dir); ship != nil || err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("LoadShip = %+v, %v", ship, err)
	}
	if cloud, err := LoadCloud(dir); err == nil {
		t.Errorf("LoadCloud = %+v, %v", cloud, err)
	}
	for name, content := range map[string]string{"package.json": `{"packageManager":"yarn@4"}`, "yarn.lock": ""} {
		for inside, want := range map[bool]string{true: "yarn", false: "npm"} {
			if got := PackageManager(projectWithLink(t, name, content, inside)); got != want {
				t.Errorf("%s, inside %v: PackageManager = %q, want %q", name, inside, got, want)
			}
		}
	}
}
