//go:build !js

package eventhooks

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func openReceiver(t *testing.T, path, secret string) *Receiver {
	t.Helper()
	r, err := OpenReceiver(path, secret, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func post(r http.Handler, body string, header http.Header) int {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	for k, v := range header {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func event(id string, n int64, at time.Time) string {
	b, _ := json.Marshal(protocol.HookEvent{ID: id, Type: protocol.HookSessionIdle, Time: at, ServerID: "a", Stream: "s", Sequence: n, HostSequence: n})
	return string(b)
}

func TestReceiverGoesOnWithItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	at := time.Now().UTC()
	// The first line is of an older Kaji, whose events have no numbers, the second is no event, and the third was cut off by a crash.
	old := `{"ts": 1.5, "body": "{\"id\":\"old\",\"type\":\"pr.merged\",\"sequence\":7}"}` + "\n" + `{"ts": 2.5, "body": "{\"test\":1}"}` + "\n"
	if err := os.WriteFile(path, []byte(old+`{"ts": 3.5, "body": "{\"id\":\"cut`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := openReceiver(t, path, "")
	for _, body := range []string{`{"id":"old","type":"pr.merged","sequence":7}`, event("one", 1, at), event("two", 2, at.Add(time.Second)), event("one", 1, at)} {
		if code := post(r, body, nil); code != 200 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	if got := lines(t, path); len(got) != 4 || !strings.HasPrefix(strings.Join(got, "\n")+"\n", old) {
		t.Fatalf("file = %q", got)
	}
	if _, err := OpenReceiver(path, "", quiet); err == nil {
		t.Error("a second receiver took the file")
	}
	r.Close()
	if code := post(r, event("late", 9, at), nil); code != http.StatusServiceUnavailable {
		t.Errorf("a stopped receiver answered %d", code)
	}

	r = openReceiver(t, path, "")
	for name, tc := range map[string]struct {
		body string
		more int
	}{
		"the same event":                         {event("two", 2, at.Add(time.Second)), 0},
		"an old number under another ID":         {event("again", 1, at), 0},
		"a sender with older numbers, but later": {event("restored", 2, at.Add(time.Hour)), 1},
	} {
		before := len(lines(t, path))
		if code := post(r, tc.body, nil); code != 200 {
			t.Errorf("%s: %d", name, code)
		}
		if got := len(lines(t, path)) - before; got != tc.more {
			t.Errorf("%s: %d new lines, want %d", name, got, tc.more)
		}
	}

	// Somebody moves the file away to begin a new one.
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	post(r, event("three", 3, at.Add(2*time.Hour)), nil)
	post(r, event("two", 2, at.Add(time.Second)), nil)
	if got := lines(t, path); len(got) != 1 || !strings.Contains(got[0], "three") {
		t.Errorf("new file = %q", got)
	}
}

func TestReceiverDedupesRebuiltBacklogByContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	old := time.Now().UTC().Add(-48 * time.Hour)
	backlog := &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionIdle: 3}, From: old, To: old.Add(time.Minute)}
	postBacklog := func(id string) {
		t.Helper()
		body, err := json.Marshal(protocol.HookEvent{ID: id, Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "srv", Backlog: backlog})
		if err != nil {
			t.Fatal(err)
		}
		if code := post(r, string(body), nil); code != http.StatusOK {
			t.Fatalf("%s: %d", id, code)
		}
	}
	postBacklog("first")
	r.Close()
	r = openReceiver(t, path, "")
	postBacklog("rebuilt")
	if got := len(lines(t, path)); got != 1 {
		t.Fatalf("receiver kept %d summaries, want 1", got)
	}
}

// The number of a summary that is left out counts, or the next event would look as if one were missing.
func TestReceiverCountsTheNumberOfARebuiltBacklog(t *testing.T) {
	var log strings.Builder
	r, err := OpenReceiver(filepath.Join(t.TempDir(), "events.jsonl"), "", slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	now := time.Now().UTC()
	backlog := &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionIdle: 3}, From: now.Add(-time.Hour), To: now}
	for i, ev := range []protocol.HookEvent{
		{ID: "first", Type: protocol.HookEventsBacklog, Backlog: backlog},
		{ID: "rebuilt", Type: protocol.HookEventsBacklog, Backlog: backlog},
		{ID: "next", Type: protocol.HookSessionIdle},
	} {
		ev.ServerID, ev.Stream, ev.HostSequence, ev.Time = "srv", "stream", int64(i+1), now.Add(time.Duration(i)*time.Second)
		body, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		if code := post(r, string(body), nil); code != http.StatusOK {
			t.Fatalf("%s: %d", ev.ID, code)
		}
	}
	if got := log.String(); !strings.Contains(got, "id=rebuilt") || strings.Contains(got, "may be missing") {
		t.Errorf("log = %s", got)
	}
}

func TestReceiverRefusesWhatIsNoEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "s3cret")
	body := event("one", 1, time.Now())
	now := time.Now().Unix()
	signed := func(secret, body string) http.Header {
		name, sig := schedule.SignWebhook(protocol.WebhookPresetGenericHMAC, secret, []byte(body), now)
		h := http.Header{}
		h.Set(name, sig)
		h.Set(genericTimestampHeader, strconv.FormatInt(now, 10))
		return h
	}
	for name, got := range map[string]struct{ code, want int }{
		"unsigned":      {post(r, body, nil), 401},
		"wrong secret":  {post(r, body, signed("other", body)), 401},
		"other body":    {post(r, body, signed("s3cret", body+" ")), 401},
		"no event":      {post(r, `{"test":1}`, signed("s3cret", `{"test":1}`)), 400},
		"signed":        {post(r, body, signed("s3cret", body)), 200},
		"no JSON":       {post(r, "x", signed("s3cret", "x")), 400},
		"without an ID": {post(r, `{"type":"a"}`, signed("s3cret", `{"type":"a"}`)), 400},
	} {
		if got.code != got.want {
			t.Errorf("%s: %d, want %d", name, got.code, got.want)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get(ReceiverHeader) == "" {
		t.Errorf("GET: %d, %v", w.Code, w.Header())
	}
	if got := lines(t, path); len(got) != 1 || !strings.Contains(got[0], "one") {
		t.Errorf("file = %q", got)
	}
}

// The numbers of each host go on after a restart, and after a crash none is used twice.
func TestNumbersOutliveTheSender(t *testing.T) {
	url, got := receiver(t, func(int) int { return 200 })
	file := filepath.Join(t.TempDir(), "queue.json")
	open := func() *Sender {
		return newSender("srv", file, func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }, quiet, 10, time.Millisecond)
	}
	emit := func(s *Sender, host string) string {
		s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle, ID: "x", ServerID: host})
		ev := next(t, got).ev
		if ev.Stream == "" {
			t.Error("no stream")
		}
		return fmt.Sprintf("%s %d/%d", ev.ServerID, ev.Sequence, ev.HostSequence)
	}
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("event %s, want %s", got, want)
		}
	}
	s := open()
	check(emit(s, "a"), "a 1/1")
	check(emit(s, "b"), "b 2/1")
	check(emit(s, "a"), "a 3/2")
	s.Close(time.Second)
	s = open()
	check(emit(s, "a"), "a 4/3")
	crashed, err := os.ReadFile(filepath.Join(filepath.Dir(file), "queue-numbers.json"))
	if err != nil {
		t.Fatal(err)
	}
	check(emit(s, "b"), "b 5/2")
	s.Close(time.Second)
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "queue-numbers.json"), crashed, 0o600); err != nil {
		t.Fatal(err)
	}
	s = open()
	check(emit(s, "b"), fmt.Sprintf("b %d/%d", 4+numberBlock+1, 1+numberBlock+1))
	for range numberBlock + 5 {
		s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle, ServerID: "a"})
		next(t, got)
	}
	s.mu.Lock()
	inUse := s.numbers.Sequence
	s.mu.Unlock()
	var onDisk numbers
	b, _ := os.ReadFile(s.numbersFile())
	if err := json.Unmarshal(b, &onDisk); err != nil || onDisk.Sequence+numberBlock < inUse {
		t.Errorf("%d are in use and the file covers %d, %v", inUse, onDisk.Sequence+numberBlock, err)
	}
	s.Close(time.Second)
}
