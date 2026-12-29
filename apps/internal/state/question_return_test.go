package state

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAnAnswerComesBackWhenItsQuestionGoes(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectedWorkspaceID.Set("a")
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	q := protocol.SessionQuestionRequest{ID: "q", SessionID: "session-a", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Header: "Name", Options: []protocol.SessionQuestionOption{{Label: "main"}}},
		{Header: "Password", Secret: true},
	}}
	sequence := int64(100)
	asks := func(questions ...protocol.SessionQuestionRequest) {
		sequence++
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Status: protocol.SessionStatusRunning, Sequence: sequence, PendingQuestions: questions}})
		app.Settle()
	}
	write := func() {
		s.PickQuestionOption(q, 0, "SQLite")
		s.SetQuestionAnswer(q, 1, "the one of last week")
		s.SetQuestionAnswer(q, 2, "hunter2")
		s.SetQuestionNotes(q, "ask me before you migrate")
		s.QuestionDrafts.Set(questionDraftMap{"q": {"Name": {{Type: "uploaded_file", Name: "names.txt", Path: "names.txt"}}}})
		app.Settle()
	}
	const written = "the one of last week\n\nask me before you migrate"
	box := func() string { return s.ComposerDraft.GetUntracked() }
	clear := func() {
		s.ComposerDraft.Set("")
		s.PendingAttachments.Set(nil)
		app.Settle()
	}

	asks(q)
	write()
	if box() != "" {
		t.Fatalf("the message box holds %q while the question waits", box())
	}
	// Another host shows for a while, which says nothing about this one's questions.
	s.Sessions.Set(nil)
	app.Settle()
	asks(q)
	if box() != "" || len(s.QuestionAnswers.GetUntracked()) != 1 {
		t.Fatalf("a list without the session took the answer: %q", box())
	}
	asks()
	if atts := s.PendingAttachments.GetUntracked(); box() != written || len(atts) != 1 || atts[0].Name != "names.txt" {
		t.Fatalf("the message box holds %q with %+v", box(), atts)
	}
	if len(s.QuestionAnswers.GetUntracked()) != 0 || len(s.QuestionDrafts.GetUntracked()) != 0 {
		t.Fatal("the answer is still kept with the question as well")
	}

	// A message under way is not touched.
	s.ComposerDraft.Set("fix the tests")
	asks(q)
	write()
	asks()
	if stashed := s.Chat.stashUntracked(); box() != "fix the tests" || len(stashed) != 1 || stashed[0].Text != written {
		t.Fatalf("the message box holds %q and the stash %+v", box(), stashed)
	}
	clear()

	// What the session got does not come back, also when the question goes before the host confirms the answer.
	asks(q)
	write()
	d.reply(protocol.MsgSessionQuestionAnswerReq, struct{}{})
	release := d.hold(protocol.MsgSessionQuestionAnswerReq)
	s.SubmitQuestion(q)
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgSessionQuestionAnswerReq) == 1 })
	asks()
	release()
	app.WaitUntil(5*time.Second, func() bool { return len(s.QuestionAnswers.GetUntracked()) == 0 })
	app.Settle()
	if box() != "" || len(s.Chat.stashUntracked()) != 1 {
		t.Fatalf("a sent answer came back: %q", box())
	}

	// The turn was stopped just before the answer went.
	asks(q)
	write()
	d.fail("question is no longer pending", protocol.MsgSessionQuestionAnswerReq)
	s.SubmitQuestion(q)
	asks()
	app.WaitUntil(5*time.Second, func() bool { return box() != "" })
	if box() != written {
		t.Fatalf("the message box holds %q", box())
	}
	if n := d.times(protocol.MsgSendSessionMsgReq); n != 0 {
		t.Fatalf("%d messages went by themselves", n)
	}
	clear()

	// A plan's feedback comes back too, a mere choice and a password do not.
	plan := protocol.SessionQuestionRequest{ID: "plan", SessionID: "session-a", Kind: QuestionKindPlan}
	asks(plan)
	s.SetQuestionNotes(plan, "smaller steps")
	asks()
	if box() != "smaller steps" {
		t.Fatalf("the message box holds %q", box())
	}
	clear()

	// So do files alone.
	asks(q)
	s.addQuestionAttachment(q.ID, "Name", protocol.SessionAttachment{Type: "uploaded_file", Name: "names.txt", Path: "names.txt"})
	app.Settle()
	asks()
	if atts := s.PendingAttachments.GetUntracked(); box() != "" || len(atts) != 1 || atts[0].Name != "names.txt" {
		t.Fatalf("the message box holds %q with %+v", box(), atts)
	}
	clear()

	asks(q)
	s.PickQuestionOption(q, 0, "SQLite")
	s.SetQuestionAnswer(q, 2, "hunter2")
	asks()
	if box() != "" || strings.Contains(s.Chat.stashUntracked()[0].Text, "hunter2") {
		t.Fatalf("the message box holds %q", box())
	}
}

