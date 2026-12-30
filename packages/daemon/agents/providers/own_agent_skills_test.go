//go:build !js

package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, root, name, description string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), fmt.Appendf(nil, "---\nname: %s\ndescription: %s\n---\nHow to do it.\n", name, description), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestKajiAgentHearsOfItsSkills has a session name the skills of the project and of the user, and a turn without a session none.
func TestKajiAgentHearsOfItsSkills(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writeSkill(t, filepath.Join(home, ".agents", "skills"), "release", "how the user releases")
	path := writeSkill(t, filepath.Join(repo, ".claude", "skills"), "review", "how this project reviews")
	srv := newKajiModelServer(t, func(int, kajiModelRequest) []string { return kajiSays("ok") })
	p, _ := kajiTestProvider(t, srv)
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: repo, Prompt: "go", Background: noBackground{}}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	system := srv.request(t, 0).text("system")
	for _, want := range []string{"how the user releases", "how this project reviews", filepath.Join(path, "SKILL.md")} {
		if !strings.Contains(system, want) {
			t.Errorf("the agent is not told %q", want)
		}
	}
	if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: repo, Prompt: "name this"}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	if system := srv.request(t, 1).text("system"); strings.Contains(system, "how the user releases") {
		t.Error("a turn without a session is told of skills")
	}
}

func TestKajiSkills(t *testing.T) {
	home, repo, outside := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(repo, "app")
	near := writeSkill(t, filepath.Join(cwd, ".agents", "skills"), "build", "of the folder")
	writeSkill(t, filepath.Join(repo, ".agents", "skills"), "build", "of the repository")
	shared := writeSkill(t, filepath.Join(repo, "shared"), "test", "kept once")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "build", "of the user")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "off", "switched off")
	own := writeSkill(t, filepath.Join(home, ".kaji", "skills"), "note", "of Kaji's folder")
	if err := os.MkdirAll(filepath.Join(home, ".agents", "skills", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	private := writeSkill(t, outside, "private", "not the repository's")
	if err := os.MkdirAll(filepath.Join(repo, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(repo, ".claude", "skills", "test")
	want := []string{near, own}
	if err := os.Symlink(shared, linked); err != nil {
		t.Logf("no links here: %v", err)
	} else {
		want = []string{near, linked, own}
		if err := os.Symlink(private, filepath.Join(repo, ".claude", "skills", "private")); err != nil {
			t.Fatal(err)
		}
	}
	got, more := kajiSkills(cwd, home, 0, []string{"off"})
	if strings.Join(got, "\n") != strings.Join(want, "\n") || more != "" {
		t.Fatalf("skills = %q, more %q, want %q", got, more, want)
	}

	many := t.TempDir()
	for i := range 40 {
		writeSkill(t, filepath.Join(many, ".agents", "skills"), fmt.Sprintf("skill-%02d", i), strings.Repeat("x", 100))
	}
	all, more := kajiSkills(repo, many, 200_000, nil)
	if len(all) < 40 || more != "" {
		t.Fatalf("a large model hears of %d skills, more %q", len(all), more)
	}
	few, more := kajiSkills(repo, many, 8_000, nil)
	if len(few) == 0 || len(few) > 12 || !strings.Contains(more, filepath.Join(many, ".agents", "skills")) {
		t.Fatalf("a small model hears of %d skills, more %q", len(few), more)
	}
}
