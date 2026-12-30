package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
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
