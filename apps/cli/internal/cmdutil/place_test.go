package cmdutil

import (
	"strings"
	"testing"
)

func TestToPlace(t *testing.T) {
	ids := []string{"a", "b", "c"}
	for _, tc := range []struct{ id, place, want string }{
		{"c", "first", "cab"}, {"a", "last", "bca"}, {"a", "2", "bac"}, {"b", "2", "abc"}, {"b", "Last", "acb"},
		{"a", "0", ""}, {"a", "4", ""}, {"a", "top", ""}, {"x", "first", ""},
	} {
		got, err := ToPlace(ids, tc.id, tc.place)
		if (err == nil) != (tc.want != "") || strings.Join(got, "") != tc.want {
			t.Errorf("%s to %s = %q, %v", tc.id, tc.place, got, err)
		}
	}
}
