//go:build !js

package profiles

import (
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

func TestProjectSkillsStayInTheRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	found := func(dir string) bool {
		for _, s := range new(Manager).DiscoverSkills(dir) {
			if strings.Contains(s.Content+s.Name, "private") {
				return true
			}
		}
		return false
	}
	const skill = "---\nname: private\n---\nprivate words\n"
	for _, inside := range []bool{true, false} {
		if got := found(projectWithLink(t, ".agents/skills/one/SKILL.md", skill, inside)); got != inside {
			t.Errorf("a skill that is a link, inside %v: found %v", inside, got)
		}
		dir := projectWithLink(t, "unused", "", inside)
		target, err := filepath.EvalSymlinks(filepath.Join(dir, "unused"))
		if err != nil {
			t.Fatal(err)
		}
		folder := filepath.Dir(target)
		if err := os.MkdirAll(filepath.Join(folder, "one"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "one", "SKILL.md"), []byte(skill), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(folder, filepath.Join(dir, "skills")); err != nil {
			t.Fatal(err)
		}
		if got := found(dir); got != inside {
			t.Errorf("a folder of skills that is a link, inside %v: found %v", inside, got)
		}
	}
}
