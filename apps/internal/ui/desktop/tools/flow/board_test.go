package flow

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAttentionIsNotAStoredStatus(t *testing.T) {
	c := protocol.BoardCard{Status: protocol.BoardInProgress, NeedsYou: true}
	if laneOf(c, nil) != waiting {
		t.Fatal("approval buried in running tasks")
	}
	a := &protocol.SessionSnapshot{}
	if laneOf(c, a) != string(protocol.BoardInProgress) {
		t.Fatal("stale attention won over the answered session")
	}
	c.NeedsYou = false
	a.PendingPermissions = []protocol.SessionPermissionRequest{{}}
	if laneOf(c, a) != waiting {
		t.Fatal("live permission missed before board refresh")
	}
	if laneOf(c, nil) != string(protocol.BoardInProgress) {
		t.Fatal("answered task stayed in attention")
	}
	c.Status = protocol.BoardTodo
	c.Error = "could not start"
	if laneOf(c, nil) != waiting {
		t.Fatal("failed start not surfaced")
	}
	c.Status = protocol.BoardDone
	if laneOf(c, nil) != string(protocol.BoardDone) {
		t.Fatal("stale error reopened completed work")
	}
}

func TestPublicationOrderAndSearch(t *testing.T) {
	first := protocol.BoardCard{Status: protocol.BoardDone, Publication: &protocol.BoardPublication{Channel: "Weekly", PlannedAt: "2027-01-02T09:30:00+09:00"}}
	second := protocol.BoardCard{Publication: &protocol.BoardPublication{PlannedAt: "2027-01-02T01:00:00Z"}}
	draft := protocol.BoardCard{}
	published := protocol.BoardCard{Publication: &protocol.BoardPublication{LiveURL: "https://example.org/story"}}
	if agendaOrder(first, second) >= 0 || agendaOrder(second, draft) >= 0 || agendaOrder(draft, published) >= 0 {
		t.Fatal("timeline must compare instants and separate results from tasks")
	}
	if !matches(first, "weekly") || !matches(published, "story") || matches(draft, "weekly") {
		t.Fatal("search missed publication metadata")
	}
}
