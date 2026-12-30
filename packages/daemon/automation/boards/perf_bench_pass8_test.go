//go:build !js

package boards

import (
	"context"
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass8TakeIssues_100New(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		st, err := store.Open(":memory:")
		if err != nil {
			b.Fatal(err)
		}
		ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
		d := New(st, ops)
		boards, err := d.ListBoards("proj-1")
		if err != nil {
			b.Fatal(err)
		}
		board := boards[0]
		// Add a second board in the same project with 100 existing cards to mirror real multi-board projects.
		other, err := d.UpsertBoard(protocol.Board{ProjectID: "proj-1", Name: "Backlog"})
		if err != nil {
			b.Fatal(err)
		}
		for i := range 100 {
			ref := protocol.BoardCardIssueOf(*githubIssue(i+1000, fmt.Sprintf("Existing %d", i)))
			if _, err := d.saveCard(protocol.BoardCard{BoardID: other.ID, Title: fmt.Sprintf("Existing %d", i), Issue: &ref}, "proj-1"); err != nil {
				b.Fatal(err)
			}
		}
		board.Issues = &protocol.BoardIssues{}
		board, err = st.SaveBoard(board)
		if err != nil {
			b.Fatal(err)
		}
		feed := make([]git.FeedIssue, 100)
		for i := range feed {
			iss := githubIssue(i+1, fmt.Sprintf("New issue %d", i+1))
			feed[i] = git.FeedIssue{ForgeIssue: *iss}
		}
		b.StartTimer()
		if err := d.takeIssues(ctx, board, feed); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		_ = st.Close()
	}
}

