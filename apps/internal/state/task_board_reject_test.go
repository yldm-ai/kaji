//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sending a task back writes what was typed first. When only the sending back fails, the evidence is with the host already, and the next try must not add it again.
func TestEvidenceIsAddedOnceWhenSendingBackFails(t *testing.T) {
	d, owner := startPairingDaemon(t)
	task, err := owner.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Ship it", By: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if task, err = owner.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnReview, By: "test"}); err != nil {
		t.Fatal(err)
	}
	s, app := startPairingPhone(t)
	link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
		if !up || sm.Type != protocol.MsgTaskAcceptReq {
			return false
		}
		// The connection ends before the host has the request.
		go s.Client().Close()
		return true
	})
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: link})
	b := s.TaskBoard
	app.WaitUntil(time.Minute, func() bool { return s.Client() != nil && s.Connected() })
	app.Post(func() {
		b.Show(task)
		b.Form.EvidenceText.Set("The build is green")
		b.Form.RejectNote.Set("Not on the phone")
		b.RejectCurrent()
	})
	app.Settle()
	app.WaitUntil(time.Minute, func() bool { return b.Form.Failed.GetUntracked() != "" })
	got, err := owner.GetTask(t.Context(), task.ID)
	if err != nil || len(got.Card.Evidence) != 1 || got.Acceptance != nil {
		t.Fatalf("the host has %+v, %v", got.Card, err)
	}
	app.Post(func() {
		if req, edited := b.Form.changes(); edited {
			t.Errorf("the next try would write %+v again", req)
		}
		if note := b.Form.RejectNote.GetUntracked(); note != "Not on the phone" {
			t.Errorf("the note is %q", note)
		}
	})
	app.Settle()
}
