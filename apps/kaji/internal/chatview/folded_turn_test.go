package chatview

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// What went wrong or was refused in the middle of a turn stays on the screen once the turn folds, also when the turn still ended with a reply.
func TestAFoldedTurnKeepsWhatWentWrong(t *testing.T) {
	bash := func(seq int64) protocol.TimelineRow {
		return tool(seq, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted)
	}
	review := func(r protocol.AutoReview) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &r}
	}
	for _, tc := range []struct {
		name  string
		item  protocol.TimelineItem
		stays bool
	}{
		{"error", protocol.TimelineItem{Type: protocol.TimelineError, Text: "The model is overloaded."}, true},
		{"prompt a plugin held back", protocol.TimelineItem{Type: protocol.TimelinePromptCanceled, PluginID: "guard"}, true},
		{"card of a plugin", protocol.TimelineItem{Type: protocol.TimelinePlugin, PluginID: "guard", Text: "Two licenses need a look."}, true},
		{"notice", protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "warning", Text: "An MCP server is missing."}, true},
		{"retry", protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "warning", Retry: &protocol.TurnRetry{}}, false},
		{"refused by auto mode", review(protocol.AutoReview{Decision: protocol.AutoReviewBlock}), true},
		{"auto mode cannot review", review(protocol.AutoReview{Decision: protocol.AutoReviewAsk, Notice: true}), true},
		{"let through by auto mode", review(protocol.AutoReview{Decision: protocol.AutoReviewAllow}), false},
		{"checks given up", protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "checks_given_up", ToolStatus: protocol.ToolCallCompleted}, true},
	} {
		rows := []protocol.TimelineRow{user(1, "fix it"), bash(2), {Sequence: 3, Item: tc.item}, bash(4), reply(5, "Done.")}
		want := []string{"r:1", "t:1", "r:5"}
		if tc.stays {
			want = []string{"r:1", "t:1", "r:3", "r:5"}
		}
		if got := keys(project(rows, DisplayCollapseTurns, false, nil, nil, nil)); !slices.Equal(got, want) {
			t.Errorf("%s: keys = %v, want %v", tc.name, got, want)
		}
		// The second turn makes the projection go through the rows it keeps from before.
		Project(rows, DisplayCollapseTurns, false, nil)
		rows = append(rows, user(6, "thanks"), reply(7, "You are welcome."))
		if got := keys(Project(rows, DisplayCollapseTurns, false, nil)); !slices.Equal(got, append(want, "r:6", "r:7")) {
			t.Errorf("%s, with the next turn: keys = %v, want %v and the next turn", tc.name, got, want)
		}
	}
}

// Calls on both sides of the note that Kaji stopped reporting failed checks are two groups, so that the note never disappears in one.
func TestTheNoteOfGivenUpChecksIsInNoToolGroup(t *testing.T) {
	rows := []protocol.TimelineRow{user(1, "fix it")}
	for seq := int64(2); seq <= 6; seq++ {
		name := "Bash"
		if seq == 4 {
			name = "checks_given_up"
		}
		rows = append(rows, tool(seq, name, protocol.ToolDetailShell, "", protocol.ToolCallCompleted))
	}
	if got, want := keys(Project(rows, DisplayCollapseToolCalls, true, nil)), []string{"r:1", "g:2", "r:4", "g:5"}; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

// The note that Kaji stopped reporting failed checks is not a tool call: it does not count toward a folded turn's summary and does not fold a turn that had no other work.
func TestGivenUpChecksIsNotCountedAsFoldedWork(t *testing.T) {
	bash := func(seq int64) protocol.TimelineRow {
		return tool(seq, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted)
	}
	givenUp := protocol.TimelineRow{
		Sequence: 3,
		Item:     protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "checks_given_up", ToolStatus: protocol.ToolCallCompleted},
	}

	withWork := []protocol.TimelineRow{user(1, "fix it"), bash(2), givenUp, bash(4), reply(5, "Done.")}
	out := Project(withWork, DisplayCollapseTurns, false, nil)
	if got, want := keys(out), []string{"r:1", "t:1", "r:3", "r:5"}; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	if want := (Summary{Commands: 2}); out[1].Summary != want {
		t.Fatalf("summary = %+v, want %+v", out[1].Summary, want)
	}

	onlyNotice := []protocol.TimelineRow{user(1, "fix it"), {Sequence: 2, Item: givenUp.Item}, reply(3, "Done.")}
	if got, want := keys(Project(onlyNotice, DisplayCollapseTurns, false, nil)), []string{"r:1", "r:2", "r:3"}; !slices.Equal(got, want) {
		t.Fatalf("only checks_given_up: keys = %v, want %v", got, want)
	}
}

// In a cached timeline, changing an auto-review row from allowed to refused or a notice invalidates the cache so the row stays visible in its folded turn.
func TestCachedProjectionTracksAutoReviewChanges(t *testing.T) {
	bash := func(seq int64) protocol.TimelineRow {
		return tool(seq, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted)
	}
	var rows []protocol.TimelineRow
	seq := int64(1)
	for range 25 {
		rows = append(rows, user(seq, "hi"), bash(seq+1), reply(seq+2, "ok"))
		seq += 3
	}
	reviewSeq := seq + 2
	rows = append(rows,
		user(seq, "run"),
		bash(seq+1),
		protocol.TimelineRow{Sequence: reviewSeq, Item: protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: protocol.AutoReviewAllow}}},
		bash(seq+3),
		reply(seq+4, "done"),
	)
	hasRow := func(entries []Entry, key string) bool {
		for _, e := range entries {
			if e.Key == key {
				return true
			}
		}
		return false
	}
	if hasRow(Project(rows, DisplayCollapseTurns, false, nil), rowKey(reviewSeq)) {
		t.Fatal("allowed auto-review row should fold away")
	}
	rows[len(rows)-3].Item.AutoReview = &protocol.AutoReview{Decision: protocol.AutoReviewBlock}
	if !hasRow(Project(rows, DisplayCollapseTurns, false, nil), rowKey(reviewSeq)) {
		t.Fatal("refused auto-review row disappeared in cached projection")
	}
	rows[len(rows)-3].Item.AutoReview = &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Notice: true}
	if !hasRow(Project(rows, DisplayCollapseTurns, false, nil), rowKey(reviewSeq)) {
		t.Fatal("auto-review notice row disappeared in cached projection")
	}
}
