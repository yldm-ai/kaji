//go:build !js

package bots

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestALeadHasToBeInTheGroup(t *testing.T) {
	s, _ := newTestBotsService(t)
	id := map[string]string{}
	for _, name := range []string{"Ann", "Bob", "Cleo"} {
		b, err := s.CreateBot(protocol.BotCreateRequest{Name: name, Handle: strings.ToLower(name)})
		if err != nil {
			t.Fatal(err)
		}
		id[name] = b.ID
	}
	team := protocol.BotGroup{Name: "Team", MemberBotIDs: []string{"ann", "bob"}}
	for lead, want := range map[string]string{"cleo": "not one of its members", "bbo": "not found"} {
		g := team
		g.LeadBotID = lead
		if _, err := s.UpsertGroup(g); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a group led by %q was made, or refused with %v", lead, err)
		}
	}
	if list, err := s.ListGroups(); err != nil || len(list) != 0 {
		t.Fatalf("a refused group was kept: %v, %v", list, err)
	}

	team.LeadBotID = "bob"
	g, err := s.UpsertGroup(team)
	if err != nil || g.LeadBotID != id["Bob"] {
		t.Fatalf("lead = %q, %v", g.LeadBotID, err)
	}
	g.MemberBotIDs = []string{id["Ann"], id["Cleo"]}
	if g, err = s.UpsertGroup(g); err != nil || g.LeadBotID != "" {
		t.Errorf("after the lead left, the group is led by %q, %v", g.LeadBotID, err)
	}
}
