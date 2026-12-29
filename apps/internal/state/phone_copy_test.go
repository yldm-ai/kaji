//go:build !js && !ios && !android

package state

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// keptFiles are the files under dir with what they hold.
func keptFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		// A write may replace a file between the listing and the reading.
		if data, err := os.ReadFile(p); err == nil {
			files[p] = string(data)
		}
	}
	return files
}

// told sends text to session id and waits until the agent is done with it.
func told(t *testing.T, cl *client.Client, id, text string) {
	t.Helper()
	if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(t.Context(), id, 20000); err != nil {
		t.Fatal(err)
	}
}

func shows(s *AppState, sessionID, text string) bool {
	return slices.ContainsFunc(s.TimelineSignal(sessionID).GetUntracked(), func(r protocol.TimelineRow) bool { return strings.Contains(r.Item.Text, text) })
}

// readOnce has a phone that keeps in dir read session ag of host and leaves the screen, and returns the phone once both are kept.
func readOnce(t *testing.T, dir string, host HostEntry, ag, text string) (*AppState, *nsgotest.App) {
	t.Helper()
	s, app := startKeepingPhone(t, dir, host.ID, host)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && slices.ContainsFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == ag })
	})
	app.Post(func() { s.OpenSession(ag) })
	app.WaitUntil(20*time.Second, func() bool { return shows(s, ag, text) })
	app.FastForward(copiedDelay + time.Second)
	app.WaitUntil(20*time.Second, func() bool {
		for _, data := range keptFiles(t, dir) {
			if strings.Contains(data, `"rows"`) && strings.Contains(data, text) {
				return true
			}
		}
		return false
	})
	return s, app
}

// A phone that starts while its computer is away shows the list and the conversation as they were, says from when they are, and turns to what the computer sends once it is back.
func TestPhoneShowsWhatItKept(t *testing.T) {
	d, owner := startPairingDaemon(t)
	ws, ag := startTalk(t, owner)
	told(t, owner, ag, "Rename the parser")
	address := strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws")
	far := startSwitchedHost(t)
	far.target.Store(&address)
	host, dir := HostEntry{ID: "far", Name: "Studio", URL: "ws://" + far.addr + "/ws"}, t.TempDir()
	first, _ := readOnce(t, dir, host, ag, "Rename the parser")
	if core.Untracked(first.Scope, first.PhoneCopy.ListAt) != (time.Time{}) || core.Untracked(first.Scope, func() time.Time { return first.PhoneCopy.ChatAt(ag) }) != (time.Time{}) {
		t.Fatal("what the computer sent counts as a copy")
	}

	far.target.Store(nil)
	s, app := startKeepingPhone(t, dir, "far", host)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "error" || s.ConnStatus.GetUntracked() == "disconnected"
	})
	if len(s.Sessions.GetUntracked()) != 1 || len(s.Workspaces.GetUntracked()) != 1 || s.Workspaces.GetUntracked()[0].ID != ws {
		t.Fatalf("listed: %d sessions, %+v", len(s.Sessions.GetUntracked()), s.Workspaces.GetUntracked())
	}
	app.Post(func() { s.OpenSession(ag) })
	app.WaitUntil(10*time.Second, func() bool { return shows(s, ag, "Rename the parser") })
	if core.Untracked(s.Scope, s.PhoneCopy.ListAt).IsZero() || core.Untracked(s.Scope, func() time.Time { return s.PhoneCopy.ChatAt(ag) }).IsZero() {
		t.Fatal("the copy does not say from when it is")
	}
	// Leaving the screen without having heard from the computer keeps the copy as it is.
	if core.Untracked(s.Scope, func() bool { return s.PhoneCopy.OlderAway(ag) }) {
		t.Fatal("a whole conversation counts as one without its first messages")
	}
	before := keptFiles(t, dir)
	app.Post(s.PhoneCopy.write)
	app.Settle()
	if after := keptFiles(t, dir); !maps.Equal(before, after) {
		t.Fatal("a computer that sent nothing changed what was kept of it")
	}

	told(t, owner, ag, "And its tests")
	far.target.Store(&address)
	go s.ConnectHost(host)
	app.WaitUntil(20*time.Second, func() bool {
		return shows(s, ag, "And its tests") && core.Untracked(s.Scope, func() bool { return s.PhoneCopy.ListAt().IsZero() && s.PhoneCopy.ChatAt(ag).IsZero() })
	})
	seen := map[int64]bool{}
	for _, r := range s.TimelineSignal(ag).GetUntracked() {
		if seen[r.Sequence] {
			t.Fatalf("row %d shows twice", r.Sequence)
		}
		seen[r.Sequence] = true
	}
}

