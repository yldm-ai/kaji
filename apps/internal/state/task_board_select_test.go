//go:build !js && !ios && !android

package state

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Several tasks are accepted with one text. A task that the host does not have any more stays picked with the reason, and the others are accepted all the same.
func TestPickedTasksAreChangedOneByOne(t *testing.T) {
	d, owner := startPairingDaemon(t)
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		task, err := owner.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: title, By: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = owner.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnReview, By: "test"}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	s, app := startPairingPhone(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: lossyLink(t, d, func(bool, protocol.SessionMessage) bool { return false })})
	app.WaitUntil(time.Minute, func() bool { return s.Client() != nil && s.Connected() })
	b, sel := s.TaskBoard, s.TaskBoard.Selection
	read := func() {
		app.Post(b.Refresh)
		app.Settle()
		app.WaitUntil(time.Minute, func() bool { return b.Loaded.GetUntracked() && !b.Loading.GetUntracked() && b.changing == 0 })
	}
	read()
	app.Post(func() {
		board := b.Board.GetUntracked()
		gone := board.Column(protocol.TaskColumnReview).Tasks[0]
		gone.ID, gone.Title = "tk-gone", "Gone"
		for i := range board.Columns {
			if board.Columns[i].Name == protocol.TaskColumnReview {
				board.Columns[i].Tasks = append(board.Columns[i].Tasks, gone)
			}
		}
		b.Board.Set(board)
		b.Select(true)
		b.PickAll(protocol.TaskColumnReview, true)
		b.Pick(ids[2])
		if n := len(b.PickedTasks()); n != 3 {
			t.Errorf("%d tasks are picked", n)
		}
		b.AcceptPicked()
		if sel.Busy() || sel.Failed.GetUntracked() == "" {
			t.Error("tasks were accepted without evidence")
		}
		sel.Note.Set("Signed in on Safari https://example.com/shot.png")
		b.AcceptPicked()
	})
	app.Settle()
	app.WaitUntil(time.Minute, func() bool { return !sel.Busy() })
	app.Post(func() {
		refused := sel.Refused.GetUntracked()
		if len(refused) != 1 || refused[0].Task.ID != "tk-gone" || refused[0].Why == "" || !sel.On.GetUntracked() || !b.Picked("tk-gone") || b.Picked(ids[0]) {
			t.Errorf("refused %+v, picked %v", refused, sel.ids.GetUntracked())
		}
	})
	for i, id := range ids {
		got, err := owner.GetTask(t.Context(), id)
		if err != nil || (got.Card.Column == protocol.TaskColumnDone) != (i < 2) {
			t.Fatalf("task %d is %+v, %v", i, got.Card, err)
		}
		if i == 0 && (got.Card.Evidence[0].URL != "https://example.com/shot.png" || got.Card.Evidence[0].Text != "Signed in on Safari") {
			t.Errorf("evidence %+v", got.Card.Evidence)
		}
	}

	// Only what the board shows is changed: a filter hides the others.
	read()
	app.Post(func() {
		b.Select(true)
		b.PickAll(protocol.TaskColumnReview, true)
		b.PickAll(protocol.TaskColumnDone, true)
		b.FilterSearch.Set("two")
		if got := b.PickedTasks(); len(got) != 1 || got[0].Title != "Two" || b.Count(protocol.TaskColumnReview) != 0 {
			t.Errorf("picked under a filter: %+v", got)
		}
		sel.Note.Set("Not on Chrome")
		b.RejectPicked()
	})
	app.Settle()
	app.WaitUntil(time.Minute, func() bool { return !sel.On.GetUntracked() })
	if got, err := owner.GetTask(t.Context(), ids[1]); err != nil || got.Card.Column != protocol.TaskColumnToDo || got.Acceptance.Note != "Not on Chrome" {
		t.Errorf("the rejected task is %+v, %v", got, err)
	}
	if got, err := owner.GetTask(t.Context(), ids[0]); err != nil || got.Card.Column != protocol.TaskColumnDone {
		t.Errorf("a hidden task was changed: %+v, %v", got.Card, err)
	}
}

// A board that nobody looks at is not read again at every change.
func TestTheBoardIsReadOnlyWhileItShows(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgTaskBoardReq, taskBoardOf(protocol.TaskRecord{ID: "a", Title: "Fix login", Status: protocol.TaskPlanned}))
	b := s.TaskBoard
	app.Post(b.Refresh)
	app.WaitUntil(5*time.Second, func() bool { return b.Loaded.GetUntracked() && !b.Loading.GetUntracked() })
	asked := d.times(protocol.MsgTaskBoardReq)
	app.Post(b.changed)
	app.Settle()
	settleAnswers(app)
	if n := d.times(protocol.MsgTaskBoardReq); n != asked {
		t.Errorf("a board that does not show was read %d times more", n-asked)
	}
	app.Post(func() { b.shown++; b.changed() })
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgTaskBoardReq) == asked+1 })
}

func TestTaskEvidenceFrom(t *testing.T) {
	for text, want := range map[string]protocol.TaskEvidence{
		" Works ":                  {Text: "Works"},
		"see https://a.test/1 now": {Text: "see now", URL: "https://a.test/1"},
		"https://a.test/1":         {URL: "https://a.test/1"},
	} {
		if got := taskEvidenceFrom(text); len(got) != 1 || got[0].Text != want.Text || got[0].URL != want.URL {
			t.Errorf("%q gives %+v", text, got)
		}
	}
	if got := taskEvidenceFrom(strings.Repeat(" ", 3)); got != nil {
		t.Errorf("nothing gives %+v", got)
	}
}