// A file that is still on its way when its question goes, or when the answer leaves without it, comes to the message box once it has arrived. What was sent does not.
func TestALateFileComesBackWithoutItsQuestion(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectedWorkspaceID.Set("a")
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	q := protocol.SessionQuestionRequest{ID: "q", SessionID: "session-a", Kind: "question", Questions: []protocol.SessionQuestionItem{{Header: "Name", Options: []protocol.SessionQuestionOption{{Label: "main"}}}}}
	sequence := int64(100)
	asks := func(questions ...protocol.SessionQuestionRequest) {
		sequence++
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Cwd: "/a", Status: protocol.SessionStatusRunning, Sequence: sequence, PendingQuestions: questions}})
		app.Settle()
	}
	// attach chooses a file whose upload ends when the function it returns is called.
	attach := func(name string) (arrive func()) {
		release, before := d.hold(surfaceUpload), d.times(surfaceUpload)
		s.AttachQuestionPasted(q.SessionID, q.ID, "Name", core.PasteEvent{Files: []core.PastedFile{{Name: name, MIME: "text/plain", Data: []byte("main")}}})
		app.WaitUntil(5*time.Second, func() bool { return d.times(surfaceUpload) > before })
		return release
	}
	box := func() (text string, files []string) {
		for _, a := range s.PendingAttachments.GetUntracked() {
			files = append(files, a.Name)
		}
		return s.ComposerDraft.GetUntracked(), files
	}
	clear := func() {
		s.ComposerDraft.Set("")
		s.PendingAttachments.Set(nil)
		app.Settle()
	}
	comes := func(name string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { _, files := box(); return len(files) > 0 || len(s.QuestionDrafts.GetUntracked()) > 0 })
		app.Settle()
		if text, files := box(); text != "" || !slices.Equal(files, []string{name}) || len(s.QuestionDrafts.GetUntracked()) != 0 {
			t.Fatalf("the message box holds %q with %q, the question %+v", text, files, s.QuestionDrafts.GetUntracked())
		}
		clear()
	}

	// While the question waits, the file belongs to its answer.
	asks(q)
	attach("early.txt")()
	app.WaitUntil(5*time.Second, func() bool { return len(s.QuestionAttachments(q.ID, "Name")) == 1 })
	if _, files := box(); len(files) != 0 {
		t.Fatalf("the message box holds %q while the question waits", files)
	}
	asks()
	comes("early.txt")

	asks(q)
	arrive := attach("late.txt")
	asks()
	arrive()
	comes("late.txt")

	// The answer went without the file, which comes before the host confirms the answer.
	asks(q)
	arrive = attach("slow.txt")
	s.SetQuestionAnswer(q, 0, "the one of last week")
	d.reply(protocol.MsgSessionQuestionAnswerReq, struct{}{})
	release := d.hold(protocol.MsgSessionQuestionAnswerReq)
	s.SubmitQuestion(q)
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgSessionQuestionAnswerReq) == 1 })
	arrive()
	app.WaitUntil(5*time.Second, func() bool { _, files := box(); return len(files) > 0 || len(s.QuestionDrafts.GetUntracked()) > 0 })
	asks()
	release()
	app.WaitUntil(5*time.Second, func() bool { return len(s.QuestionAnswers.GetUntracked()) == 0 })
	comes("slow.txt")
}
