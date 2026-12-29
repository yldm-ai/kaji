package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func attachmentNamesOf(list []protocol.SessionAttachment) []string {
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	return names
}

// can reports whether undo has an attachment to bring back now.
func (u AttachmentUndo) can() bool { return core.Untracked(u.chat.app.Scope, u.Can) }

func TestWorkspaceFilesShareAnIdentityAcrossTheListAndPreview(t *testing.T) {
	s := newSessionSplitTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.SelectedWorkspaceID.Set("ws-1")
	file := protocol.FileEntry{Path: "docs/readme.md", Name: "readme.md"}
	preview := protocol.FileEntry{Path: "/work/docs/readme.md"}
	s.AttachWorkspaceFiles(file, preview)
	s.ActivePane.Set(PaneEditor)
	s.AttachWorkspaceFiles(file)
	got := s.PendingAttachments.GetUntracked()
	if len(got) != 1 || got[0].Path != preview.Path || got[0].Name != file.Name || s.ActivePane.GetUntracked() != PaneChat {
		t.Fatalf("expected one file and the chat pane, got %+v in %v", got, s.ActivePane.GetUntracked())
	}
	s.RemovePendingAttachment(got[0])
	s.AttachWorkspaceFiles(preview)
	s.ComposerUndo().Undo()
	if names := attachmentNamesOf(s.PendingAttachments.GetUntracked()); !slices.Equal(names, []string{file.Name}) {
		t.Fatalf("undo after reattaching left %v", names)
	}
}

func TestRemovedAttachmentsComeBackInTheirPlace(t *testing.T) {
	s := newSessionSplitTestState(t)
	file := func(name string) protocol.SessionAttachment {
		return protocol.SessionAttachment{Type: "uploaded_file", Name: name, Path: ".kaji/uploads/" + name}
	}
	a, b, c := file("a.txt"), file("b.txt"), file("c.txt")
	mention := protocol.SessionAttachment{Type: protocol.AttachmentSessionRef, Name: "Review the parser", Path: "se-review"}
	undo := s.ComposerUndo()
	holds := func(want ...string) {
		t.Helper()
		if got := attachmentNamesOf(s.PendingAttachments.GetUntracked()); !slices.Equal(got, want) {
			t.Fatalf("the message box holds %v, want %v", got, want)
		}
	}
	s.PendingAttachments.Set([]protocol.SessionAttachment{a, b, c})
	if undo.can() {
		t.Fatal("undo is offered before anything was removed")
	}
	s.RemovePendingAttachment(a)
	s.RemovePendingAttachment(c)
	holds("b.txt")

	// What was typed since goes first.
	s.UpdateComposerDraft("Read these")
	if undo.can() {
		t.Fatal("undo takes the key from the text")
	}
	undo.Undo()
	holds("b.txt")
	s.UpdateComposerDraft("")
	undo.Undo()
	holds("b.txt", "c.txt")
	undo.Undo()
	holds("a.txt", "b.txt", "c.txt")
	if undo.can() {
		t.Fatal("undo is offered with nothing left")
	}

	// Another session's box has its own, and what was attached anew does not come twice.
	s.RemovePendingAttachment(b)
	s.SelectSession("se-review")
	if undo.can() {
		t.Fatal("the attachment of another session is offered")
	}
	s.SelectSession("se-impl")
	s.PendingAttachments.Set([]protocol.SessionAttachment{a, c, b})
	undo.Undo()
	holds("a.txt", "c.txt", "b.txt")

	// A session taken out by hand counts as mentioned again.
	s.PendingAttachments.Set([]protocol.SessionAttachment{mention})
	s.RemovePendingAttachment(mention)
	undo.Undo()
	if holds("Review the parser"); s.Chat.removedSessionRefs["se-review"] {
		t.Fatal("the session is still held to be detached")
	}

	// A sent message takes what was removed from it along.
	s.RemovePendingAttachment(mention)
	undo.forget()
	if undo.can() {
		t.Fatal("an attachment of a sent message is offered")
	}
}

func TestRemovedAttachmentsComeBackBesideAndAtHome(t *testing.T) {
	s := newSessionSplitTestState(t)
	att := protocol.SessionAttachment{Type: "uploaded_file", Name: "spec.md", Path: ".kaji/uploads/spec.md"}
	s.OpenSessionSplit("se-review")
	s.SplitAttachments.Set([]protocol.SessionAttachment{att})
	s.RemoveSplitAttachment(att)
	if s.ComposerUndo().can() || !s.SplitUndo().can() {
		t.Fatal("the undo of the split composer is offered in the wrong box")
	}
	s.SplitUndo().Undo()
	if got := attachmentNamesOf(s.SplitAttachments.GetUntracked()); !slices.Equal(got, []string{"spec.md"}) {
		t.Fatalf("the split composer holds %v", got)
	}

	h := dispatchHome(t, mapBackend{})
	h.SetProject("a")
	key := homeKey("local", h.Project())
	h.addAttachment(key, att)
	h.RemoveAttachment(att)
	h.SetProject("b")
	if h.Undo().can() {
		t.Fatal("the attachment of another project is offered")
	}
	h.SetProject("a")
	h.Undo().Undo()
	if got := attachmentNamesOf(h.Attachments()); !slices.Equal(got, []string{"spec.md"}) {
		t.Fatalf("the dispatch bar holds %v", got)
	}
	h.RemoveAttachment(att)
	h.SetDraft("Start with the tests")
	if _, ok := h.takeDispatch(); !ok {
		t.Fatal("the task did not start")
	}
	if h.Undo().can() {
		t.Fatal("an attachment of a started task is offered")
	}
}
