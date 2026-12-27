//go:build !js

package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A page travels as one message, so a turn too large for one arrives in parts, and each way through the history still meets every row once.
func TestHistoryPagesStayWithinTheirBudget(t *testing.T) {
	t.Parallel()
	mgr, st := newRewindTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Long"}})
	if err != nil {
		t.Fatal(err)
	}
	items := []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, ID: "p", TurnID: "t-1", Text: "Migrate all of it"}}
	for i := range 150 {
		items = append(items, protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: fmt.Sprint("c-", i), CallID: fmt.Sprint("c-", i), TurnID: "t-1", ToolName: "Read", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Output: strings.Repeat("a line of the file\n", 3<<10)}})
	}
	saved, err := st.AppendTimelineRows(ag.ID, ag.Epoch, items)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if _, err := st.UpsertProviderSubagentRow(ag.ID, "sub", it); err != nil {
			t.Fatal(err)
		}
	}
	var want []int64
	for _, r := range saved {
		want = append(want, r.Sequence)
	}
	page := func(req protocol.FetchTimelineRequest) protocol.FetchTimelineResponse {
		t.Helper()
		req.SessionID, req.Limit = ag.ID, 1000
		resp, err := mgr.FetchTimeline(req)
		if err != nil {
			t.Fatal(err)
		}
		checkPageSize(t, resp, len(resp.Rows))
		return resp
	}
	seqs := func(rows []protocol.TimelineRow) (out []int64) {
		for _, r := range rows {
			out = append(out, r.Sequence)
		}
		return out
	}

	// Backwards, as the app reads older history: the next page ends where the first row of this one is, as long as the daemon has older ones.
	resp := page(protocol.FetchTimelineRequest{Direction: protocol.TimelineDirectionTail, WholeTurns: true})
	got := seqs(resp.Rows)
	for resp.HasOlder {
		resp = page(protocol.FetchTimelineRequest{Direction: protocol.TimelineDirectionBefore, WholeTurns: true, Cursor: &protocol.TimelineCursor{Epoch: ag.Epoch, Seq: got[0]}})
		got = append(seqs(resp.Rows), got...)
	}
	if !slices.Equal(got, want) {
		t.Errorf("backwards: %d of %d rows", len(got), len(want))
	}

	// Forwards, as the app catches up.
	got, resp = nil, protocol.FetchTimelineResponse{HasNewer: true, EndCursor: &protocol.TimelineCursor{Epoch: ag.Epoch}}
	for resp.HasNewer {
		resp = page(protocol.FetchTimelineRequest{Direction: protocol.TimelineDirectionAfter, WholeTurns: true, Cursor: resp.EndCursor})
		got = append(got, seqs(resp.Rows)...)
	}
	if !slices.Equal(got, want) {
		t.Errorf("forwards: %d of %d rows", len(got), len(want))
	}

	// Forwards without a direction, as the command line reads a session.
	got, resp = nil, protocol.FetchTimelineResponse{HasMore: true}
	var after int64
	for resp.HasMore {
		resp = page(protocol.FetchTimelineRequest{AfterSequence: after})
		got = append(got, seqs(resp.Rows)...)
		after = got[len(got)-1]
	}
	if !slices.Equal(got, want) {
		t.Errorf("without a direction: %d of %d rows", len(got), len(want))
	}

	// The transcript of a provider's subagent.
	mgr.applyProviderSubagent(ag.ID, "demo", providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentCompleted})
	var sub []protocol.TimelineRow
	for more := true; more; {
		var after int64
		if len(sub) > 0 {
			after = sub[len(sub)-1].Sequence
		}
		resp, err := mgr.FetchProviderSubagentTimeline(protocol.ProviderSubagentTimelineRequest{ParentSessionID: ag.ID, SubagentID: "sub", AfterSequence: after, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		checkPageSize(t, resp, len(resp.Rows))
		sub, more = append(sub, resp.Rows...), resp.HasMore
	}
	if len(sub) != len(want) {
		t.Errorf("subagent: %d of %d rows", len(sub), len(want))
	}
}

func checkPageSize(t *testing.T, page any, rows int) {
	t.Helper()
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if rows == 0 || len(b) > protocol.TimelinePageBudget+4<<10 {
		t.Fatalf("a page of %d rows takes %d bytes", rows, len(b))
	}
}

// Find in a chat asks for the page that reaches back to the latest older message with its text, however far that is.
func TestHistoryPageReachesTheMessageWithAText(t *testing.T) {
	t.Parallel()
	mgr, st := newRewindTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Long"}})
	if err != nil {
		t.Fatal(err)
	}
	var items []protocol.TimelineItem
	for turn := 1; turn <= 700; turn++ {
		id := fmt.Sprint("t-", turn)
		items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "p" + id, TurnID: id, Text: fmt.Sprintf("Prompt %03d", turn)},
			protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "r" + id, TurnID: id, Text: fmt.Sprintf("The Café answer to %03d", turn)})
	}
	rows, err := st.AppendTimelineRows(ag.ID, ag.Epoch, items)
	if err != nil {
		t.Fatal(err)
	}
	first := rows[0].Sequence
	// The turn n has the rows first+2(n-1) and the one after it.
	at := func(turn int64) int64 { return first + 2*(turn-1) }
	find := func(text string, before int64) protocol.FetchTimelineResponse {
		t.Helper()
		resp, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionBefore, Cursor: &protocol.TimelineCursor{Epoch: ag.Epoch, Seq: before}, WholeTurns: true, Find: text})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, c := range []struct {
		name, text string
		before     int64
		found      int64
		from       int64
	}{
		{name: "in the turn before", text: "answer to 699", before: at(700), found: at(699) + 1, from: at(699)},
		{name: "the latest of several, in any case and without its accent", text: "THE CAFE", before: at(500), found: at(499) + 1, from: at(499)},
		{name: "many pages back", text: "prompt 300", before: at(700), found: at(300), from: at(300)},
		{name: "further than one page goes", text: "prompt 001", before: at(700), found: at(1), from: at(200)},
		{name: "a quote and a field of the search are plain text", text: `in:title "x"`, before: at(700)},
		{name: "only in newer turns", text: "prompt 600", before: at(600)},
	} {
		resp := find(c.text, c.before)
		if resp.FoundSequence != c.found || !resp.HasOlder != (c.from == first) {
			t.Errorf("%s: found %d with older %v, want %d", c.name, resp.FoundSequence, resp.HasOlder, c.found)
			continue
		}
		if c.found == 0 {
			if len(resp.Rows) != 0 {
				t.Errorf("%s: %d rows", c.name, len(resp.Rows))
			}
			continue
		}
		if len(resp.Rows) == 0 || resp.Rows[0].Sequence != c.from || resp.Rows[len(resp.Rows)-1].Sequence != c.before-1 {
			t.Errorf("%s: %d rows, want them from %d to %d", c.name, len(resp.Rows), c.from, c.before-1)
		}
	}
}
