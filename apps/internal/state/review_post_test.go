package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPostedNotesGoWhereTheyWereWritten opens another workspace while the forge takes a review. The notes that became the review are deleted in the workspace they are on.
func TestPostedNotesGoWhereTheyWereWritten(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgForgePRReviewSubmitReq, map[string]any{})
	d.reply(protocol.MsgReviewNoteDeleteReq, protocol.ReviewNotesUpdate{WorkspaceID: "a", Notes: []protocol.ReviewNote{}})
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{WorkspaceID: "a", Notes: []protocol.ReviewNote{{ID: "1", File: "a.txt", Body: "why?"}}})
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{WorkspaceID: "b", Notes: []protocol.ReviewNote{{ID: "2", File: "b.txt", Body: "keep"}}})
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	release := d.hold(protocol.MsgForgePRReviewSubmitReq)
	done := false
	app.Post(func() { s.ReviewNotes.PostAsPRReview(7, func() { done = true }) })
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgForgePRReviewSubmitReq) == 1 })
	s.SelectWorkspace("b")
	waitSurface(t, app, s, surfaceOf("b"))
	release()
	app.WaitUntil(5*time.Second, func() bool { return done && d.times(protocol.MsgReviewNoteDeleteReq) == 1 })
	if got := d.lastWorkspace(protocol.MsgReviewNoteDeleteReq); got != "a" {
		t.Errorf("the notes are deleted in workspace %q", got)
	}
}
