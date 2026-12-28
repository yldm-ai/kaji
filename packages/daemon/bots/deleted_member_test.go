//go:build !js

package bots

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestADeletedBotLeavesItsGroups(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann", "Bob")
	ann, bob := bots[0], bots[1]
	g.LeadBotID = bob.ID
	if _, err := f.svc.UpsertGroup(g); err != nil {
		t.Fatal(err)
	}
	f.send(t, g.ID, "hello")
	receive(t, f.messages, "reply")
	receive(t, f.messages, "reply")
	before, _, err := f.store.GetBotGroup(g.ID)
	if err != nil || before.MemberSessions[bob.ID] == "" {
		t.Fatalf("sessions = %v, err=%v", before.MemberSessions, err)
	}

	if err := f.svc.DeleteBot(bob.ID, false); err != nil {
		t.Fatal(err)
	}
	after, _, err := f.store.GetBotGroup(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(after.MemberBotIDs, []string{ann.ID}) || after.LeadBotID != "" || after.MemberSessions[bob.ID] != "" || after.MemberSessions[ann.ID] == "" {
		t.Errorf("group after Bob was deleted = %+v", after)
	}
	if a, ok := f.sessions.Get(before.MemberSessions[bob.ID]); !ok || !a.Archived {
		t.Errorf("Bob's session stays open: %+v", a)
	}
	if brief, err := os.ReadFile(filepath.Join(after.Dir, groupMetaFileName)); err != nil || strings.Contains(string(brief), "@bob") {
		t.Errorf("the group still tells its members of Bob: %q, %v", brief, err)
	}
	after.Name = "New name"
	if saved, err := f.svc.UpsertGroup(after); err != nil || saved.Name != "New name" {
		t.Errorf("the group cannot be changed any more: %v", err)
	}
}

// Groups that lost a bot before a deleted bot left them still hold its ID.
func TestAGroupWithABotDeletedEarlierCanBeChanged(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann", "Bob")
	if err := f.store.DeleteBot(bots[1].ID); err != nil {
		t.Fatal(err)
	}
	g.Name = "New name"
	saved, err := f.svc.UpsertGroup(g)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != "New name" || !slices.Equal(saved.MemberBotIDs, []string{bots[0].ID}) {
		t.Errorf("saved = %+v", saved)
	}
	// A bot that never was a member is a mistake of the caller.
	saved.MemberBotIDs = append(saved.MemberBotIDs, "nobody")
	if _, err := f.svc.UpsertGroup(saved); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("an unknown member was accepted: %v", err)
	}
}

func TestDeletingTheLastMemberKeepsTheGroup(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann")
	if err := f.svc.DeleteBot(bots[0].ID, false); err != nil {
		t.Fatal(err)
	}
	after, ok, err := f.store.GetBotGroup(g.ID)
	if err != nil || !ok || len(after.MemberBotIDs) != 0 {
		t.Fatalf("group = %+v, %v, %v", after, ok, err)
	}
	bea, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Bea", Provider: "grouptest"})
	if err != nil {
		t.Fatal(err)
	}
	after.MemberBotIDs = []string{bea.ID}
	if _, err := f.svc.UpsertGroup(after); err != nil {
		t.Errorf("nobody can join the empty group: %v", err)
	}
}
