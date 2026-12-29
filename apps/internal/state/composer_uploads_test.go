package state

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// countToasts counts what s tells the user from now on.
func countToasts(s *AppState) func() int {
	s.Toasts.Limit = 1
	s.Toasts.Show(ui.ToastContent{Title: "before", Duration: -1})
	return s.Toasts.Waiting
}

func (d *promptDaemon) sentNothing(t *testing.T) {
	t.Helper()
	select {
	case sm := <-d.requests:
		t.Fatalf("sent %s", sm.Type)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSendWaitsForThePhotoBeingUploaded(t *testing.T) {
	disk := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(disk, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, attach := range map[string]func(*AppState){
		"photo": func(s *AppState) { s.AttachBytes("photo.png", "image/png", []byte("png")) },
		"file":  func(s *AppState) { s.AttachLocalFile(disk) },
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
			attach(s)
			if up := s.Chat.Uploads(); len(up) != 1 || up[0].Name != "photo.png" {
				t.Fatalf("on its way: %+v", up)
			}
			s.ComposerDraft.Set("fix this layout")
			s.SendPrompt("fix this layout")
			if m, ok := s.Chat.HeldInSession("se-1"); !ok || m.Line() != "fix this layout" || m.Files != 1 {
				t.Fatalf("the message that waits: %+v, %v", m, ok)
			}
			if got := s.ComposerDraft.GetUntracked(); got != "" || len(s.Chat.Uploads()) != 0 {
				t.Fatalf("the composer still holds %q", got)
			}
			// Another message does not overtake it, and pressing Send again does not send it twice.
			toasts := countToasts(s)
			s.ComposerDraft.Set("and the footer")
			s.SendPrompt("and the footer")
			s.SendRawPrompt("Continue")
			d.sentNothing(t)
			if toasts() != 2 || s.ComposerDraft.GetUntracked() != "and the footer" {
				t.Fatal("nothing says what the next message waits for")
			}

			// It goes to where it was written, whatever is on screen by then.
			s.SelectedSessionID.Set("se-2")
			d.upload(t, "")
			var req protocol.SendSessionMessageRequest
			q.drainUntil(t, "the message", func() bool { _, waits := s.Chat.held.GetUntracked()[s.Chat.SessionDraftKey("se-1")]; return !waits })
			d.next(t, &req)
			if req.SessionID != "se-1" || req.Text != "fix this layout" || len(req.Attachments) != 1 || req.Attachments[0].Name != "photo.png" {
				t.Fatalf("sent %+v", req)
			}
			d.sentNothing(t)
			if len(s.PendingAttachments.GetUntracked()) != 0 || s.ComposerDraft.GetUntracked() != "" {
				t.Fatal("the other session's composer got the photo")
			}
			s.SelectedSessionID.Set("se-1")
			if got := s.ComposerDraft.GetUntracked(); got != "and the footer" {
				t.Fatalf("what was written meanwhile became %q", got)
			}
		})
	}
}

// A message comes back when one of its files fails or the user takes it back, and is not sent then.
func TestAMessageThatWaitsForItsFilesComesBack(t *testing.T) {
	text := func(s *AppState) string { return s.ComposerDraft.GetUntracked() }
	start := func(t *testing.T) (*AppState, *promptDaemon, *postQueue, func(string), func(string)) {
		s, d, q := newPromptTestState(t)
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
		a, b := d.attachHeld(t, s, "a.txt"), d.attachHeld(t, s, "b.txt")
		s.ComposerDraft.Set("read these")
		s.SendPrompt("read these")
		s.ComposerDraft.Set("then stop")
		return s, d, q, a, b
	}
	t.Run("a file fails", func(t *testing.T) {
		s, d, q, a, b := start(t)
		a("")
		q.drainUntil(t, "the first file", func() bool { m, _ := s.Chat.HeldInSession("se-1"); return m.Files == 1 && len(m.Attachments) == 1 })
		b("disk full")
		q.drainUntil(t, "the message", func() bool { return text(s) != "then stop" })
		if up := s.Chat.Uploads(); text(s) != "read these\n\nthen stop" || len(s.PendingAttachments.GetUntracked()) != 1 || len(up) != 1 || up[0].Error == "" {
			t.Fatalf("the composer holds %q, %+v and %+v", text(s), s.PendingAttachments.GetUntracked(), up)
		}
		d.sentNothing(t)
		// Send waits for the file to be sent again or removed.
		if !s.Chat.SendBlocked("se-1") {
			t.Fatal("the message can go without its file")
		}
		s.Chat.CancelUpload(s.Chat.Uploads()[0].ID)
		s.SendPrompt(text(s))
		var req protocol.SendSessionMessageRequest
		d.next(t, &req)
		if len(req.Attachments) != 1 || req.Attachments[0].Name != "a.txt" {
			t.Fatalf("sent %+v", req)
		}
	})
	t.Run("taken back", func(t *testing.T) {
		s, d, q, a, b := start(t)
		b("")
		s.Chat.TakeBackHeldInSession("se-1")
		if text(s) != "read these\n\nthen stop" || len(s.Chat.Uploads()) != 2 {
			t.Fatalf("the composer holds %q with %+v", text(s), s.Chat.Uploads())
		}
		a("")
		q.drainUntil(t, "the files", func() bool { return len(s.PendingAttachments.GetUntracked()) == 2 })
		d.sentNothing(t)
	})
	t.Run("the app ends", func(t *testing.T) {
		s, _, q, _, _ := start(t)
		q.drainUntil(t, "the drafts to be stored", func() bool { return len(s.Chat.store.GetUntracked()) == 2 })
		s.Chat = newChatUXState(s.Scope, s)
		if got := s.Chat.Draft(s.Chat.SessionDraftKey("se-1")).Text; got != "read these\n\nthen stop" {
			t.Fatalf("the composer holds %q", got)
		}
	})
}

func TestAFirstPhotoStaysInTheDraftUntilSend(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.SelectedWorkspaceID.Set("ws-1")
	s.SelectedSessionID.Set("")
	s.AttachBytes("photo.jpg", "image/jpeg", []byte("photo"))
	d.upload(t, "")
	q.drainUntil(t, "the photo in the draft", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	d.sentNothing(t)
	s.RemovePendingAttachment(s.PendingAttachments.GetUntracked()[0])
	q.drain()
	if len(s.PendingAttachments.GetUntracked()) != 0 || len(s.Chat.Uploads()) != 0 {
		t.Fatal("the photo is still in the draft after removal")
	}
	d.sentNothing(t)
}

// A new conversation starts as the composer was set up when its message was written, once its file is there.
func TestAFirstMessageWaitsForItsFile(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.SelectedWorkspaceID.Set("ws-1")
	s.SelectedSessionID.Set("")
	s.ComposerProvider.Set("claude")
	s.ComposerModel.Set("opus")
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	s.SendPrompt("fix this layout")
	s.ComposerModel.Set("haiku")
	s.SelectedSessionID.Set("se-2")
	d.sentNothing(t)
	d.upload(t, "")
	q.drainUntil(t, "the message", func() bool { return len(s.Chat.held.GetUntracked()) == 0 })
	var req protocol.CreateSessionRequest
	if sm := d.next(t, &req); sm.Type != protocol.MsgCreateSessionReq || req.WorkspaceID != "ws-1" || req.Config.Model != "opus" || req.Prompt != "fix this layout" || len(req.Attachments) != 1 {
		t.Fatalf("asked %s for %+v", sm.Type, req)
	}
}

// A message for later waits for its file as one sent now does.
func TestSendLaterWaitsForItsUpload(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	s.ComposerDraft.Set("fix this layout")
	s.SendLater("se-1", time.Now().Add(time.Hour))
	d.sentNothing(t)
	if got := s.ComposerDraft.GetUntracked(); got != "fix this layout" {
		t.Fatalf("the draft became %q", got)
	}
	if toasts() != 1 {
		t.Fatal("nothing says what the message waits for")
	}
	d.upload(t, "")
	q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
}

func TestSplitSendWaitsForItsUpload(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1"}, {ID: "se-2", WorkspaceID: "ws-1", Cwd: "/work"}})
	s.SplitSessionID.Set("se-2")
	s.SplitPane.Set(PaneSessionChat)
	disk := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(disk, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.AttachSplitFile(disk)
	if len(s.Chat.Uploads()) != 0 || len(s.Chat.SessionUploads("se-2")) != 1 {
		t.Fatal("the upload belongs to the split composer")
	}
	s.SendSplitPrompt("read this")
	d.sentNothing(t)
	if _, ok := s.Chat.HeldInSession("se-2"); !ok {
		t.Fatal("the message does not wait for its file")
	}
	d.upload(t, "")
	q.drainUntil(t, "the file", func() bool { return len(s.Chat.held.GetUntracked()) == 0 })
	var req protocol.SendSessionMessageRequest
	d.next(t, &req)
	if req.SessionID != "se-2" || req.Text != "read this" || len(req.Attachments) != 1 {
		t.Fatalf("sent %+v", req)
	}
}

func TestAFailedUploadHoldsTheMessageUntilItIsSentAgainOrRemoved(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	failed := func() bool { up := s.Chat.Uploads(); return len(up) == 1 && up[0].Error != "" }
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	d.upload(t, "disk full")
	q.drainUntil(t, "the failure", failed)
	if toasts() != 1 {
		t.Fatal("nothing says that the photo did not arrive")
	}
	s.ComposerDraft.Set("fix this layout")
	s.SendPrompt("fix this layout")
	d.sentNothing(t)
	if toasts() != 2 || s.ComposerDraft.GetUntracked() != "fix this layout" {
		t.Fatal("nothing says that the message waits for the photo")
	}

	id := s.Chat.Uploads()[0].ID
	s.Chat.RetryUpload(id)
	if up := s.Chat.Uploads(); len(up) != 1 || up[0].ID != id || up[0].Error != "" {
		t.Fatalf("after trying again: %+v", up)
	}
	// Pressed twice, it goes out once.
	s.Chat.RetryUpload(id)
	d.upload(t, "still full")
	q.drainUntil(t, "the second failure", failed)
	s.Chat.RetryUpload(id)
	d.upload(t, "")
	q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	if n := len(s.Chat.Uploads()); n != 0 {
		t.Fatalf("%d uploads are left", n)
	}
}

func TestAnUploadTakenBackDoesNotCome(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	d.upload(t, "disk full")
	q.drainUntil(t, "the failure", func() bool { return toasts() == 1 })
	s.Chat.CancelUpload(s.Chat.Uploads()[0].ID)

	// One taken back does not come after all.
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	s.Chat.CancelUpload(s.Chat.Uploads()[0].ID)
	d.upload(t, "")
	s.SendPrompt("go on")
	var req protocol.SendSessionMessageRequest
	d.next(t, &req)
	time.Sleep(50 * time.Millisecond)
	q.drain()
	if len(req.Attachments) != 0 || len(s.PendingAttachments.GetUntracked()) != 0 || toasts() != 1 {
		t.Fatalf("sent %+v, attached %+v, %d notices", req, s.PendingAttachments.GetUntracked(), toasts())
	}
}

func TestAPhotoTakenOfflineIsNotDroppedInSilence(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	if toasts() != 1 {
		t.Fatal("the photo is gone and nothing says so")
	}
	if up := s.Chat.Uploads(); len(up) != 1 || up[0].Error == "" {
		t.Fatalf("the photo does not wait to be sent again: %+v", up)
	}
}

func TestStashWaitsForTheUpload(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.ComposerDraft.Set("fix this layout")
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	if s.Chat.StashComposer() || s.ComposerDraft.GetUntracked() != "fix this layout" {
		t.Fatal("the prompt went into the stash without its photo")
	}
	d.upload(t, "")
	q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	if !s.Chat.StashComposer() {
		t.Fatal("the prompt cannot be stashed once the photo is there")
	}
	if e := s.Chat.stashUntracked(); len(e) != 1 || len(e[0].Attachments) != 1 {
		t.Fatalf("stashed %+v", e)
	}
}

// attachHeld attaches a file and returns its upload, which answer ends.
func (d *promptDaemon) attachHeld(t *testing.T, s *AppState, name string) (answer func(refusal string)) {
	t.Helper()
	s.AttachBytes(name, "text/plain", []byte(name))
	select {
	case id := <-d.uploads:
		return func(refusal string) {
			d.uploads <- id
			d.upload(t, refusal)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s was not uploaded", name)
		return nil
	}
}

func TestAttachmentsKeepTheOrderTheyWereAttachedIn(t *testing.T) {
	for name, first := range map[string]struct {
		end  func(s *AppState, answer func(string))
		want []string
	}{
		"arrives later": {func(_ *AppState, answer func(string)) { answer("") }, []string{"a.txt", "b.txt", "c.txt"}},
		"fails":         {func(_ *AppState, answer func(string)) { answer("disk full") }, []string{"b.txt", "c.txt"}},
		"is taken back": {func(s *AppState, _ func(string)) { s.Chat.CancelUpload(s.Chat.Uploads()[0].ID) }, []string{"b.txt", "c.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
			a, b, c := d.attachHeld(t, s, "a.txt"), d.attachHeld(t, s, "b.txt"), d.attachHeld(t, s, "c.txt")
			c("")
			b("")
			q.drainUntil(t, "the two later files", func() bool {
				up := s.Chat.Uploads()
				return len(up) == 3 && up[1].arrived != nil && up[2].arrived != nil
			})
			if n := len(s.PendingAttachments.GetUntracked()); n != 0 {
				t.Fatalf("%d files passed the one before them", n)
			}
			first.end(s, a)
			var got []string
			q.drainUntil(t, "the files", func() bool {
				got = nil
				for _, att := range s.PendingAttachments.GetUntracked() {
					got = append(got, att.Name)
				}
				return len(got) == len(first.want)
			})
			if !slices.Equal(got, first.want) {
				t.Fatalf("attached %v, want %v", got, first.want)
			}
		})
	}
}
