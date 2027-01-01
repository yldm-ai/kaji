//go:build !js

package eventhooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// wait is an event of the wait of a session, which asked for a word at since.
func wait(id, typ, session string, at, since time.Time) protocol.HookEvent {
	ev := protocol.HookEvent{ID: id, Type: typ, Time: at, ServerID: "b", HostName: "beta", State: protocol.HookStateNeedsInput, Session: &protocol.HookSession{ID: session}, NeedsInputSince: &since}
	ev.Needs = []protocol.ControlNeed{{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Text: "Which color?", Since: since}}}
	if typ == protocol.HookSessionResolved {
		ev.State = protocol.HookStateRunning
	}
	if typ == protocol.HookSessionStuck {
		ev.Stuck = &protocol.ControlStuck{Reason: protocol.StuckNoAnswer}
	}
	return ev
}

// dayOld is what a fleet did yesterday: failures, questions that were answered, one that the reader heard of before and one that is still open.
func dayOld(now time.Time) (evs []protocol.HookEvent) {
	old := now.Add(-25 * time.Hour)
	evs = append(evs, wait("end of a told wait", protocol.HookSessionResolved, "told", old, old.Add(-time.Hour)))
	for i := range 40 {
		at, session := old.Add(time.Duration(i)*time.Minute), fmt.Sprint("answered", i)
		evs = append(evs,
			failure(fmt.Sprint("failure", i), at),
			wait(fmt.Sprint("question", i), protocol.HookSessionQuestion, session, at, at),
			wait(fmt.Sprint("resolved", i), protocol.HookSessionResolved, session, at.Add(time.Second), at))
	}
	return append(evs,
		wait("open", protocol.HookSessionQuestion, "open", old, old),
		wait("open and stuck", protocol.HookSessionStuck, "open", old.Add(time.Hour), old))
}

// checkNoReplay has the fresh question first and then one summary of the rest, which says what still holds.
func checkNoReplay(t *testing.T, got []protocol.HookEvent, now time.Time) {
	t.Helper()
	var ids []string
	for _, ev := range got {
		if b := ev.Backlog; b != nil {
			if len(b.Waiting) != 1 || b.Waiting[0].Session != "open" || !b.Waiting[0].Since.Equal(b.Waiting[0].Needs[0].Since) || len(b.Resolved) != 1 || b.Resolved[0].Session != "told" {
				t.Errorf("waiting %+v, resolved %+v", b.Waiting, b.Resolved)
			}
			if !strings.Contains(ev.Summary, "open on beta still waits") || !strings.Contains(ev.Summary, "Which color?") {
				t.Errorf("summary %q", ev.Summary)
			}
			ev.ID = fmt.Sprint("backlog of ", ev.Backlog.Count)
			if ev.Severity != protocol.SeverityError {
				t.Errorf("the summary of failures has the severity %q", ev.Severity)
			}
		}
		ids = append(ids, ev.ID)
		if ev.Type == protocol.HookSessionResolved || len(ev.Needs) == 0 {
			continue
		}
		if age, want := ev.Needs[0].AgeSeconds, int64(now.Sub(ev.Needs[0].Since).Seconds()); age < want || age > want+5 {
			t.Errorf("%s: age %d s, want %d", ev.ID, age, want)
		}
		if ev.HostName != "beta" || ev.Session == nil {
			t.Errorf("%s: host %q, session %v", ev.ID, ev.HostName, ev.Session)
		}
	}
	slices.Sort(ids[1:])
	if want := []string{"fresh", "backlog of 123"}; !slices.Equal(ids, want) {
		t.Errorf("got %d events %.400q, want %q", len(ids), ids, want)
	}
}

