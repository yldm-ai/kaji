package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMarkedPictureReplacesTheOriginal(t *testing.T) {
	log := protocol.SessionAttachment{Type: "uploaded_file", Name: "a.log", Path: "up/a.log"}
	shot := protocol.SessionAttachment{Type: "image", Name: "b.png", Path: "up/b.png", MimeType: "image/png"}
	marked := protocol.SessionAttachment{Type: "image", Name: "b-marked.png", Path: "up/1-b-marked.png", MimeType: "image/png"}
	s := newComposerTestState(mapBackend{})
	s.Markup = core.NewSignal[*PictureMarkup](s.Scope, nil)
	key := s.Chat.ActiveDraftKey()

	s.ComposerDraft.Set("Fix this\n")
	s.PendingAttachments.Set([]protocol.SessionAttachment{shot, log})
	s.markUp(key, "/w", shot)
	s.Markup.GetUntracked().put(marked, "b-marked.png:\n1. Too dark")
	if got := s.PendingAttachments.GetUntracked(); len(got) != 2 || got[0] != marked || got[1] != log {
		t.Fatalf("attachments %+v", got)
	}
	if got, want := s.ComposerDraft.GetUntracked(), "Fix this\n\nb-marked.png:\n1. Too dark"; got != want {
		t.Fatalf("draft %q, want %q", got, want)
	}

	// A picture of a sent message is not in the composer, so its copy joins what waits there, and a copy without notes leaves the text alone.
	s.PendingAttachments.Set([]protocol.SessionAttachment{log})
	s.ComposerDraft.Set("As typed \n")
	s.markUp(key, "/w", shot)
	s.Markup.GetUntracked().put(marked, "")
	if got := s.PendingAttachments.GetUntracked(); len(got) != 2 || got[0] != log || got[1] != marked {
		t.Fatalf("attachments %+v", got)
	}
	if got := s.ComposerDraft.GetUntracked(); got != "As typed \n" {
		t.Fatalf("draft %q", got)
	}
}

func TestMarkedFoundPictureJoinsTheMessage(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Markup = core.NewSignal[*PictureMarkup](s.Scope, nil)
	s.MarkUpFoundPicture("plan.png", "image/png", []byte("png"))
	if s.Markup.GetUntracked() != nil {
		t.Fatal("a picture is marked where no composer can take it")
	}
	s.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/w"}})
	s.SelectedWorkspaceID.Set("w")
	s.ActivePane = core.NewSignal(s.Scope, PaneChat)
	s.ComposerDraft.Set("Look")
	s.MarkUpFoundPicture("plan.png", "image/png", []byte("png"))
	m := s.Markup.GetUntracked()
	if m == nil {
		t.Fatal("not opened")
	}
	marked := protocol.SessionAttachment{Type: "image", Name: "plan-marked.png", MimeType: "image/png"}
	m.put(marked, "plan-marked.png:\n1. Too dark")
	if got := s.PendingAttachments.GetUntracked(); len(got) != 1 || got[0] != marked {
		t.Fatalf("attachments %+v", got)
	}
	if got, want := s.ComposerDraft.GetUntracked(), "Look\n\nplan-marked.png:\n1. Too dark"; got != want {
		t.Fatalf("draft %q, want %q", got, want)
	}
}
