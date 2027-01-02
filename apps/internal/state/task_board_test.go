package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func taskBoardOf(records ...protocol.TaskRecord) protocol.TaskBoard {
	for i := range records {
		records[i].PutOnBoard(time.Unix(int64(i), 0))
	}
	return protocol.NewTaskBoard(records)
}

func TestTaskBoardState(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.Text{ContentFunc: func() string {
			if task, ok := s.TaskBoard.Task("a"); ok {
				return TaskAttentionLabel(cx, task) + "|" + TaskPlace(task)
			}
			return ""
		}}
	})
	b := s.TaskBoard
	running := protocol.TaskRecord{ID: "a", Title: "Fix login", Status: protocol.TaskNeedsInput, SessionID: "se-1", HostName: "studio", Provider: "codex",
		Needs: []protocol.TaskNeed{{Text: "Which key?"}}, PullRequests: []protocol.TaskPullRequest{{URL: "https://github.com/acme/app/pull/12", Number: 12}}}
	planned := protocol.TaskRecord{ID: "b", Title: "Write docs", Status: protocol.TaskPlanned}
	app.Post(func() { b.Board.Set(taskBoardOf(running, planned)); b.Loaded.Set(true) })
	app.Settle()
	app.Find("text:Needs input: Which key?|studio · codex · PR #12")
	stopped := running
	stopped.Status, stopped.Needs, stopped.Blocked = protocol.TaskArchived, nil, "no access"
	app.Post(func() { b.Board.Set(taskBoardOf(stopped, planned)) })
	app.Settle()
	app.Find("text:Left open: no access|studio · codex · PR #12")
	app.Post(func() { b.Board.Set(taskBoardOf(running, planned)) })
	app.Settle()

	app.Post(func() {
		if b.Waiting() != 1 || !b.ColumnWaits(protocol.TaskColumnDoing) || b.ColumnWaits(protocol.TaskColumnBacklog) {
			t.Errorf("waiting: %d", b.Waiting())
		}
		// A board that is shown moves at once.
		moved := movedTask(b.Board.GetUntracked(), "b", protocol.TaskColumnToDo)
		if moved.Column(protocol.TaskColumnToDo).Total != 1 || moved.Column(protocol.TaskColumnBacklog).Total != 0 || b.Count(protocol.TaskColumnBacklog) != 1 {
			t.Errorf("moved: %+v", moved)
		}
		// Only what was changed is sent, and what a session decided is not.
		task, _ := b.Task("a")
		b.Show(task)
		b.Form.Host.Set("elsewhere")
		if req, edited := b.Form.changes(); edited {
			t.Errorf("nothing was edited: %+v", req)
		}
		b.Form.Title.Set("  Fix the login ")
		b.Form.Issues.Set("https://a.test/1, https://a.test/2")
		req, edited := b.Form.changes()
		if !edited || *req.Title != "Fix the login" || len(*req.Issues) != 2 || (*req.Issues)[0] != "https://a.test/1" || req.Host != nil || req.Blocked != nil {
			t.Errorf("changes: %+v", req)
		}
		// Done without evidence opens the task and is not sent.
		b.Close()
		b.Move(task, protocol.TaskColumnDone)
		if !b.Form.Open.GetUntracked() || !b.Form.NeedsEvidence.GetUntracked() || b.Form.ID.GetUntracked() != "a" {
			t.Error("a move to Done without evidence does not ask for it")
		}
		if now, _ := b.Task("a"); now.Card.Column != protocol.TaskColumnDoing {
			t.Errorf("the task is in %s", now.Card.Column)
		}
		b.MoveCurrent(protocol.TaskColumnDone)
		if b.Form.Busy.GetUntracked() || !b.Form.NeedsEvidence.GetUntracked() {
			t.Error("accepting without evidence was sent")
		}
	})
	app.Settle()
}

// TestTaskBoardChangesInOrder sends the second of two quick changes only when the host has answered the first, even one it refused: the other way round the task would stay where the first put it.
func TestTaskBoardChangesInOrder(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.Text{}
	})
	first, answer, second := make(chan struct{}), make(chan struct{}), make(chan struct{})
	app.Post(func() {
		s.TaskBoard.change(nil, func(context.Context, *client.Client) (protocol.TaskRecord, error) {
			close(first)
			<-answer
			return protocol.TaskRecord{}, context.DeadlineExceeded
		}, func(protocol.TaskRecord, error) {})
		s.TaskBoard.change(nil, func(context.Context, *client.Client) (protocol.TaskRecord, error) {
			close(second)
			return protocol.TaskRecord{}, nil
		}, func(protocol.TaskRecord, error) {})
	})
	app.Settle()
	<-first
	select {
	case <-second:
		t.Error("the second change was sent before the first had its answer")
	case <-time.After(100 * time.Millisecond):
	}
	close(answer)
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("the second change was not sent after the first")
	}
}

