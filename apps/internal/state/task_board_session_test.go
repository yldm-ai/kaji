package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session typed into the open task is linked when the task moves on, as the rest that was typed is saved. A session that the host refuses keeps the task where it is.
func TestMovingATaskLinksTheSessionTyped(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	board := taskBoardOf(protocol.TaskRecord{ID: "a", Title: "Fix login", Status: protocol.TaskPlanned})
	task := board.Column(protocol.TaskColumnBacklog).Tasks[0]
	d.reply(protocol.MsgTaskUpdateReq, task)
	d.reply(protocol.MsgTaskLinkReq, task)
	b, f := s.TaskBoard, s.TaskBoard.Form
	b.Board.Set(board)
	app.Settle()
	open := func() {
		b.Show(task)
		f.Session.Set("se-9")
		app.Settle()
		b.MoveCurrent(protocol.TaskColumnToDo)
	}
	open()
	app.WaitUntil(5*time.Second, func() bool { return !f.Open.GetUntracked() })
	if linked, moved := d.times(protocol.MsgTaskLinkReq), d.times(protocol.MsgTaskUpdateReq); linked != 1 || moved != 1 {
		t.Fatalf("the session was linked %d times and the task moved %d times", linked, moved)
	}

	d.fail("there is no session se-9", protocol.MsgTaskLinkReq)
	open()
	app.WaitUntil(5*time.Second, func() bool { return !f.Busy.GetUntracked() })
	if !f.Open.GetUntracked() || f.Session.GetUntracked() != "se-9" || d.times(protocol.MsgTaskUpdateReq) != 1 {
		t.Errorf("open %v with session %q, moved %d times", f.Open.GetUntracked(), f.Session.GetUntracked(), d.times(protocol.MsgTaskUpdateReq))
	}
}