// A copy that begins after the first messages of its conversation says so, until the computer sends them.
func TestACopyWithoutTheFirstMessagesSaysSo(t *testing.T) {
	d, owner := startPairingDaemon(t)
	_, ag := startTalk(t, owner)
	// The two do not fit a copy together.
	long := strings.Repeat("Rename it. ", copiedChatBytes*2/3/len("Rename it. "))
	told(t, owner, ag, long)
	told(t, owner, ag, long)
	told(t, owner, ag, "Rename the parser")
	address := strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws")
	far := startSwitchedHost(t)
	far.target.Store(&address)
	host, dir := HostEntry{ID: "far", Name: "Studio", URL: "ws://" + far.addr + "/ws"}, t.TempDir()
	olderAway := func(s *AppState) bool {
		return core.Untracked(s.Scope, func() bool { return s.PhoneCopy.OlderAway(ag) })
	}
	if first, _ := readOnce(t, dir, host, ag, "Rename the parser"); olderAway(first) {
		t.Fatal("what the computer sent counts as a copy")
	}

	far.target.Store(nil)
	s, app := startKeepingPhone(t, dir, "far", host)
	app.Post(func() { s.OpenSession(ag) })
	app.WaitUntil(20*time.Second, func() bool { return shows(s, ag, "Rename the parser") })
	if !olderAway(s) {
		t.Fatal("nothing says that older messages are missing")
	}
	far.target.Store(&address)
	go s.ConnectHost(host)
	app.WaitUntil(20*time.Second, func() bool { return !olderAway(s) })
}

