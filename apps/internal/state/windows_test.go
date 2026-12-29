package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every window keeps its own drafts of the composers it shows, and writing them leaves those of the other windows.
func TestWindowsKeepEachOthersDrafts(t *testing.T) {
	store, q := core.NewStore(mapBackend{}), &postQueue{}
	one, two := newComposerTestWindow(store, q.post), newComposerTestWindow(store, q.post)
	stored := core.NewPersisted(newRootOver(store, q), "kaji.composerDrafts", map[string]ComposerDraftEntry{}, core.PersistOptions{})
	text := func(id string) string { return stored.GetUntracked()["local/session:"+id].Text }
	one.SelectedSessionID.Set("se-1")
	two.SelectedSessionID.Set("se-2")
	one.ComposerDraft.Set("written in the first window")
	q.drainUntil(t, "the first draft is stored", func() bool { return text("se-1") != "" })
	two.ComposerDraft.Set("written in the second window")
	q.drainUntil(t, "the second draft is stored", func() bool { return text("se-2") != "" })
	if got := text("se-1"); got != "written in the first window" {
		t.Fatalf("the first window's draft is stored as %q", got)
	}
	two.SelectedSessionID.Set("se-1")
	if got := two.ComposerDraft.GetUntracked(); got != "written in the first window" {
		t.Fatalf("the second window opens the session with the draft %q", got)
	}
	if len(two.Chat.unsaved) != 0 {
		t.Fatalf("the second window writes the drafts of %v, which it only shows", two.Chat.unsaved)
	}

	// A message sent from one window does not come back as a draft in the other.
	two.SelectedSessionID.Set("se-2")
	one.ComposerDraft.Set("")
	q.drainUntil(t, "the sent draft is gone", func() bool { return text("se-1") == "" })
	two.ComposerDraft.Set("written on")
	q.drainUntil(t, "the second draft is stored again", func() bool { return text("se-2") == "written on" })
	two.SelectedSessionID.Set("se-1")
	if got := two.ComposerDraft.GetUntracked(); got != "" || text("se-1") != "" {
		t.Fatalf("the sent message is a draft again: %q, stored %q", got, text("se-1"))
	}
}

// A field keeps what is written under its key and shows the text of another key when that changes, also in the next run of the app.
func TestKeepDraft(t *testing.T) {
	store, q := core.NewStore(mapBackend{}), &postQueue{}
	field := func() (s *AppState, key, text *core.Signal[string]) {
		s = newComposerTestWindow(store, q.post)
		key, text = core.NewSignal(s.Scope, ""), core.NewSignal(s.Scope, "")
		s.Chat.KeepDraft(s.Scope, key.Get, text)
		return s, key, text
	}
	s, key, text := field()
	text.Set("for nobody")
	key.Set("bot:luna")
	if got := text.GetUntracked(); got != "" {
		t.Fatalf("Luna's field starts with %q", got)
	}
	text.Set("water the plants")
	key.Set("bot:otto")
	if got := text.GetUntracked(); got != "" {
		t.Fatalf("Otto's field shows %q", got)
	}
	q.drainUntil(t, "the text is stored", func() bool { return !s.Chat.persistPending })

	s, key, text = field()
	key.Set("bot:luna")
	if got := text.GetUntracked(); got != "water the plants" {
		t.Fatalf("the next run shows %q", got)
	}
	text.Set("")
	q.drainUntil(t, "the sent text is gone", func() bool { return !s.Chat.persistPending })
	_, key, text = field()
	key.Set("bot:luna")
	if got := text.GetUntracked(); got != "" {
		t.Fatalf("a sent text is back: %q", got)
	}
}

func TestWindowsKeepEachOthersReadMarks(t *testing.T) {
	store, q := core.NewStore(mapBackend{}), &postQueue{}
	one, two := newComposerTestWindow(store, q.post), newComposerTestWindow(store, q.post)
	stored := core.NewPersisted(newRootOver(store, q), "kaji.readMarks", map[string]int64{}, core.PersistOptions{})
	mark := func(id string) int64 { return stored.GetUntracked()["local/session:"+id] }
	one.Chat.Read.Set("se-1", 40)
	q.drainUntil(t, "the first mark is stored", func() bool { return mark("se-1") == 40 })
	two.Chat.Read.Set("se-2", 7)
	q.drainUntil(t, "the second mark is stored", func() bool { return mark("se-2") == 7 })
	if got := mark("se-1"); got != 40 {
		t.Fatalf("the first window's mark is stored as %d", got)
	}
	if got := two.Chat.Read.At("se-1"); got != 40 {
		t.Fatalf("the second window takes the session as read as far as %d", got)
	}
}

