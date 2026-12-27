//go:build !js

package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Without a connection the pages that wait for a board or a profile are told, or their buttons stay busy.
func TestBoardsAndProfilesAnswerWithoutAConnection(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.mu.Lock()
	cl := s.client
	s.client = nil
	s.mu.Unlock()
	t.Cleanup(func() { _ = cl.Close() })
	issue, profile := false, false
	s.Boards.OpenIssue("c1", func() { issue = true })
	s.SaveSessionProfile(protocol.SessionProfile{Name: "Writer"}, func(err error) { profile = err != nil })
	app.Settle()
	if !issue {
		t.Error("opening an issue never ends")
	}
	if !profile {
		t.Error("saving a profile never ends")
	}
}
