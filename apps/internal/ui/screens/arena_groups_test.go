package screens

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
)

func TestArenaKeepsSeparateCompetitions(t *testing.T) {
	g := ArenaGroups([]protocol.Workspace{{ID: "scratch"}, {ArenaGroupID: "b"}, {ArenaGroupID: "a"}, {ArenaGroupID: "b"}, {ArenaGroupID: "a", Archived: true}})
	if len(g) != 2 || g[0].GroupID != "b" || len(g[0].Lanes) != 2 || len(g[1].Lanes) != 1 {
		t.Fatal(g)
	}
}