func newRootOver(store *core.Store, q *postQueue) *core.Scope {
	return core.NewRoot(core.RootOptions{Storage: store, Post: q.post})
}

// Opening a session reads it, also while the one opened before it is still being marked as read.
func TestSessionsOpenedInQuickSuccessionAreAllRead(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	unread := func(id, workspace string) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: workspace, Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}
	}
	s.Sessions.Set([]protocol.SessionSnapshot{unread("session-a", "a"), unread("session-b", "b")})
	s.ConnStatus.Set("connected")
	app.Settle()
	release := d.hold(protocol.MsgClearSessionAttentionReq)
	defer release()
	s.SelectWorkspace("a")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgClearSessionAttentionReq) == 1 })
	s.SelectWorkspace("b")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgClearSessionAttentionReq) == 2 })
}

// A session the daemon did not archive keeps what was written in its composer, and how far it was read.
func TestSessionThatStaysKeepsItsDraft(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	s.ComposerDraft.Set("not sent yet")
	s.Chat.Read.Set("session-a", 12)
	app.Settle()
	d.fail("the disk is full", protocol.MsgArchiveSessionReq)
	s.ArchiveSession("session-a")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgArchiveSessionReq) == 1 })
	settleAnswers(app)
	if draft, read := s.Chat.Draft(s.Chat.SessionDraftKey("session-a")).Text, s.Chat.Read.At("session-a"); draft != "not sent yet" || read != 12 {
		t.Fatalf("the session keeps the draft %q and is read as far as %d", draft, read)
	}
}

// Undo brings an archived session back as it was, with what was written in its composer, which goes only once the toast has closed.
func TestUndoBringsAnArchivedSessionBack(t *testing.T) {
	for _, undo := range []bool{true, false} {
		app, s, d := startSurfaceApp(t)
		s.SelectWorkspace("a")
		app.Settle()
		s.ComposerDraft.Set("not sent yet")
		s.Chat.Read.Set("session-a", 12)
		app.Settle()
		s.ArchiveSession("session-a")
		app.WaitUntil(5*time.Second, func() bool { return s.Shell.undo != nil })
		if !s.sessionArchived(t, "session-a") || s.SelectedSessionID.GetUntracked() != "" {
			t.Fatalf("archived %v with session %q open", s.sessionArchived(t, "session-a"), s.SelectedSessionID.GetUntracked())
		}
		want, read := "", int64(0)
		if undo {
			app.WaitFor("id:toast-1-action", 5*time.Second)
			app.Press("id:toast-1-action")
			app.WaitUntil(5*time.Second, func() bool { return !s.sessionArchived(t, "session-a") })
			want, read = "not sent yet", 12
		}
		app.Advance(undoWindow + time.Second)
		settleAnswers(app)
		if s.Shell.undo != nil {
			t.Fatal("Undo is still offered after its toast has closed")
		}
		if got := s.Chat.Draft(s.Chat.SessionDraftKey("session-a")).Text; got != want || s.Chat.Read.At("session-a") != read {
			t.Fatalf("undo %v: the draft is %q and read as far as %d, want %q and %d", undo, got, s.Chat.Read.At("session-a"), want, read)
		}
		if undo && (s.SelectedSessionID.GetUntracked() != "session-a" || s.ComposerDraft.GetUntracked() != want) {
			t.Fatalf("session %q shows with the draft %q", s.SelectedSessionID.GetUntracked(), s.ComposerDraft.GetUntracked())
		}
		if n := d.times(protocol.MsgArchiveSessionReq); undo && n != 2 || !undo && n != 1 {
			t.Fatalf("undo %v: %d requests to the daemon", undo, n)
		}
	}
}

func (s *AppState) sessionArchived(t *testing.T, id string) bool {
	t.Helper()
	i := slices.IndexFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == id })
	if i < 0 {
		t.Fatalf("session %s is gone from the list", id)
	}
	return s.Sessions.GetUntracked()[i].Archived
}