// What was kept goes at once when the user turns it off, removes the computer or the computer takes the pairing back, also from the screen.
func TestPhoneForgetsWhatItKept(t *testing.T) {
	gone := func(t *testing.T, dir string, s *AppState, app *nsgotest.App) {
		t.Helper()
		app.WaitUntil(20*time.Second, func() bool { return len(keptFiles(t, dir)) == 0 })
		app.FastForward(2 * copiedDelay)
		app.Settle()
		if files := keptFiles(t, dir); len(files) != 0 {
			t.Fatalf("%d files came back", len(files))
		}
	}
	setup := func(t *testing.T) (dir, ag string, host HostEntry) {
		d, owner := startPairingDaemon(t)
		_, ag = startTalk(t, owner)
		told(t, owner, ag, "Rename the parser")
		return t.TempDir(), ag, HostEntry{ID: "far", Name: "Studio", URL: d.WSURL()}
	}
	t.Run("turned off", func(t *testing.T) {
		dir, ag, host := setup(t)
		s, app := readOnce(t, dir, host, ag, "Rename the parser")
		app.Post(func() {
			if err := s.PhoneCopy.SetOn(false); err != nil {
				t.Error(err)
			}
			if files := keptFiles(t, dir); len(files) != 0 {
				t.Errorf("%d files are left", len(files))
			}
		})
		gone(t, dir, s, app)
		if len(s.Sessions.GetUntracked()) == 0 || !shows(s, ag, "Rename the parser") {
			t.Fatal("what the computer sent went from the screen")
		}
	})
	t.Run("turned off while the copy shows", func(t *testing.T) {
		dir, ag, host := setup(t)
		readOnce(t, dir, host, ag, "Rename the parser")
		addr, _, _ := deafHost(t, "127.0.0.1:0")
		host.URL = "ws://" + addr + "/ws"
		s, app := startKeepingPhone(t, dir, "far", host)
		app.Post(func() { s.OpenSession(ag) })
		app.WaitUntil(10*time.Second, func() bool { return shows(s, ag, "Rename the parser") })
		app.Post(func() { _ = s.PhoneCopy.SetOn(false) })
		gone(t, dir, s, app)
		if len(s.Sessions.GetUntracked()) != 0 || len(s.Workspaces.GetUntracked()) != 0 || shows(s, ag, "Rename the parser") {
			t.Fatal("the copy is still on screen")
		}
	})
	t.Run("computer removed", func(t *testing.T) {
		dir, ag, host := setup(t)
		s, app := readOnce(t, dir, host, ag, "Rename the parser")
		app.Post(func() { s.RemoveHost("far") })
		gone(t, dir, s, app)
	})
	t.Run("removed by an earlier version", func(t *testing.T) {
		dir, ag, host := setup(t)
		readOnce(t, dir, host, ag, "Rename the parser")
		s, app := startKeepingPhone(t, dir, "")
		gone(t, dir, s, app)
	})
	t.Run("pairing revoked", func(t *testing.T) {
		d, owner := startPairingDaemon(t)
		_, ag := startTalk(t, owner)
		told(t, owner, ag, "Rename the parser")
		dir := t.TempDir()
		s, app := startKeepingPhone(t, dir, "")
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		app.Post(func() {
			if err := s.AddHostFromPairing(inv.Link, "Studio"); err != nil {
				t.Error(err)
			}
		})
		app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && len(s.Sessions.GetUntracked()) == 1 })
		app.FastForward(copiedDelay + time.Second)
		app.WaitUntil(20*time.Second, func() bool { return len(keptFiles(t, dir)) > 0 })
		if err := owner.RevokePrincipal(t.Context(), s.ServerInfo.GetUntracked().Access.PrincipalID); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(30*time.Second, func() bool {
			app.Advance(time.Second)
			return len(keptFiles(t, dir)) == 0
		})
		gone(t, dir, s, app)
	})
}

// A phone that starts with the switch off deletes what an earlier run may have left behind.
func TestPhoneStartsWithoutKeeping(t *testing.T) {
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	dir := t.TempDir()
	left := filepath.Join(dir, "far", "list.json")
	if err := os.MkdirAll(filepath.Dir(left), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(left, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, app := startKeepingPhoneWith(t, dir, "far", []HostEntry{{ID: "far", Name: "Studio", URL: "ws://" + addr + "/ws"}}, map[string]any{"kaji.keepConversations": false})
	app.WaitUntil(10*time.Second, func() bool { return len(keptFiles(t, dir)) == 0 })

	// The computers may change while the files are still being deleted, which goes on beside the interface.
	k := s.PhoneCopy
	k.mu.Lock()
	app.Post(func() { k.start(s.Scope) })
	k.mu.Unlock()
	for i := range 50 {
		app.Post(func() { s.Hosts.Set([]HostEntry{{ID: "far", Name: strconv.Itoa(i)}}) })
	}
	app.WaitUntil(10*time.Second, func() bool { return k.epoch("far") == 2 })
}

// What the phone kept of a conversation says nothing about a notification that came after: that one stays until its computer tells that the conversation waits for nothing.
func TestNotificationsOutliveTheCopy(t *testing.T) {
	d, owner := startPairingDaemon(t)
	_, ag := startTalk(t, owner)
	told(t, owner, ag, "Rename the parser")
	address := strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws")
	far := startSwitchedHost(t)
	far.target.Store(&address)
	host, dir := HostEntry{ID: "far", Name: "Studio", URL: "ws://" + far.addr + "/ws"}, t.TempDir()
	first, app := readOnce(t, dir, host, ag, "Rename the parser")
	if _, err := owner.ClearSessionAttention(t.Context(), ag); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return !first.Sessions.GetUntracked()[0].AttentionRequired })
	app.Post(first.PhoneCopy.write)
	app.WaitUntil(10*time.Second, func() bool {
		l, ok := first.PhoneCopy.readList("far")
		return ok && len(l.Sessions) == 1 && !l.Sessions[0].AttentionRequired
	})

	far.target.Store(nil)
	id := protocol.SessionNotificationID(ag)
	s, app := startKeepingPhoneWith(t, dir, "far", []HostEntry{host}, nil, func(a *nsgotest.App) {
		a.NotificationPermission = core.NotificationsGranted
		a.Notifications = []core.Notification{{ID: id, Title: "Rename the parser"}}
	})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "error" || s.ConnStatus.GetUntracked() == "disconnected"
	})
	if len(s.Sessions.GetUntracked()) != 1 {
		t.Fatalf("%d conversations show", len(s.Sessions.GetUntracked()))
	}
	if !slices.Contains(noticeIDs(app.Notifications), id) {
		t.Fatal("the copy withdrew a notification that came after it")
	}
	far.target.Store(&address)
	go s.ConnectHost(host)
	app.WaitUntil(20*time.Second, func() bool { return !slices.Contains(noticeIDs(app.Notifications), id) })
}

