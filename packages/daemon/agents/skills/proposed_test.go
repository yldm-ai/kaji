//go:build !js

package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yldm-ai/kaji/packages/daemon/agents/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProposedSkill(t *testing.T) {
	m, roots := newTestManager(t, fstest.MapFS{"kaji-review/SKILL.md": {Data: []byte("---\nname: kaji-review\n---\n")}})
	if err := os.MkdirAll(filepath.Join(roots[1], "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Kaji-Review": "Kaji comes with", "mine": "is installed", "../up": "cannot be the name", "a b": "cannot be the name", "": "cannot be the name"} {
		if _, err := m.CheckProposal(protocol.SkillProposal{Name: name}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a proposal named %q: %v, want %q", name, err, want)
		}
		if err := m.AddProposed(name, "When to use it.", "Do it."); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a skill named %q: %v, want %q", name, err, want)
		}
	}
	p, err := m.CheckProposal(protocol.SkillProposal{Name: "release-notes", Description: "Write\nnotes", Instructions: "Run it.\u200bThen stop.\n\n- one"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Instructions != "Run it.<U+200B>Then stop.\n\n- one" || p.Description != "Write notes" {
		t.Errorf("shown as %q and %q", p.Description, p.Instructions)
	}

	description := `Write the notes: "what changed", for users # not for us`
	if err := m.AddProposed("release-notes", description, "\nCollect the merged pull requests.\n"); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		text := readFile(t, filepath.Join(root, "release-notes", "SKILL.md"))
		fields, body, _ := frontmatter.Fields([]byte(text))
		if fields["name"] != "release-notes" || fields["description"] != description || strings.TrimSpace(string(body)) != "Collect the merged pull requests." {
			t.Errorf("%s holds %q", root, text)
		}
	}
	list, err := m.RepositorySkills()
	if err != nil || len(list) != 1 || list[0].Name != "release-notes" || list[0].Repository != "" || list[0].Edited || list[0].InstalledAt.IsZero() {
		t.Fatalf("listed as %+v, %v", list, err)
	}
	if err := m.AddProposed("release-notes", description, "Other."); err == nil {
		t.Error("a second skill of the same name replaced the first")
	}
	if list, err = m.RemoveRepositorySkill("release-notes"); err != nil || len(list) != 0 {
		t.Fatalf("after removing it: %+v, %v", list, err)
	}
	if skillPresent(roots, "release-notes") {
		t.Error("its folders are still there")
	}
}