func BenchmarkPass8ApplyProject_100NewItems(b *testing.B) {
	ctx := context.Background()
	opts := []git.GitHubProjectOption{
		{ID: "o1", Name: "Todo"},
		{ID: "o2", Name: "In Progress"},
		{ID: "o3", Name: "In Review"},
		{ID: "o4", Name: "Done"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		st, err := store.Open(":memory:")
		if err != nil {
			b.Fatal(err)
		}
		ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
		d := New(st, ops)
		boards, err := d.ListBoards("proj-1")
		if err != nil {
			b.Fatal(err)
		}
		board := boards[0]
		other, err := d.UpsertBoard(protocol.Board{ProjectID: "proj-1", Name: "Backlog"})
		if err != nil {
			b.Fatal(err)
		}
		for i := range 100 {
			ref := protocol.BoardCardIssueOf(*githubIssue(i+1000, fmt.Sprintf("Existing %d", i)))
			if _, err := d.saveCard(protocol.BoardCard{BoardID: other.ID, Title: fmt.Sprintf("Existing %d", i), Issue: &ref}, "proj-1"); err != nil {
				b.Fatal(err)
			}
		}
		board.Project = &protocol.BoardProject{Host: "github.com", Owner: "acme", Number: 7}
		board, err = st.SaveBoard(board)
		if err != nil {
			b.Fatal(err)
		}
		items := make([]git.GitHubProjectItem, 100)
		for i := range items {
			iss := githubIssue(i+1, fmt.Sprintf("Project item %d", i+1))
			items[i] = git.GitHubProjectItem{
				ID:     fmt.Sprintf("item-%03d", i),
				Status: "Todo",
				Title:  iss.Title,
				Issue:  iss,
			}
		}
		proj := git.GitHubProject{
			ID: "P", Title: "Roadmap", URL: "https://github.com/orgs/acme/projects/7",
			FieldID: "F", Complete: true, Options: opts, Items: items,
		}
		b.StartTimer()
		if err := d.applyProject(ctx, board, proj); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		_ = st.Close()
	}
}

func BenchmarkPass8OpenedFrom_50Opening(b *testing.B) {
	opening := make(map[string]protocol.BoardCard, 50)
	for i := range 50 {
		id := fmt.Sprintf("card-%04d", i)
		opening[id] = protocol.BoardCard{ID: id, OpeningIssue: true}
	}
	miss := git.FeedIssue{ForgeIssue: protocol.ForgeIssue{Body: "Regular issue body with no marker at all.\n\nSteps to reproduce:\n1. Run app.\n"}}
	hit := git.FeedIssue{ForgeIssue: protocol.ForgeIssue{Body: "Regular issue body.\n\n<!-- kaji:card-0042 -->"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := openedFrom(opening, miss); ok {
			b.Fatal("unexpected hit")
		}
		if c, ok := openedFrom(opening, hit); !ok || c.ID != "card-0042" {
			b.Fatalf("got (%+v, %v)", c, ok)
		}
	}
}

func TestPass8OpenedFromEdgeCases(t *testing.T) {
	opening := map[string]protocol.BoardCard{
		"card-1": {ID: "card-1"},
		"card-2": {ID: "card-2"},
	}
	cases := []struct {
		body   string
		wantID string
	}{
		{"", ""},
		{"<!-- kaji:unknown -->", ""},
		{"<!-- kaji:card-1", ""},
		{"prefix <!-- kaji:card-1 --> suffix", "card-1"},
		{"<!-- kaji:fake<!-- kaji:card-2 -->", "card-2"},
		{"<!-- kaji:other --> then <!-- kaji:card-2 -->", "card-2"},
	}
	for _, tc := range cases {
		got, ok := openedFrom(opening, git.FeedIssue{ForgeIssue: protocol.ForgeIssue{Body: tc.body}})
		if (tc.wantID != "") != ok || got.ID != tc.wantID {
			t.Errorf("openedFrom(%q) = (%q, %v), want (%q, %v)", tc.body, got.ID, ok, tc.wantID, tc.wantID != "")
		}
	}
}

func TestPass8TakeIssuesCardGenRefreshAndOrdering(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
	d := New(st, ops)
	boards, err := d.ListBoards("proj-1")
	if err != nil {
		t.Fatal(err)
	}
	board := boards[0]
	board.Issues = &protocol.BoardIssues{}
	board, err = st.SaveBoard(board)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a concurrent card added on another board mid-sync (during IssuePrompt) for issue #2.
	other, err := d.UpsertBoard(protocol.Board{ProjectID: "proj-1", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	interleaved := false
	customOps := &interleavingOps{
		recordingOps: ops,
		onPrompt: func(iss protocol.ForgeIssue) {
			if iss.Number == 2 && !interleaved {
				interleaved = true
				ref := protocol.BoardCardIssueOf(iss)
				_, _ = d.saveCard(protocol.BoardCard{BoardID: other.ID, Title: "Concurrent", Issue: &ref}, "proj-1")
			}
		},
	}
	d.ops = customOps

	feed := []git.FeedIssue{
		{ForgeIssue: *githubIssue(1, "First")},
		{ForgeIssue: *githubIssue(2, "Second")},
		{ForgeIssue: *githubIssue(3, "Third")},
	}
	if err := d.takeIssues(context.Background(), board, feed); err != nil {
		t.Fatal(err)
	}
	cards, err := st.ListBoardCards(board.ID)
	if err != nil {
		t.Fatal(err)
	}
	SortCards(cards)
	if len(cards) != 2 || cards[0].Issue.Number != 1 || cards[1].Issue.Number != 3 || !(cards[0].Order < cards[1].Order) {
		t.Fatalf("expected issues #1 and #3 in order (skipping #2 added concurrently), got %+v", cards)
	}
}

type interleavingOps struct {
	*recordingOps
	onPrompt func(protocol.ForgeIssue)
}

func (o *interleavingOps) IssuePrompt(ctx context.Context, b protocol.Board, iss protocol.ForgeIssue) string {
	if o.onPrompt != nil {
		o.onPrompt(iss)
	}
	return o.recordingOps.IssuePrompt(ctx, b, iss)
}