// A conversation taken out of the archive is kept again, though nothing was said in it since.
func TestAnUnarchivedConversationIsKeptAgain(t *testing.T) {
	d, owner := startPairingDaemon(t)
	_, ag := startTalk(t, owner)
	told(t, owner, ag, "Rename the parser")
	dir := t.TempDir()
	s, app := readOnce(t, dir, HostEntry{ID: "far", Name: "Studio", URL: d.WSURL()}, ag, "Rename the parser")
	for _, archived := range []bool{true, false} {
		if _, err := owner.ArchiveSession(t.Context(), ag, archived); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(10*time.Second, func() bool {
			return slices.ContainsFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == ag && !a.Archived }) != archived
		})
		app.Post(s.PhoneCopy.write)
		app.WaitUntil(10*time.Second, func() bool {
			_, kept := s.PhoneCopy.readChat("far", ag)
			return kept != archived
		})
	}
}

// Of a conversation the phone keeps the finished messages alone, without what goes with them and without keys.
func TestOnlyMessagesAreKept(t *testing.T) {
	key := "ghp_" + strings.Repeat("a1B2c3D4e5", 4)[:36]
	row := func(seq int64, item protocol.TimelineItem) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "se-1", Epoch: 2, Sequence: seq, Item: item}
	}
	question := row(1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "m1", Text: "Use " + key})
	question.Item.Attachments = []protocol.SessionAttachment{{Name: "secret-plan.png"}}
	streaming := row(4, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "half a sen", Streaming: true})
	retired := row(5, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "taken back"})
	retired.Retired = true
	var c copiedChat
	for _, r := range []protocol.TimelineRow{question, row(2, protocol.TimelineItem{Type: protocol.TimelineToolCall, Text: "cat .env"}), row(3, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Done."}), streaming, retired} {
		if kept, ok := keepRow(r); ok {
			c.Rows = append(c.Rows, kept)
		}
	}
	list := copiedList{Sessions: []protocol.SessionSnapshot{keepSession(&protocol.SessionSnapshot{
		ID: "se-1", Status: protocol.SessionStatusRunning, AttentionRequired: true, LastUserText: "Use " + key,
		PendingPermissions: []protocol.SessionPermissionRequest{{ID: "pe-1"}}, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "qu-1"}},
	})}}
	if a := list.Sessions[0]; a.Status != protocol.SessionStatusIdle || !a.AttentionRequired || len(a.PendingPermissions)+len(a.PendingQuestions) != 0 {
		t.Fatalf("kept session: %+v", a)
	}

	k := &PhoneCopyState{dir: t.TempDir(), epochs: map[string]int{}}
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{"chat": c, "list": list} {
		path := filepath.Join(k.dir, name)
		k.put(path, v)
		data, err := os.ReadFile(path)
		if err != nil || !json.Valid(data) {
			t.Fatalf("%s: %v, %s", name, err, data)
		}
		for _, no := range []string{key, "secret-plan", ".env", "half a sen", "taken back", "pe-1", "qu-1"} {
			if strings.Contains(string(data), no) {
				t.Errorf("%s holds %q: %s", name, no, data)
			}
		}
	}
	if len(c.Rows) != 2 || c.Rows[1].Item.Text != "Done." || c.Rows[1].Sequence != 3 {
		t.Fatalf("kept rows: %+v", c.Rows)
	}
}

