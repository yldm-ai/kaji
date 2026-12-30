//go:build !js

package scripts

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

// What a project declares is shown to everybody who may look at it, so none of it comes from outside of the repository.
func TestDeclaringFilesStayInTheRepository(t *testing.T) {
	for name, content := range map[string]string{
		"kaji.yaml":    "scripts:\n  - id: private\n    command: private-command\n",
		"paseo.json":   `{"scripts":{"private":"private-command"}}`,
		"package.json": `{"scripts":{"private":"private-command"}}`,
		"Makefile":     "private:\n\ttrue\n",
		"Cargo.toml":   "private",
	} {
		for _, inside := range []bool{true, false} {
			dir := projectWithLink(t, name, content, inside)
			found, err := new(Manager).Discover(dir)
			if inside && (err != nil || len(found) == 0) {
				t.Errorf("%s: a link inside the repository gave %v, %v", name, found, err)
			}
			if !inside && (len(found) > 0 || strings.Contains(fmt.Sprint(err), "private")) {
				t.Errorf("%s: a link out of the repository gave %v, %v", name, found, err)
			}
		}
	}
	// A file that does not parse is quoted in the error.
	dir := projectWithLink(t, "kaji.yaml", "private words\n", false)
	if _, err := new(Manager).Discover(dir); err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("a file outside of the repository gave %v", err)
	}
}
