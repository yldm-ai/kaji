//go:build !js

package prompts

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

func TestListedPromptsStayInTheRepository(t *testing.T) {
	for name, content := range map[string]string{
		"kaji.yaml":  "prompts:\n  - name: private\n    body: private words\n",
		"paseo.json": `{"prompts":[{"name":"private","body":"private words"}]}`,
	} {
		for _, inside := range []bool{true, false} {
			dir := projectWithLink(t, name, content, inside)
			got, err := LoadRepo(dir)
			if inside && (err != nil || len(got) != 1) {
				t.Errorf("%s: a link inside the repository gave %+v, %v", name, got, err)
			}
			if !inside && (err == nil || len(got) != 0 || strings.Contains(fmt.Sprint(err), "private")) {
				t.Errorf("%s: a link out of the repository gave %+v, %v", name, got, err)
			}
		}
	}
}