func TestReaderGetsNoReplayOfYesterday(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r, f, now := openReceiver(t, path, ""), openFollower(t, path), time.Now().UTC()
	for _, ev := range append(dayOld(now), wait("fresh", protocol.HookSessionQuestion, "fresh", now, now)) {
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	var got []protocol.HookEvent
	if err := f.Poll(now, func(e FollowedEvent) error {
		var ev protocol.HookEvent
		if err := json.Unmarshal(e.Body, &ev); err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkNoReplay(t, got, now)
}

// A webhook whose receiver was away for a day gets no replay either, from the queues that the last run left.
func TestWebhookGetsNoReplayOfYesterday(t *testing.T) {
	url, got := receiver(t, func(int) int { return 200 })
	file := filepath.Join(t.TempDir(), "queue.json")
	// What a daemon left on the disk yesterday. A sender that is away would write it too, but try and sum up some of the events while the others are still added, depending on how fast the disk is.
	var left []protocol.HookEvent
	for _, ev := range dayOld(time.Now().UTC()) {
		// Within the day that the sender keeps them.
		ev = shifted(ev, 2*time.Hour)
		ev.Severity, ev.Summary = ev.Level(), ev.Describe()
		left = append(left, ev)
	}
	b, err := json.Marshal(left)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSender("srv", file, func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }, quiet, 1000, 20*time.Millisecond)
	t.Cleanup(func() { s.Close(0) })
	now := time.Now().UTC()
	s.Emit(wait("fresh", protocol.HookSessionQuestion, "fresh", now, now))
	var evs []protocol.HookEvent
	for range 2 {
		evs = append(evs, next(t, got).ev)
	}
	// The first may have been under way already.
	slices.SortStableFunc(evs, func(a, b protocol.HookEvent) int { return strings.Compare(isFresh(a), isFresh(b)) })
	checkNoReplay(t, evs, now)
	select {
	case more := <-got:
		t.Errorf("one more event: %s %s", more.ev.Type, more.ev.ID)
	case <-time.After(1500 * time.Millisecond):
	}
}

func isFresh(ev protocol.HookEvent) string {
	if ev.ID == "fresh" {
		return "0"
	}
	return "1"
}

func shifted(ev protocol.HookEvent, d time.Duration) protocol.HookEvent {
	ev.Time = ev.Time.Add(d)
	return ev
}

// While the feed is still reading, an old question waits: the event after it may be its end.
func TestOldQuestionWaitsForTheRestOfTheFeed(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-25 * time.Hour)
	res := func(more bool, evs ...protocol.HookEvent) (out protocol.ControlEventsResponse) {
		out = protocol.ControlEventsResponse{Stream: "s", At: now, More: more}
		for _, ev := range evs {
			b, _ := json.Marshal(ev)
			out.After++
			out.Events = append(out.Events, protocol.ControlJournalEvent{Sequence: out.After, At: now, Event: b})
		}
		return out
	}
	feed := &Feed{}
	f, err := OpenFeedFollower(feed, filepath.Join(t.TempDir(), "cursor"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	feed.take(res(true, wait("asked", protocol.HookSessionQuestion, "s", old, old), wait("fresh", protocol.HookSessionQuestion, "f", now, now)))
	if ids, backlog := poll(t, f); !slices.Equal(ids, []string{"fresh"}) || backlog != nil {
		t.Fatalf("got %q and %+v", ids, backlog)
	}
	feed.take(res(false, wait("answered", protocol.HookSessionResolved, "s", old.Add(time.Minute), old)))
	if ids, backlog := poll(t, f); len(ids) != 0 || backlog == nil || backlog.Count != 2 {
		t.Fatalf("got %q and %+v", ids, backlog)
	}
}

// Two permissions that a session waits for both still stand, and a later question that names all takes their place.
func TestOldPermissionsOfOneSession(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-2 * time.Hour)
	evs := []protocol.HookEvent{
		wait("state", protocol.HookSessionState, "s", old, old),
		wait("one", protocol.HookSessionPermission, "s", old, old),
		wait("two", protocol.HookSessionPermission, "s", old.Add(time.Minute), old),
		wait("all", protocol.HookSessionQuestion, "s", old.Add(time.Hour), old),
	}
	left := func(n int) (ids []string) {
		old, standing := expired(n, now, func(i int) (*protocol.HookEvent, bool) { return &evs[i], false })
		if len(old) != n {
			t.Errorf("%d of %d are old", len(old), n)
		}
		for _, i := range standing {
			ids = append(ids, evs[i].ID)
		}
		return ids
	}
	if ids := left(3); !slices.Equal(ids, []string{"state", "one", "two"}) {
		t.Errorf("without the question: %q", ids)
	}
	if ids := left(4); !slices.Equal(ids, []string{"all"}) {
		t.Errorf("with the question: %q", ids)
	}
}

// A receiver that works on a question before it answers has it, so it does not get it anew once it is old, and gets a new one within seconds.
func TestQuestionWithoutAnswerIsNotRenewed(t *testing.T) {
	url, path, stuck := hangingReceiver(t)
	asked := false
	s := startSender("srv", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }, func(ev protocol.HookEvent) (protocol.HookEvent, Standing) {
		asked = true
		return ev, StandingOver
	}, quiet, 100, time.Millisecond)
	s.asking.client.Timeout = 50 * time.Millisecond
	first := time.Now().UTC()
	s.Emit(wait("stuck", protocol.HookSessionQuestion, "old", first, first))
	// The receiver had it often enough once it took others after maxTries attempts. How long that takes depends on the computer, so the question gets old only then.
	tried := func() bool {
		s.asking.mu.Lock()
		defer s.asking.mu.Unlock()
		p := s.asking.passed["stuck"]
		return p != nil && p.unanswered && p.refused >= maxTries
	}
	for i := 0; !tried(); i++ {
		n := stuck()
		waitUntil(t, func() bool { return stuck() > n })
		now := time.Now().UTC()
		s.Emit(wait(fmt.Sprint("new", i), protocol.HookSessionQuestion, fmt.Sprint("new", i), now, now))
		waitUntil(t, func() bool { b, _ := os.ReadFile(path); return strings.Count(string(b), "\n") == i+1 })
		if took := time.Since(now); took > 5*time.Second {
			t.Errorf("a new question took %s", took)
		}
	}
	s.asking.mu.Lock()
	for i := range s.asking.queue {
		if ev := &s.asking.queue[i]; ev.ID == "stuck" {
			ev.Time = ev.Time.Add(-protocol.StaleEventAge)
		}
	}
	s.asking.mu.Unlock()
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	s.Close(0)
	if asked {
		t.Error("asked whether a question is open that the receiver has")
	}
}

// An answer ends the question that the receiver refused, so that is not sent after it.
func TestAnsweredQuestionIsNotSentAgain(t *testing.T) {
	var mu sync.Mutex
	var ids []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Webhook-Id")
		mu.Lock()
		defer mu.Unlock()
		ids = append(ids, id)
		if id == "question" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: srv.URL} }, quiet, 100, 300*time.Millisecond)
	t.Cleanup(func() { s.Close(0) })
	now := time.Now().UTC()
	s.Emit(wait("question", protocol.HookSessionQuestion, "s", now, now))
	waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(ids) == 1 })
	s.Emit(wait("answer", protocol.HookSessionResolved, "s", now.Add(time.Second), now))
	waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(ids) == 3 })
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	mu.Lock()
	defer mu.Unlock()
	if len(ids) != 3 || ids[1] != "answer" || ids[2] == "question" {
		t.Errorf("got %q, want the question, the answer and a summary", ids)
	}
}
