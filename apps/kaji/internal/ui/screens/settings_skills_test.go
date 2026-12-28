package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSkillText(t *testing.T) {
	for in, want := range map[string]string{
		"---\nname: pdf\n---\n\n# PDF\n\n---\n\nMore\n": "# PDF\n\n---\n\nMore",
		"---\r\nname: pdf\r\n---\r\nRead it":            "Read it",
		"Use it.\n\n---\n\nAnd then":                    "Use it.\n\n---\n\nAnd then",
		"---\nname: pdf\n---\n":                         "",
		"":                                              "",
	} {
		if got := skillText(in); got != want {
			t.Errorf("skillText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSkillsAreFoundAndRead searches a list too long to look through and opens a skill.
func TestSkillsAreFoundAndRead(t *testing.T) {
	r := fakehost.Start(t, nil, settingsProfilesAndSkills)
	skills := []protocol.AgentSkill{
		{ID: "user:pdf", Name: "pdf", Description: "Reads and fills documents", Source: "user", Path: "/home/me/.agents/skills/pdf/SKILL.md", Content: "---\nname: pdf\ndescription: Reads and fills documents\n---\n\n# Working with documents\n\nRead the *whole* file first.\n\n![a page](https://example.com/page.png)\n"},
	}
	r.State.Skills.Set(skills)
	r.WaitFor("id:skill-read-user:pdf", 5*time.Second)
	if r.Exists("id:skills-search") {
		t.Error("a list of one skill has a search")
	}
	for _, name := range []string{"release", "review", "tables", "slides", "maps", "charts"} {
		skills = append(skills, protocol.AgentSkill{ID: "user:" + name, Name: name, Description: "About " + name, Source: "user"})
	}
	r.State.Skills.Set(skills)
	r.WaitFor("id:skills-search", 5*time.Second)
	if r.Exists("id:skill-read-user:maps") {
		t.Error("a skill without instructions can be read")
	}
	r.Type("id:skills-search", "documents fill")
	r.WaitForGone("text:About maps", 5*time.Second)
	if !r.Exists("text:Reads and fills documents") {
		t.Fatal("the search lost the skill it is for")
	}
	r.Press("id:skill-read-user:pdf")
	r.WaitFor("text:Working with documents", 5*time.Second)
	r.Settle()
	r.Screenshot("skills/read")
	if r.Exists("text:/name: pdf/") {
		t.Error("the front matter shows")
	}
	r.Key("escape")
	r.WaitForGone("id:skill-dialog", 5*time.Second)
	r.Clear("id:skills-search")
	r.Type("id:skills-search", "nothing like it")
	r.WaitFor("text:No skill matches.", 5*time.Second)
}
