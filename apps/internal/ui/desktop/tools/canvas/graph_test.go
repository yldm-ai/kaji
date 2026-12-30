package canvas

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
)

func TestGraphChangesAreLocal(t *testing.T) {
	base := graph{Zoom: 1}.place("one", point{30, 42}).place("two", point{52, 70})
	linked := base.connect(edge{"one", "two"}).connect(edge{"one", "two"}).connect(edge{"two", "two"}).connect(edge{"absent", "two"})
	if len(linked.Links) != 1 || len(base.Links) != 0 {
		t.Fatal("inconsistent links")
	}
	visible := map[string]protocol.SessionSnapshot{"one": {ID: "one"}}
	if len(linked.visibleLinks(visible)) != 0 {
		t.Fatal("link to an archived chat")
	}
	visible["two"] = protocol.SessionSnapshot{ID: "two"}
	if len(linked.visibleLinks(visible)) != 1 {
		t.Fatal("restoring the session lost its link")
	}
	next := linked.remove("one")
	if len(next.Links) != 0 || len(next.Nodes) != 1 || len(linked.Nodes) != 2 || len(linked.Links) != 1 {
		t.Fatal("removal changed existing graph or left a dangling edge")
	}
	next.Zoom = 1.5
	next.Offset = point{-60, 90}
	if next.location("two") != (point{18, 195}) {
		t.Fatal("wrong pan or zoom")
	}
}
