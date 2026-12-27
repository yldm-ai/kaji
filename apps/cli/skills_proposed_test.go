//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIProposedSkills(t *testing.T) {
	t.Setenv("KAJI_SESSION_ID", "")
	user := t.TempDir()
	t.Setenv("HOME", user)
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, name := range []string{"release-notes", "deploy"} {
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-" + name, Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusIdle, SkillProposal: &protocol.SkillProposal{
			ID: "skill-" + name, Name: name, Description: "How to do " + name + ".", Instructions: "Do it well.", Reason: "It comes up again.", CreatedAt: now.Add(time.Duration(i) * time.Second),
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	d := startCLIDaemonWith(t, server.Options{HomeDir: home})
	type row struct{ SessionID, Name string }
	if list := cliJSON[[]row](t, d.Addr(), "skill", "proposed"); len(list) != 2 || list[0] != (row{"se-release-notes", "release-notes"}) {
		t.Fatalf("proposed: %+v", list)
	}
	if err := runCLIError(d.Addr(), "skill", "accept", "se-release-notes"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("installed without a question: %v", err)
	}
	t.Setenv("KAJI_SESSION_ID", "se-release-notes")
	if err := runCLIError(d.Addr(), "skill", "accept", "se-release-notes", "--yes"); err == nil || !strings.Contains(err.Error(), "ask the user") {
		t.Errorf("a session accepted a skill: %v", err)
	}
	t.Setenv("KAJI_SESSION_ID", "")
	runCLICapture(t, d.Addr(), "skill", "accept", "se-release-notes", "--yes")
	b, err := os.ReadFile(filepath.Join(user, ".claude", "skills", "release-notes", "SKILL.md"))
	if err != nil || !strings.Contains(string(b), "Do it well.") {
		t.Fatalf("installed: %q, %v", b, err)
	}
	runCLICapture(t, d.Addr(), "skill", "decline", "se-deploy")
	if list := cliJSON[[]row](t, d.Addr(), "skill", "proposed"); len(list) != 0 {
		t.Errorf("still proposed: %+v", list)
	}
	if err := runCLIError(d.Addr(), "skill", "accept", "se-deploy", "--yes"); err == nil {
		t.Error("a declined skill was accepted")
	}
	if list := cliJSON[[]protocol.RepositorySkill](t, d.Addr(), "skill", "added"); len(list) != 1 || list[0].Name != "release-notes" {
		t.Errorf("added: %+v", list)
	}
}
