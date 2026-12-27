//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A skill that a session proposed is installed as the user leaves it, and not before; one whose name is taken by then stays with the session.
func TestSkillProposalIsInstalledWhenTheUserAgrees(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	propose := func(name string) (string, protocol.SkillProposal) {
		t.Helper()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.sessions.ProposeSkill(ag.ID, protocol.SkillProposal{Name: name, Description: "Write the notes\nof a release.", Instructions: "Collect the merged pull requests.\u200b", Reason: "Every release needs them."})
		if err != nil {
			t.Fatal(err)
		}
		return ag.ID, p
	}
	file := func(name string) string { return filepath.Join(user, ".claude", "skills", name, "SKILL.md") }

	session, p := propose("release-notes")
	if p.Description != "Write the notes of a release." || strings.Contains(p.Instructions, "\u200b") {
		t.Fatalf("the user would not see all of %+v", p)
	}
	if _, err := os.Stat(file("release-notes")); err == nil {
		t.Fatal("the skill is installed before the user agreed")
	}
	if err := os.MkdirAll(filepath.Dir(file("release-notes")), 0o755); err != nil {
		t.Fatal(err)
	}
	install := protocol.SessionSkillProposalResolveRequest{SessionID: session, ProposalID: p.ID, Install: true, Name: "release-notes", Description: "Mine.", Instructions: "As I wrote it."}
	if _, err := cl.ResolveSkillProposal(ctx, install); err == nil || !strings.Contains(err.Error(), "installed") {
		t.Fatalf("a skill took the name of another: %v", err)
	}
	if got, err := cl.GetSession(ctx, session); err != nil || got.SkillProposal == nil {
		t.Fatalf("a refused skill is off its session: %v", err)
	}
	install.Name = "our-notes"
	got, err := cl.ResolveSkillProposal(ctx, install)
	if err != nil || got.SkillProposal != nil {
		t.Fatalf("installed: %+v, %v", got.SkillProposal, err)
	}
	b, err := os.ReadFile(file("our-notes"))
	if err != nil || !strings.Contains(string(b), "description: Mine.") || !strings.Contains(string(b), "As I wrote it.") {
		t.Fatalf("installed %q, %v", b, err)
	}

	session, p = propose("deploy")
	if got, err := cl.ResolveSkillProposal(ctx, protocol.SessionSkillProposalResolveRequest{SessionID: session, ProposalID: p.ID}); err != nil || got.SkillProposal != nil {
		t.Fatalf("declined: %+v, %v", got.SkillProposal, err)
	}
	if _, err := os.Stat(file("deploy")); err == nil {
		t.Fatal("a declined skill is installed")
	}
}
