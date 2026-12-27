package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *surfaceDaemon) promptsTo(session string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.prompts[session])
}

// A file read for a workspace the user has left must not open among the files of the next one, where saving it would write there.
func TestFileReadForTheWorkspaceLeftStaysClosed(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.write("/a/README.md", "about a")
	s.SelectWorkspace("a")
	release := d.hold(protocol.MsgFileReadReq)
	s.OpenFile("README.md")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgFileReadReq) == 1 })
	s.SelectWorkspace("b")
	release()
	settleAnswers(app)
	if tabs := s.OpenFiles.GetUntracked(); len(tabs) != 0 || s.ActivePane.GetUntracked() == PaneEditor {
		t.Fatalf("workspace b shows %+v in pane %q", tabs, s.ActivePane.GetUntracked())
	}
}

// What a plugin command writes goes to the session the command was given in, wherever the user is by then.
func TestPluginCommandAnswersTheSessionItWasGivenIn(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	s.Commands.Set([]protocol.SlashCommand{{Name: "/triage", Source: "plugin"}})
	release := d.hold(protocol.MsgPluginExecCommandReq)
	s.SendPrompt("/triage")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgPluginExecCommandReq) == 1 })
	s.SelectWorkspace("b")
	app.Settle()
	s.PendingAttachments.Set([]protocol.SessionAttachment{{Type: "image", Name: "b.png", Path: "b.png"}})
	app.Settle()
	release()
	app.WaitUntil(5*time.Second, func() bool {
		return len(d.promptsTo("session-a")) == 1 || d.times(protocol.MsgCreateSessionReq) > 0
	})
	if got, started := d.promptsTo("session-a"), d.times(protocol.MsgCreateSessionReq); !slices.Equal(got, []string{"written by the plugin"}) || started != 0 {
		t.Fatalf("the session got %q and %d new sessions started", got, started)
	}
	if n := len(s.PendingAttachments.GetUntracked()); n != 1 {
		t.Fatalf("the composer of b keeps %d attachments", n)
	}
}
