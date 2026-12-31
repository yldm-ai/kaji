//go:build !js

package profiles

import (
	"maps"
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

// Tools that install a skill once for several agents keep it in one folder and link the folders of the others to it.
func TestLinkedSkillFoldersAreFound(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	const skill = "---\nname: tables\ndescription: first\n---\nbody"
	elsewhere := filepath.Join(t.TempDir(), "charts")
	write(filepath.Join(home, ".agents", "skills", "tables", "SKILL.md"), skill)
	write(filepath.Join(elsewhere, "SKILL.md"), "---\nname: charts\ndescription: first\n---\nbody")
	link(filepath.Join("..", "..", ".agents", "skills", "tables"), filepath.Join(home, ".claude", "skills", "tables"))
	link(elsewhere, filepath.Join(home, ".claude", "skills", "charts"))
	link(filepath.Join(home, "gone"), filepath.Join(home, ".claude", "skills", "broken"))
	link(elsewhere, filepath.Join(dir, ".agents", "skills", "outside"))
	write(filepath.Join(dir, "shared", "SKILL.md"), "---\nname: ours\n---\nbody")
	link(filepath.Join("..", "..", "shared"), filepath.Join(dir, ".agents", "skills", "ours"))

	m := new(Manager)
	want := func(expected map[string]string) {
		t.Helper()
		got := map[string]string{}
		for _, s := range m.DiscoverSkills(dir) {
			if s.Source != "builtin" {
				got[s.ID] = s.Description + ": " + strings.Join(s.Agents, " ")
			}
		}
		if !maps.Equal(got, expected) {
			t.Errorf("found %v\nwant %v", got, expected)
		}
	}
	ours := "body: codex gemini opencode copilot pi omp kaji"
	want(map[string]string{"workspace:ours": ours, "user:tables": "first: codex gemini opencode copilot pi omp kaji claude", "user:charts": "first: claude opencode kaji"})
	// A change behind a link is noticed.
	write(filepath.Join(elsewhere, "SKILL.md"), "---\nname: charts\ndescription: another\n---\nbody")
	want(map[string]string{"workspace:ours": ours, "user:tables": "first: codex gemini opencode copilot pi omp kaji claude", "user:charts": "another: claude opencode kaji"})
}
