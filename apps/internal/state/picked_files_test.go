//go:build !js

package state

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// browserFile is a file as the browser hands it over: without a path, to be read where it is.
func browserFile(name, text string) core.File {
	return core.File{Name: name, MIME: "text/plain", Size: int64(len(text)), Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }}
}

// TestAnAnswerTakesAFileWithoutAPath picks a file of the browser for the answer to a question.
func TestAnAnswerTakesAFileWithoutAPath(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	q := protocol.SessionQuestionRequest{ID: "q", SessionID: "session-a", Kind: "question", Questions: []protocol.SessionQuestionItem{{Header: "Name"}}}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Cwd: "/a", Status: protocol.SessionStatusRunning, Sequence: 100, PendingQuestions: []protocol.SessionQuestionRequest{q}}})
	app.Settle()
	app.Post(func() {
		s.AttachQuestionFiles(q.SessionID, q.ID, "Name", []core.File{browserFile("names.txt", "main")})
	})
	app.WaitUntil(5*time.Second, func() bool { return len(s.QuestionAttachments(q.ID, "Name")) == 1 })
	if got := s.QuestionAttachments(q.ID, "Name")[0]; got.Name != "names.txt" || got.MimeType != "text/plain" {
		t.Errorf("the answer has %+v", got)
	}
}
