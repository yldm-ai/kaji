package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBoardsColumnCardsParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	cards := []protocol.BoardCard{
		{ID: "c-todo-2", BoardID: "b1", Title: "Todo 2", Status: protocol.BoardTodo, Order: 20},
		{ID: "c-todo-1b", BoardID: "b1", Title: "Todo 1b", Status: protocol.BoardTodo, Order: 10, SessionID: "se-prebound"},
		{ID: "c-todo-1a", BoardID: "b1", Title: "Todo 1a", Status: protocol.BoardTodo, Order: 10},
		{ID: "c-todo-started", BoardID: "b1", Title: "Todo started", Status: protocol.BoardTodo, Order: 5, StartedAt: &now, SessionID: "se-1"},
		{ID: "c-prog", BoardID: "b1", Title: "In progress", Status: protocol.BoardInProgress, Order: 1},
		{ID: "c-rev", BoardID: "b1", Title: "Review", Status: protocol.BoardInReview, Order: 1},
		{ID: "c-done", BoardID: "b1", Title: "Done", Status: protocol.BoardDone, Order: 1},
	}
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", ProjectID: "p1", Title: "Main"}})
	s.SelectedWorkspaceID.Set("ws-1")
	s.Boards.byProject.Set(map[string][]protocol.Board{"p1": {{ID: "b1", ProjectID: "p1", Name: "Main"}}})
	s.Boards.byBoard.Set(map[string][]protocol.BoardCard{"b1": cards})
	s.Boards.ProjectID.Set("p1")
	s.Boards.BoardID.Set("b1")

	ids := func(list []protocol.BoardCard) []string {
		out := make([]string, len(list))
		for i := range list {
			out[i] = list[i].ID
		}
		return out
	}

	if got, want := ids(s.Boards.ColumnCards(protocol.BoardTodo)), []string{"c-todo-2", "c-todo-1b", "c-todo-1a", "c-todo-started"}; !slices.Equal(got, want) {
		t.Fatalf("ColumnCards(todo) = %v, want %v", got, want)
	}
	if got, want := ids(s.Boards.ColumnCards(protocol.BoardInProgress)), []string{"c-prog"}; !slices.Equal(got, want) {
		t.Fatalf("ColumnCards(in_progress) = %v, want %v", got, want)
	}
	if got, want := ids(s.Boards.ColumnCards(protocol.BoardInReview)), []string{"c-rev"}; !slices.Equal(got, want) {
		t.Fatalf("ColumnCards(in_review) = %v, want %v", got, want)
	}
	if got, want := ids(s.Boards.ColumnCards(protocol.BoardDone)), []string{"c-done"}; !slices.Equal(got, want) {
		t.Fatalf("ColumnCards(done) = %v, want %v", got, want)
	}

	// TodoCardsForComposer excludes cards where Started() (StartedAt != nil), while keeping unstarted cards even if SessionID is set.
	if got, want := ids(s.Boards.TodoCardsForComposer()), []string{"c-todo-2", "c-todo-1b", "c-todo-1a"}; !slices.Equal(got, want) {
		t.Fatalf("TodoCardsForComposer = %v, want %v", got, want)
	}

	// Mutation invalidates memoized columnCards.
	updated := slices.Clone(cards)
	updated[0].Status = protocol.BoardDone
	s.Boards.byBoard.Set(map[string][]protocol.BoardCard{"b1": updated})
	if got, want := ids(s.Boards.ColumnCards(protocol.BoardDone)), []string{"c-todo-2", "c-done"}; !slices.Equal(got, want) {
		t.Fatalf("ColumnCards(done) after update = %v, want %v", got, want)
	}
	if got, want := ids(s.Boards.TodoCardsForComposer()), []string{"c-todo-1b", "c-todo-1a"}; !slices.Equal(got, want) {
		t.Fatalf("TodoCardsForComposer after update = %v, want %v", got, want)
	}
}