func TestTaskBoardFiltersFieldsAndHelpers(t *testing.T) {
	var s *AppState
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.Text{}
	})
	b := s.TaskBoard
	past := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	future := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	rejectedAt := time.Now().UTC().Add(-time.Minute)
	oldEvAt := rejectedAt.Add(-time.Hour)

	urgent := protocol.TaskRecord{
		ID: "u", Title: "Fix crash", Status: protocol.TaskPlanned,
		Acceptance: &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "QA", At: rejectedAt, Note: "still crashes"},
		Card: &protocol.TaskCard{
			Column: protocol.TaskColumnToDo, Priority: protocol.TaskPriorityUrgent,
			Labels: []string{"bug", "ios"}, Assignee: "alice", DueAt: &past,
			FailureReason: "nil pointer",
			Evidence:      []protocol.TaskEvidence{{Text: "old run", By: "Dev", At: oldEvAt}},
		},
	}
	normal := protocol.TaskRecord{
		ID: "n", Title: "Write guide", Status: protocol.TaskPlanned,
		Card: &protocol.TaskCard{
			Column: protocol.TaskColumnBacklog, Priority: protocol.TaskPriorityLow,
			Labels: []string{"docs"}, Assignee: "bob", DueAt: &future,
		},
	}

	app.Post(func() {
		b.Board.Set(protocol.NewTaskBoard([]protocol.TaskRecord{urgent, normal}))
		b.Loaded.Set(true)

		if b.Overdue() != 1 {
			t.Errorf("overdue = %d, want 1", b.Overdue())
		}
		if len(b.AssigneeOptions()) != 2 || len(b.LabelOptions()) != 3 {
			t.Errorf("options: assignees=%+v labels=%+v", b.AssigneeOptions(), b.LabelOptions())
		}

		// Filters narrow Tasks and Count without mutating Board.
		b.FilterPriority.Set(protocol.TaskPriorityUrgent)
		if !b.HasFilters() || b.Count(protocol.TaskColumnToDo) != 1 || b.Count(protocol.TaskColumnBacklog) != 0 {
			t.Errorf("priority filter: todo=%d backlog=%d", b.Count(protocol.TaskColumnToDo), b.Count(protocol.TaskColumnBacklog))
		}
		b.FilterAssignee.Set("bob")
		if b.Count(protocol.TaskColumnToDo) != 0 {
			t.Errorf("combined filter should exclude todo")
		}
		b.ClearFilters()
		b.FilterOverdue.Set(true)
		if b.Count(protocol.TaskColumnToDo) != 1 || b.Count(protocol.TaskColumnBacklog) != 0 {
			t.Errorf("overdue filter: todo=%d backlog=%d", b.Count(protocol.TaskColumnToDo), b.Count(protocol.TaskColumnBacklog))
		}
		b.ClearFilters()

		// Helper formatting.
		if meta := TaskMetaLine(scope, urgent); meta == "" {
			t.Error("expected non-empty meta line")
		}
		if acc := TaskAcceptanceLabel(scope, urgent); acc == "" {
			t.Error("expected non-empty acceptance label")
		}
		if detail := TaskEvidenceDetail(scope, urgent, urgent.Card.Evidence[0]); detail == "" {
			t.Error("expected non-empty evidence detail")
		}

		// movedTask recomputes overdue when moving an overdue task to Done.
		doneBoard := movedTask(b.Board.GetUntracked(), "u", protocol.TaskColumnDone)
		if doneBoard.Overdue != 0 {
			t.Errorf("overdue after moving to Done = %d, want 0", doneBoard.Overdue)
		}

		// Form changes cover priority, labels, assignee, due date clear, and failure reason; invalid due is refused.
		b.Show(urgent)
		b.Form.Priority.Set(protocol.TaskPriorityHigh)
		b.Form.Assignee.Set("carol")
		b.Form.Labels.Set("bug, backend")
		b.Form.DueAt.Set("")
		b.Form.FailureReason.Set("")
		req, edited := b.Form.changes()
		if !edited || req.Priority == nil || *req.Priority != protocol.TaskPriorityHigh || req.Assignee == nil || *req.Assignee != "carol" || req.Labels == nil || len(*req.Labels) != 2 || !req.ClearDueAt || req.FailureReason == nil || *req.FailureReason != "" {
			t.Errorf("unexpected changes: %+v", req)
		}
		b.Form.DueAt.Set("not-a-date")
		b.Save()
		if b.Form.Failed.GetUntracked() == "" {
			t.Error("invalid due date was not refused on Save")
		}
		b.RejectCurrent()
		if b.Form.Failed.GetUntracked() == "" {
			t.Error("invalid due date was not refused on RejectCurrent")
		}
	})
	app.Settle()
}
