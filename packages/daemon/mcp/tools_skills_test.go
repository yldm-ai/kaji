//go:build !js

package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A skill a session proposes waits on the session for the user, one at a time, and a no counts for the session and for the project.
func TestProposeSkillTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	am.SetSkillCheck(func(p protocol.SkillProposal) (protocol.SkillProposal, error) {
		if p.Name == "taken" {
			return p, errors.New("another skill of that name is installed")
		}
		return p, nil
	})
	dir := t.TempDir()
	session := func() (string, func(args map[string]any) (string, bool)) {
		a, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		cs := connect(t, srv, a.ID)
		return a.ID, func(args map[string]any) (string, bool) {
			res := callTool(t, cs, "propose_skill", args)
			return resultText(res), res.IsError
		}
	}
	skill := func(name string) map[string]any {
		return map[string]any{"name": name, "description": "Write the notes of a release.", "instructions": "Collect the merged pull requests.", "reason": "Every release needs them."}
	}
	with := func(key, value string) map[string]any {
		s := skill("release-notes")
		s[key] = value
		return s
	}
	first, propose := session()
	refused := func(name string, args map[string]any, want string) {
		t.Helper()
		if text, failed := propose(args); !failed || !strings.Contains(text, want) {
			t.Errorf("%s: failed %v, %q, want %q", name, failed, text, want)
		}
	}
	refused("no instructions", with("instructions", " "), "needs its name")
	refused("a long text", with("instructions", strings.Repeat("a", protocol.MaxSkillProposalInstructionsChars+1)), "characters")
	refused("a taken name", skill("taken"), "is installed")
	if text, failed := propose(skill("release-notes")); failed {
		t.Fatal(text)
	}
	snap, _ := am.Get(first)
	p := snap.SkillProposal
	if p == nil || p.Name != "release-notes" || p.Instructions != "Collect the merged pull requests." || p.CreatedAt.IsZero() {
		t.Fatalf("proposal = %+v", p)
	}
	refused("a second one", skill("other"), "waits for the user already")

	second, proposeToo := session()
	if text, failed := proposeToo(skill("Release-Notes")); !failed || !strings.Contains(text, "waits for the user already") {
		t.Errorf("another session proposed the same skill: %q", text)
	}
	if text, failed := proposeToo(skill("deploy")); failed {
		t.Fatal(text)
	}

	snap, err := am.ResolveSkillProposal(first, p.ID, nil)
	if err != nil || snap.SkillProposal != nil {
		t.Fatalf("declined: %+v, %v", snap.SkillProposal, err)
	}
	if _, err := am.ResolveSkillProposal(first, p.ID, func() error { return errors.New("installed after all") }); err != nil {
		t.Errorf("a second answer: %v", err)
	}
	refused("another after a no", skill("other"), "decided about this before")

	snap, _ = am.Get(second)
	id := snap.SkillProposal.ID
	if _, err := am.ResolveSkillProposal(second, id, func() error { return errors.New("the disk is full") }); err == nil {
		t.Error("a skill that was not installed is settled")
	}
	installed := 0
	if snap, err = am.ResolveSkillProposal(second, id, func() error { installed++; return nil }); err != nil || snap.SkillProposal != nil || installed != 1 {
		t.Fatalf("installed %d times: %+v, %v", installed, snap.SkillProposal, err)
	}

	if res := callTool(t, connect(t, srv, ""), "propose_skill", skill("x")); !res.IsError {
		t.Fatal("a client that is no session proposed a skill")
	}
}
