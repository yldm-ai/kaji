package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMergeOrder(t *testing.T) {
	for _, tc := range []struct{ kept, given, want string }{
		{"", "b a c", "b a c"},
		{"a b c", "c a b", "c a b"},
		// x belongs to a repository the list did not show, and c is new.
		{"a x b", "c a b", "c x a b"},
		{"a b c", "c b", "a c b"},
		{"a b", "", "a b"},
		{"", "a a b a", "a b"},
	} {
		if got := strings.Join(MergeOrder(strings.Fields(tc.kept), strings.Fields(tc.given)), " "); got != tc.want {
			t.Errorf("%q with %q = %q, want %q", tc.kept, tc.given, got, tc.want)
		}
	}
	if got := MergeOrder(nil, []string{" ", "a", " a "}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("blank entries = %q", got)
	}
}

func TestMoveInOrder(t *testing.T) {
	ids := []string{"a", "b", "c"}
	for _, tc := range []struct{ id, to, want string }{{"a", "c", "bca"}, {"c", "a", "cab"}, {"b", "c", "acb"}, {"b", "b", ""}, {"gone", "b", ""}, {"b", "gone", ""}} {
		got, ok := MoveInOrder(ids, tc.id, tc.to)
		if ok != (tc.want != "") || strings.Join(got, "") != tc.want {
			t.Errorf("%s to %s = %q %v", tc.id, tc.to, got, ok)
		}
	}
	if strings.Join(ids, "") != "abc" {
		t.Fatal("changed the list it was given")
	}
}

func TestSortBots(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ids := func(bots []Bot) string {
		SortBots(bots)
		var out []string
		for _, b := range bots {
			out = append(out, b.ID)
		}
		return strings.Join(out, " ")
	}
	if got := ids([]Bot{{ID: "late", CreatedAt: at.Add(2)}, {ID: "main", IsPrimary: true, CreatedAt: at.Add(3)}, {ID: "early", CreatedAt: at}}); got != "main early late" {
		t.Errorf("without an order: %s", got)
	}
	// The order by hand also holds for the main bot, and a bot made later comes last.
	if got := ids([]Bot{{ID: "new", CreatedAt: at.Add(9)}, {ID: "main", IsPrimary: true, Order: 2, CreatedAt: at}, {ID: "top", Order: 1, CreatedAt: at.Add(5)}}); got != "top main new" {
		t.Errorf("by hand: %s", got)
	}
}
