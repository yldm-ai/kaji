package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSearchFindsArchivedConversationsLast(t *testing.T) {
	for name, tc := range map[string]struct {
		query string
		live  int
		want  []protocol.SearchSessionsRequest
	}{
		"archived ones fill the rest":   {"login", 2, []protocol.SearchSessionsRequest{{Query: "archived:false login", Limit: 5}, {Query: "archived:true login", Limit: 3}}},
		"no room for archived ones":     {"login", 5, []protocol.SearchSessionsRequest{{Query: "archived:false login", Limit: 5}}},
		"the query says which it wants": {"login archived:any", 2, []protocol.SearchSessionsRequest{{Query: "login archived:any", Limit: 5}}},
	} {
		var asked []protocol.SearchSessionsRequest
		got, err := searchHost(tc.query, 5, func(req protocol.SearchSessionsRequest, res *protocol.SearchSessionsResponse) error {
			asked = append(asked, req)
			res.Matches = make([]protocol.ChatSearchMatch, tc.live)
			if len(asked) == 2 {
				res.Matches = make([]protocol.ChatSearchMatch, 1)
			}
			return nil
		})
		if err != nil || !slices.Equal(asked, tc.want) {
			t.Errorf("%s: asked %+v, want %+v (%v)", name, asked, tc.want, err)
		}
		for i, m := range got {
			if m.Archived != (i >= tc.live) {
				t.Errorf("%s: match %d of %d is marked archived: %v", name, i, len(got), m.Archived)
			}
		}
	}
}
