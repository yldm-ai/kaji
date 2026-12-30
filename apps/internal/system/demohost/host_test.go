package demohost

import (
	"context"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// connect opens the demo as the app does, and follows its sessions.
func connect(t *testing.T, locale string) (*client.Client, func(id string) protocol.SessionSnapshot) {
	t.Helper()
	return connectAt(t, locale, 0)
}

func connectAt(t *testing.T, locale string, pace time.Duration) (*client.Client, func(id string) protocol.SessionSnapshot) {
	t.Helper()
	h := New(locale)
	h.Pace = pace
	t.Cleanup(h.Close)
	var mu sync.Mutex
	latest := map[string]protocol.SessionSnapshot{}
	cl := client.New(client.Options{URL: "demo:", Dialer: h.Dial}, client.EventHandlers{OnSessionUpdate: func(s protocol.SessionSnapshot) {
		mu.Lock()
		defer mu.Unlock()
		latest[s.ID] = s
	}})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl, func(id string) protocol.SessionSnapshot {
		mu.Lock()
		defer mu.Unlock()
		return latest[id]
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
	}
}

func lastRow(t *testing.T, cl *client.Client, id string) protocol.TimelineItem {
	t.Helper()
	page, err := cl.FetchTimeline(context.Background(), protocol.FetchTimelineRequest{SessionID: id})
	if err != nil || len(page.Rows) == 0 {
		t.Fatalf("the timeline has %d rows, %v", len(page.Rows), err)
	}
	return page.Rows[len(page.Rows)-1].Item
}

func TestDemoAnswers(t *testing.T) {
	cl, latest := connect(t, "en-US")
	mirror := client.NewDirectoryMirror()
	if _, err := mirror.Sync(t.Context(), cl); err != nil {
		t.Fatal(err)
	}
	sessions := mirror.Sessions()
	if len(mirror.Projects()) != 2 || len(sessions) != 4 {
		t.Fatalf("the demo has %d projects and %d sessions", len(mirror.Projects()), len(sessions))
	}
	for _, p := range mirror.Projects() {
		icon, err := cl.ProjectIcon(t.Context(), p.ID)
		if err != nil || icon.MimeType != protocol.ProjectIconSVG || len(icon.Data) == 0 {
			t.Fatalf("demo project %q icon = %+v, %v", p.ID, icon, err)
		}
	}
	var allow, ask, working, done protocol.SessionSnapshot
	for _, s := range sessions {
		switch {
		case len(s.PendingPermissions) > 0:
			allow = s
		case len(s.PendingQuestions) > 0:
			ask = s
		case s.Status == protocol.SessionStatusRunning:
			working = s
		default:
			done = s
		}
	}
	for name, s := range map[string]protocol.SessionSnapshot{"permission": allow, "question": ask, "working": working, "done": done} {
		if s.ID == "" {
			t.Fatalf("no session for %s", name)
		}
		page, err := cl.FetchTimeline(t.Context(), protocol.FetchTimelineRequest{SessionID: s.ID})
		if err != nil || page.Rows[0].Item.Text != languages["en"].note {
			t.Fatalf("%s does not say that it is a demo: %v", s.Title, err)
		}
	}

	if err := cl.ResolvePermission(t.Context(), protocol.PermissionResponseRequest{SessionID: allow.ID, PermissionID: allow.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	until(t, "the end of the allowed turn", func() bool { return latest(allow.ID).Status == protocol.SessionStatusIdle })
	if got := lastRow(t, cl, allow.ID); got.Text != languages["en"].loginDone || got.Streaming {
		t.Fatalf("after the permission it says %q, streaming %v", got.Text, got.Streaming)
	}
	if s := latest(allow.ID); len(s.PendingPermissions) != 0 || s.AttentionReason != protocol.AttentionFinished {
		t.Fatalf("it still waits: %d, %q", len(s.PendingPermissions), s.AttentionReason)
	}

	if err := cl.AnswerQuestion(t.Context(), protocol.QuestionAnswerRequest{SessionID: ask.ID, QuestionID: ask.PendingQuestions[0].ID, Answers: map[string]string{"Where should the events be kept?": "A database"}}); err != nil {
		t.Fatal(err)
	}
	until(t, "the end of the answered turn", func() bool { return latest(ask.ID).Status == protocol.SessionStatusIdle })
	if got := lastRow(t, cl, ask.ID).Text; !strings.Contains(got, "A database") {
		t.Fatalf("after the answer it says %q", got)
	}

	if err := cl.AbortSession(t.Context(), working.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the stop", func() bool { return latest(working.ID).Status == protocol.SessionStatusIdle })

	if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: done.ID, Text: "Hello", ClientMessageID: "mine"}); err != nil {
		t.Fatal(err)
	}
	until(t, "the reply", func() bool { return latest(done.ID).Status == protocol.SessionStatusIdle })
	if got := lastRow(t, cl, done.ID).Text; got != languages["en"].reply {
		t.Fatalf("the reply is %q", got)
	}

	made, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{ProjectID: mirror.Projects()[1].ID, InitialPrompt: "Build a page", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil || made.Session == nil || made.Workspace.ProjectID != mirror.Projects()[1].ID {
		t.Fatalf("a new session: %+v, %v", made, err)
	}
	until(t, "the reply of the new session", func() bool { return latest(made.Session.ID).Status == protocol.SessionStatusIdle })

	if list, err := cl.ListSchedules(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("what the demo does not have: %v, %v", list, err)
	}
	if err := cl.Push(t.Context(), "/demo/calendar"); err == nil || !strings.Contains(err.Error(), languages["en"].cannot) {
		t.Fatalf("what the demo cannot do is answered with %v", err)
	}
}

// TestDemoReplyIsCutShort stops one reply half written and sends a message into another: neither goes on showing as being written.
func TestDemoReplyIsCutShort(t *testing.T) {
	cl, latest := connectAt(t, "en-US", 20*time.Millisecond)
	made, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{InitialPrompt: "Build a page", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	id := made.Session.ID
	writes := func() bool { return lastRow(t, cl, id).Streaming }
	left := func(after string) {
		t.Helper()
		page, err := cl.FetchTimeline(t.Context(), protocol.FetchTimelineRequest{SessionID: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Rows {
			if row.Item.Streaming {
				t.Errorf("after %s, %q is still being written", after, row.Item.Text)
			}
		}
	}
	until(t, "the first reply", writes)
	if err := cl.AbortSession(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	until(t, "the stop", func() bool { return latest(id).Status == protocol.SessionStatusIdle })
	left("the stop")
	for _, text := range []string{"Hello", "And another page"} {
		if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
		if text == "Hello" {
			until(t, "the second reply", writes)
		}
	}
	until(t, "the last reply", func() bool { return latest(id).AttentionReason == protocol.AttentionFinished })
	left("another message")
}

func TestDemoChanges(t *testing.T) {
	cl, _ := connect(t, "ja")
	all, err := cl.ListWorkspaces(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, w := range all {
		got, err := cl.CheckoutDiff(t.Context(), protocol.CheckoutDiffRequest{Cwd: w.Cwd, Mode: protocol.DiffModeWorkingTree})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Files) != w.CheckoutStatus.ChangedFiles {
			t.Errorf("%s says %d changed files and shows %d", w.Title, w.CheckoutStatus.ChangedFiles, len(got.Files))
		}
		changed += len(got.Files)
		for _, f := range got.Files {
			checkPatch(t, f)
		}
	}
	if changed == 0 {
		t.Fatal("no session changed a file")
	}
}

// Every workspace has files to read, the ones its changes speak of as they are now.
func TestDemoFiles(t *testing.T) {
	cl, _ := connect(t, "en")
	all, err := cl.ListWorkspaces(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range all {
		files, err := cl.ListFiles(t.Context(), w.Cwd, "")
		if err != nil || len(files) < 2 {
			t.Fatalf("%s has %d files: %v", w.Title, len(files), err)
		}
		marked := 0
		for _, f := range files {
			got, err := cl.ReadFile(t.Context(), w.Cwd, f.Path)
			if err != nil || got.Content == "" || got.Size != f.Size {
				t.Errorf("%s: %s has %d bytes and is listed with %d: %v", w.Title, f.Path, got.Size, f.Size, err)
			}
			if data, err := cl.DownloadFile(t.Context(), w.Cwd, f.Path); err != nil || string(data) != got.Content {
				t.Errorf("%s: %s comes as %q: %v", w.Title, f.Path, data, err)
			}
			if sub, err := cl.SubscribeFile(t.Context(), w.Cwd, f.Path); err != nil || sub.Initial.Revision != got.Revision || sub.Initial.Status != "ready" {
				t.Errorf("%s: %s is watched as %+v: %v", w.Title, f.Path, sub, err)
			}
			if f.GitState != "" {
				marked++
			}
		}
		if marked != w.CheckoutStatus.ChangedFiles {
			t.Errorf("%s marks %d files as changed, its checkout %d", w.Title, marked, w.CheckoutStatus.ChangedFiles)
		}
		diff, err := cl.CheckoutDiff(t.Context(), protocol.CheckoutDiffRequest{Cwd: w.Cwd, Mode: protocol.DiffModeWorkingTree})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range diff.Files {
			if got, err := cl.ReadFile(t.Context(), w.Cwd, c.Path); err != nil || got.Content != c.NewContent {
				t.Errorf("%s: %s is not what its change says: %v", w.Title, c.Path, err)
			}
		}
		if found, err := cl.SearchFiles(t.Context(), w.Cwd, "readme", 10); err != nil || len(found) != 1 {
			t.Errorf("%s finds %+v: %v", w.Title, found, err)
		}
		if _, err := cl.DownloadFile(t.Context(), w.Cwd, "nothing.go"); err == nil {
			t.Errorf("%s hands out a file that is not there", w.Title)
		}
		if _, err := cl.ReadFile(t.Context(), w.Cwd, "nothing.go"); err == nil {
			t.Errorf("%s reads a file that is not there", w.Title)
		}
	}
}

// checkPatch counts the lines of a patch against its header.
func checkPatch(t *testing.T, f protocol.CheckoutDiffFile) {
	t.Helper()
	head, body, _ := strings.Cut(f.Patch, "\n")
	m := regexp.MustCompile(`^@@ -\d+,(\d+) \+\d+,(\d+) @@`).FindStringSubmatch(head)
	if m == nil {
		t.Fatalf("%s starts with %q", f.Path, head)
	}
	before, after := 0, 0
	for line := range strings.Lines(body) {
		if line[0] != '+' {
			before++
		}
		if line[0] != '-' {
			after++
		}
	}
	if want := []string{strconv.Itoa(before), strconv.Itoa(after)}; !reflect.DeepEqual(m[1:], want) {
		t.Errorf("the patch of %s says %v lines, it has %v", f.Path, m[1:], want)
	}
}

// Every language says everything.
func TestDemoWords(t *testing.T) {
	for lang, w := range languages {
		v := reflect.ValueOf(w)
		for i := range v.NumField() {
			if v.Field(i).String() == "" {
				t.Errorf("%s has no %s", lang, v.Type().Field(i).Name)
			}
		}
	}
	for locale, want := range map[string]string{"en-US": "en", "ja_JP": "ja", "zh-Hans-CN": "zh-Hans", "fr": "en"} {
		if wordsFor(locale).host != languages[want].host {
			t.Errorf("%s does not speak %s", locale, want)
		}
	}
}