// The files stay within their limits, the ones written longest ago going first, and a write that began before the computer was forgotten brings nothing back.
func TestPhoneCopyLimits(t *testing.T) {
	k := &PhoneCopyState{dir: t.TempDir(), epochs: map[string]int{}}
	w := copiedWrite{list: copiedList{Version: copiedVersion, Host: "far"}}
	for i := range copiedChats + 3 {
		id := string(rune('a'+i/26)) + string(rune('a'+i%26))
		w.list.Sessions = append(w.list.Sessions, protocol.SessionSnapshot{ID: id})
		w.chats = append(w.chats, copiedChat{Version: copiedVersion, Host: "far", Session: id, Rows: []protocol.TimelineRow{{Sequence: 1}}})
	}
	k.store(w)
	oldest := filepath.Join(k.hostDir("far"), copiedName("aa")+".json")
	if err := os.Chtimes(oldest, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	k.trim()
	if files := keptFiles(t, k.dir); len(files) != copiedChats+1 {
		t.Fatalf("%d files", len(files))
	}
	if _, ok := k.readChat("far", "aa"); ok {
		t.Fatal("the oldest conversation stayed")
	}
	if _, ok := k.readChat("near", "ab"); ok {
		t.Fatal("a conversation shows as another computer's")
	}
	w.list.Sessions = w.list.Sessions[len(w.list.Sessions)-1:]
	w.list.Projects = []protocol.Project{{ID: "pr-1", Name: "Site"}}
	w.chats = nil
	k.store(w)
	w.list.Projects = nil
	k.store(w)
	if l, ok := k.readList("far"); !ok || len(l.Projects) != 1 {
		t.Fatalf("the projects went with a write that knew none: %+v", l.Projects)
	}
	if files := keptFiles(t, k.dir); len(files) != 2 {
		t.Fatalf("%d files after the computer listed one conversation", len(files))
	}
	k.epochs["far"]++
	if err := os.RemoveAll(k.hostDir("far")); err != nil {
		t.Fatal(err)
	}
	k.store(w)
	if files := keptFiles(t, k.dir); len(files) != 0 {
		t.Fatalf("a late write brought back %d files", len(files))
	}
	for text, want := range map[string]string{"short": "short", "あいう": "あい"} {
		if got := cutText(text, 8); got != want {
			t.Errorf("cutText(%q) = %q", text, got)
		}
	}
}

// What is on disk in the end is what the computer sent last, also when two writes follow each other at once.
func TestTheLastWriteOfTheCopyStays(t *testing.T) {
	d, owner := startPairingDaemon(t)
	_, ag := startTalk(t, owner)
	told(t, owner, ag, "Rename the parser")
	s, app := readOnce(t, t.TempDir(), HostEntry{ID: "far", Name: "Studio", URL: d.WSURL()}, ag, "Rename the parser")
	named := func(title string) {
		list := slices.Clone(s.Sessions.GetUntracked())
		list[0].Title = title
		s.Sessions.Set(list)
		s.PhoneCopy.write()
	}
	title := func() string {
		if l, ok := s.PhoneCopy.readList("far"); ok && len(l.Sessions) == 1 {
			return l.Sessions[0].Title
		}
		return ""
	}
	for i := range 100 {
		last := strconv.Itoa(i)
		app.Post(func() {
			named("before " + last)
			named(last)
		})
		app.WaitUntil(5*time.Second, func() bool { return strings.HasSuffix(title(), last) })
		// A write that comes too late has no other sign.
		time.Sleep(5 * time.Millisecond)
		if got := title(); got != last {
			t.Fatalf("round %d ends with %q", i, got)
		}
	}
}
