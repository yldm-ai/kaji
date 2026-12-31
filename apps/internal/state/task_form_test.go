//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The evidence was written before the host refused the session, so the next try with another session does not add it again.
func TestEvidenceIsAddedOnceWhenTheSessionIsRefused(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	board := taskBoardOf(protocol.TaskRecord{ID: "a", Title: "Fix login", Status: protocol.TaskPlanned})
	task := board.Column(protocol.TaskColumnBacklog).Tasks[0]
	d.reply(protocol.MsgTaskUpdateReq, task)
	d.fail("there is no session se-9", protocol.MsgTaskLinkReq)
	b, f := s.TaskBoard, s.TaskBoard.Form
	b.Show(task)
	f.EvidenceText.Set("The tests pass")
	f.Session.Set("se-9")
	b.Save()
	app.WaitUntil(5*time.Second, func() bool { return f.Failed.GetUntracked() != "" && !f.Busy.GetUntracked() })
	if !f.Open.GetUntracked() || f.Session.GetUntracked() != "se-9" {
		t.Fatal("the editor does not stay with the session that was refused")
	}

	d.fail("", protocol.MsgTaskLinkReq)
	d.reply(protocol.MsgTaskLinkReq, task)
	f.Session.Set("se-1")
	b.Save()
	app.WaitUntil(5*time.Second, func() bool { return !f.Open.GetUntracked() })
	if n := d.times(protocol.MsgTaskUpdateReq); n != 1 {
		t.Errorf("the evidence was sent %d times", n)
	}
}
