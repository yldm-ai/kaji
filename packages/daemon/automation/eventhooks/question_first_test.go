//go:build !js

package eventhooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// hangingReceiver keeps what it takes with a Receiver, except the events with the ID "stuck", which it never answers.
func hangingReceiver(t *testing.T) (url, path string, stuck func() int) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	release := make(chan struct{})
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Webhook-Id") == "stuck" {
			_, _ = io.Copy(io.Discard, req.Body)
			mu.Lock()
			n++
			mu.Unlock()
			select {
			case <-release:
			case <-req.Context().Done():
			}
			return
		}
		r.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	return srv.URL, path, func() int { mu.Lock(); defer mu.Unlock(); return n }
}

func question(id string, at time.Time) protocol.HookEvent {
	return protocol.HookEvent{ID: id, Type: protocol.HookSessionQuestion, State: protocol.HookStateNeedsInput, Time: at, ServerID: "b"}
}

// A question does not wait for an event that the receiver takes and never answers.
func TestQuestionPassesAnEventWithoutAnswer(t *testing.T) {
	url, path, stuck := hangingReceiver(t)
	f := openFollower(t, path)
	s := testSender(t, protocol.EventWebhookConfig{URL: url}, io.Discard, 100)
	s.Emit(protocol.HookEvent{ID: "stuck", Type: protocol.HookSessionStarted, Time: time.Now()})
	waitUntil(t, func() bool { return stuck() == 1 })
	s.Emit(protocol.HookEvent{ID: "later", Type: protocol.HookSessionIdle, Time: time.Now()})
	s.Emit(question("question", time.Now()))
	var ids []string
	waitUntil(t, func() bool { got, _ := poll(t, f); ids = append(ids, got...); return len(ids) > 0 })
	if ids[0] != "question" {
		t.Fatalf("got %q first", ids)
	}
	// The receiver has the event before its answer reaches the sender.
	waitUntil(t, func() bool { return s.Delivery().Latency != nil })
	if d := s.Delivery(); d.Waiting != 2 || d.Latency == nil || d.Latency.MaxMillis > 5000 || s.Sequence() != 3 {
		t.Errorf("delivery = %+v, sequence %d", d, s.Sequence())
	}
}

// An event without an answer lets the others by, arrives later if the receiver takes it then, and is given up once that took five others in between.
func TestEventWithoutAnswerLetsOthersBy(t *testing.T) {
	url, path, stuck := hangingReceiver(t)
	f := openFollower(t, path)
	s := testSender(t, protocol.EventWebhookConfig{URL: url}, io.Discard, 100)
	s.client.Timeout = 50 * time.Millisecond
	s.Emit(protocol.HookEvent{ID: "stuck", Type: protocol.HookSessionStarted, Time: time.Now()})
	var ids []string
	for i := range maxTries + 1 {
		n := stuck()
		waitUntil(t, func() bool { return stuck() > n || s.Delivery().Waiting == 0 })
		id := fmt.Sprint("later", i)
		s.Emit(protocol.HookEvent{ID: id, Type: protocol.HookSessionIdle, Time: time.Now()})
		waitUntil(t, func() bool { got, _ := poll(t, f); ids = append(ids, got...); return slices.Contains(ids, id) })
	}
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	if len(ids) != maxTries+1 {
		t.Errorf("got %q", ids)
	}
}

// The receiver leaves out what has an old number and an old time, so an event that was passed by needs a new number, over a restart too.
func TestEventPassedByIsNotTakenForARepeatedOne(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprint("restart=", restart), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "events.jsonl")
			r := openReceiver(t, path, "")
			var mu sync.Mutex
			hang := true
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				h := hang && req.Header.Get("X-Webhook-Id") == "slow"
				mu.Unlock()
				if h {
					// No answer at all, as from a receiver that crashes.
					panic(http.ErrAbortHandler)
				}
				r.ServeHTTP(w, req)
			}))
			defer srv.Close()
			f := openFollower(t, path)
			file := filepath.Join(t.TempDir(), "queue.json")
			start := func() *Sender {
				return newSender("srv", file, func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: srv.URL} }, quiet, 10, 20*time.Millisecond)
			}
			s := start()
			defer func() { s.Close(0) }()
			begin := time.Now()
			s.Emit(protocol.HookEvent{ID: "slow", Type: protocol.HookSessionIdle, Time: begin})
			s.Emit(protocol.HookEvent{ID: "fast", Type: protocol.HookSessionIdle, Time: begin.Add(time.Second)})
			var ids []string
			read := func(id string) {
				t.Helper()
				waitUntil(t, func() bool { got, _ := poll(t, f); ids = append(ids, got...); return slices.Contains(ids, id) })
			}
			read("fast")
			if restart {
				s.Close(0)
			}
			mu.Lock()
			hang = false
			mu.Unlock()
			if restart {
				s = start()
			}
			read("slow")
			if !slices.Equal(ids, []string{"fast", "slow"}) {
				t.Errorf("got %q", ids)
			}
		})
	}
}

// What the reader's output is slow to take does not hold up a question that arrives meanwhile, and is not handed on once it got old.
func TestFollowerHandsQuestionsOnFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	put := func(ev protocol.HookEvent) {
		t.Helper()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	put(protocol.HookEvent{ID: "one", Type: protocol.HookSessionIdle, Time: now, ServerID: "b", Stream: "s", HostSequence: 1})
	put(protocol.HookEvent{ID: "two", Type: protocol.HookSessionIdle, Time: now.Add(time.Millisecond - protocol.StaleEventAge + 200*time.Millisecond), ServerID: "b", Stream: "s", HostSequence: 2})
	put(protocol.HookEvent{ID: "three", Type: protocol.HookSessionIdle, Time: now.Add(time.Second), ServerID: "b", Stream: "s", HostSequence: 3})
	var got []string
	stop := errors.New("stop")
	handOn := func(until string) func(FollowedEvent) error {
		return func(e FollowedEvent) error {
			id := e.Event.ID
			if e.Event.Backlog != nil {
				id = fmt.Sprint("backlog of ", e.Event.Backlog.Count)
			}
			if id == until {
				return stop
			}
			got = append(got, id)
			if id == "one" {
				put(question("question", now.Add(2*time.Second)))
				time.Sleep(300 * time.Millisecond)
			}
			return nil
		}
	}
	// It ends right after the question, with older events still to hand on.
	if err := f.Poll(now, handOn("backlog of 1")); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	f.Close()
	f = openFollower(t, path)
	if err := f.Poll(now.Add(time.Second), handOn("")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"one", "question", "backlog of 1", "three"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	f.Close()
	if ids, backlog := poll(t, openFollower(t, path)); len(ids) != 0 || backlog != nil {
		t.Errorf("after a restart: %q, %+v", ids, backlog)
	}
}
