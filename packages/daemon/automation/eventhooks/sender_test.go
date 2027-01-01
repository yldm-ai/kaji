//go:build !js

package eventhooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type received struct {
	header http.Header
	body   []byte
	ev     protocol.HookEvent
}

// receiver answers the n-th request (from 0) with status(n) and passes every request on.
func receiver(t *testing.T, status func(n int) int) (string, <-chan received) {
	t.Helper()
	got := make(chan received, 100)
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := received{header: r.Header, body: body}
		_ = json.Unmarshal(body, &rec.ev)
		mu.Lock()
		code := status(n)
		n++
		mu.Unlock()
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		got <- rec
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func next(t *testing.T, got <-chan received) received {
	t.Helper()
	select {
	case r := <-got:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("no delivery")
		return received{}
	}
}

func testSender(t *testing.T, cfg protocol.EventWebhookConfig, log io.Writer, size int) *Sender {
	t.Helper()
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.NewTextHandler(log, nil)), size, time.Millisecond)
	t.Cleanup(func() { s.Close(0) })
	return s
}

func TestSenderSignsAndFilters(t *testing.T) {
	url, got := receiver(t, func(int) int { return 204 })
	s := testSender(t, protocol.EventWebhookConfig{URL: url, Secret: "s3cret", Events: []string{protocol.HookSessionIdle}}, io.Discard, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionStarted})
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle, State: protocol.HookStateDone})
	r := next(t, got)
	if r.ev.Type != protocol.HookSessionIdle || r.ev.Sequence != 1 || r.ev.ServerID != "srv" || r.ev.ID == "" || r.ev.Time.IsZero() {
		t.Fatalf("event = %+v", r.ev)
	}
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.header, r.body, time.Now()); err != nil {
		t.Fatalf("a Kaji webhook endpoint would refuse the delivery: %v", err)
	}
	// Another daemon's webhook trigger reads the event type and the delivery ID.
	if in := schedule.ExtractWebhookEvent(protocol.WebhookPresetGenericHMAC, r.header, r.body, time.Now()); in.Event != protocol.HookSessionIdle || in.DeliveryID != r.ev.ID {
		t.Fatalf("received as %+v", in)
	}
}

func TestSenderRetriesInOrder(t *testing.T) {
	url, got := receiver(t, func(n int) int {
		if n < 2 {
			return 503
		}
		return 200
	})
	s := testSender(t, protocol.EventWebhookConfig{URL: url}, io.Discard, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionStarted})
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionFinished})
	first := next(t, got)
	for range 2 {
		if r := next(t, got); r.ev.ID != first.ev.ID {
			t.Fatalf("got %+v before the retry of %+v", r.ev, first.ev)
		}
	}
	if r := next(t, got); r.ev.Type != protocol.HookSessionFinished || r.ev.Sequence != 2 {
		t.Fatalf("event after the retries = %+v", r.ev)
	}
}

func TestSenderGivesUp(t *testing.T) {
	for name, tc := range map[string]struct{ status, tries int }{
		"refused":       {403, 1},
		"redirected":    {302, 1},
		"keeps failing": {500, maxTries},
	} {
		t.Run(name, func(t *testing.T) {
			url, got := receiver(t, func(int) int { return tc.status })
			var log bytes.Buffer
			s := testSender(t, protocol.EventWebhookConfig{URL: url + "/?token=hunter2"}, &log, 10)
			s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
			s.Close(10 * time.Second)
			if len(got) != tc.tries {
				t.Fatalf("%d attempts, want %d", len(got), tc.tries)
			}
			if !strings.Contains(log.String(), "not delivered") || strings.Contains(log.String(), "hunter2") {
				t.Fatalf("log = %q, want the failure without the URL", log.String())
			}
			if delivered, lost := s.Totals(); delivered != 0 || lost != 1 {
				t.Fatalf("%d delivered and %d lost, want one lost event however often it was tried", delivered, lost)
			}
		})
	}
}

// answers gives the n-th request (from 0) the n-th status, or no connection for 0, and notes when each came.
type answers struct {
	status []int
	at     []time.Time
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code := a.status[len(a.at)]
	a.at = append(a.at, time.Now())
	if code == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: code, Body: http.NoBody, Request: r}, nil
}

func TestSenderTriesAgainOnSchedule(t *testing.T) {
	for name, tc := range map[string]struct {
		status []int
		err    string
	}{
		"a permanent error":        {[]int{400}, "the receiver answered 400"},
		"permanent after an error": {[]int{500, 400}, "the receiver answered 400"},
		"keeps failing":            {[]int{500, 500, 500, 500, 500}, "the receiver answered 500"},
		"out of reach for a while": {[]int{0, 0, 0, 0, 0, 0, 0, 0, 0, 204}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := protocol.EventWebhookConfig{URL: "http://receiver.test/"}
				// A lane that does not run has only the delivery made here.
				s := newLane(nil, "srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.DiscardHandler), 10, time.Second, maxRetryDelay)
				defer s.cancel()
				// One request too many fails as out of range and panics.
				got := &answers{status: tc.status}
				s.client.Transport = got
				err := s.deliver(delivery{id: "1", eventType: protocol.HookSessionIdle, body: []byte("{}"), at: time.Now()})
				if len(got.at) != len(tc.status) {
					t.Fatalf("%d attempts, want %d", len(got.at), len(tc.status))
				}
				if recorded := s.Delivery().Error; recorded != tc.err {
					t.Errorf("recorded %q, want %q", recorded, tc.err)
				}
				if (err != nil || tc.err != "") && (err == nil || err.Error() != tc.err || errors.Unwrap(err) != nil) {
					t.Errorf("error %#v, want the original %q", err, tc.err)
				}
				// Each wait is within half of the interval, which grows by half up to maxRetryDelay.
				interval := time.Second
				for i := 1; i < len(got.at); i++ {
					if wait := got.at[i].Sub(got.at[i-1]); wait < interval/2 || wait > interval*3/2+time.Microsecond {
						t.Errorf("wait %d is %s, want %s and up to half more or less", i, wait, interval)
					}
					interval = min(interval*3/2, maxRetryDelay)
				}
			})
		})
	}
}

func TestSenderUnreachableLogsNoURL(t *testing.T) {
	var log bytes.Buffer
	s := testSender(t, protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/?token=hunter2"}, &log, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	s.Close(10 * time.Second)
	if !strings.Contains(log.String(), "not delivered") || strings.Contains(log.String(), "hunter2") {
		t.Fatalf("log = %q", log.String())
	}
	if d := s.Delivery(); d.Waiting != 1 || d.Error == "" || strings.Contains(d.Error, "hunter2") || d.DeliveredAt != nil {
		t.Fatalf("delivery = %+v", d)
	}
}

type blockingTransport struct {
	started chan struct{}
	release chan struct{}
}

func (t blockingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	close(t.started)
	<-t.release
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func TestSenderPersistsBeforeFirstAttempt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "queue.json")
	transport := blockingTransport{started: make(chan struct{}), release: make(chan struct{})}
	s := newSender("srv", file, func() protocol.EventWebhookConfig {
		return protocol.EventWebhookConfig{URL: "http://receiver.invalid"}
	}, slog.New(slog.DiscardHandler), 10, time.Millisecond)
	s.client.Transport = transport

	s.Emit(protocol.HookEvent{ID: "first", Type: protocol.HookSessionIdle, Time: time.Now().UTC()})
	<-transport.started
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("queue was not persisted while the first delivery was in flight: %v", err)
	}
	close(transport.release)
	s.Close(time.Second)
}

// An event waits for a receiver that is away, however often it was tried, and over a restart of the daemon. It arrives with the ID it had.
func TestSenderWaitsForAnAbsentReceiver(t *testing.T) {
	url, got := receiver(t, func(int) int { return 200 })
	var mu sync.Mutex
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/"}
	read := func() protocol.EventWebhookConfig { mu.Lock(); defer mu.Unlock(); return cfg }
	file := filepath.Join(t.TempDir(), "queue.json")
	start := func() *Sender {
		return newSender("srv", file, read, slog.New(slog.DiscardHandler), 10, time.Millisecond)
	}
	s := start()
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionArchived})
	s.Emit(protocol.HookEvent{ID: "second", Type: protocol.HookSessionIdle, Time: time.Now()})
	time.Sleep(200 * time.Millisecond) // many more attempts than maxTries
	if d := s.Delivery(); d.Waiting != 2 || d.Error == "" {
		t.Fatalf("delivery = %+v, want both events waiting", d)
	}
	begin := time.Now()
	s.Close(10 * time.Second)
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("closing waited %s for a receiver that is away", took)
	}
	mu.Lock()
	cfg.URL = url
	mu.Unlock()
	s = start()
	defer s.Close(0)
	if r := next(t, got); r.ev.Type != protocol.HookSessionArchived || r.ev.Sequence != 1 || r.ev.ID == "" {
		t.Fatalf("first event = %+v", r.ev)
	}
	if r := next(t, got); r.ev.ID != "second" || r.header.Get("X-Webhook-Id") != "second" || r.header.Get("X-Webhook-Event") != protocol.HookSessionIdle {
		t.Fatalf("second event = %+v, headers %v", r.ev, r.header)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		_, err := os.Stat(file)
		if d := s.Delivery(); os.IsNotExist(err) && d.Waiting == 0 && d.DeliveredAt != nil && d.Error == "" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("after the delivery: %+v, file %v", s.Delivery(), err)
		}
	}
}

// A queue restored after a crash can contain the same backlog summary under
// different delivery IDs. It is one summary, so it must reach the receiver
// once before a fresh asking event.
func TestSenderDedupesReplayedBacklog(t *testing.T) {
	url, got := receiver(t, func(int) int { return http.StatusOK })
	file := filepath.Join(t.TempDir(), "queue.json")
	old := time.Now().UTC().Add(-2 * time.Hour)
	backlog := &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionIdle: 3}, From: old, To: old.Add(time.Minute)}
	queued := []protocol.HookEvent{
		{ID: "backlog-one", Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "srv", Backlog: backlog},
		{ID: "backlog-two", Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "srv", Backlog: backlog},
	}
	b, err := json.Marshal(queued)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSender("srv", file, func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{URL: url} }, quiet, 10, time.Millisecond)
	defer s.Close(time.Second)
	s.Emit(protocol.HookEvent{ID: "question", Type: protocol.HookSessionQuestion, Time: time.Now().UTC(), ServerID: "srv", State: protocol.HookStateNeedsInput, Session: &protocol.HookSession{ID: "session"}})

	var received []protocol.HookEvent
	for range 2 {
		received = append(received, next(t, got).ev)
	}
	if received[0].Type != protocol.HookSessionQuestion || received[1].Type != protocol.HookEventsBacklog {
		t.Fatalf("received %s then %s, want question then one backlog", received[0].Type, received[1].Type)
	}
	if received[1].Backlog == nil || received[1].Backlog.Count != backlog.Count {
		t.Fatalf("backlog = %+v", received[1].Backlog)
	}
	select {
	case duplicate := <-got:
		t.Fatalf("replayed duplicate = %+v", duplicate.ev)
	case <-time.After(100 * time.Millisecond):
	}
}

// A backlog summary that already entered deliver()'s retry loop while the receiver was unreachable must still yield to a fresh asking event when the receiver recovers.
func TestSenderRetryingBacklogYieldsToFreshQuestion(t *testing.T) {
	url, got := receiver(t, func(int) int { return http.StatusOK })
	var mu sync.Mutex
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/"}
	read := func() protocol.EventWebhookConfig { mu.Lock(); defer mu.Unlock(); return cfg }

	file := filepath.Join(t.TempDir(), "queue.json")
	old := time.Now().UTC().Add(-2 * time.Hour)
	backlog := &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionIdle: 3}, From: old, To: old.Add(time.Minute)}
	queued := []protocol.HookEvent{
		{ID: "backlog-outage", Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "srv", Backlog: backlog},
	}
	b, err := json.Marshal(queued)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newSender("srv", file, read, quiet, 10, 20*time.Millisecond)
	defer s.Close(time.Second)

	// Wait until backlogSettle expires and the backlog summary has actually attempted delivery and entered backoff.
	for deadline := time.Now().Add(5 * time.Second); s.Delivery().Error == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("backlog never entered deliver() retry loop")
		}
	}

	// Emit a fresh asking event while the receiver is still unreachable, then let the receiver recover.
	s.Emit(protocol.HookEvent{ID: "fresh-q", Type: protocol.HookSessionQuestion, Time: time.Now().UTC(), ServerID: "srv", State: protocol.HookStateNeedsInput, Session: &protocol.HookSession{ID: "session"}})
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	cfg.URL = url
	mu.Unlock()

	first := next(t, got).ev
	second := next(t, got).ev
	if first.Type != protocol.HookSessionQuestion || second.Type != protocol.HookEventsBacklog {
		t.Fatalf("received %s then %s, want question then backlog", first.Type, second.Type)
	}
}

func TestSenderTest(t *testing.T) {
	url, got := receiver(t, func(int) int { return 418 })
	s := testSender(t, protocol.EventWebhookConfig{URL: url, Secret: "s3cret", Events: []string{protocol.HookSessionIdle}}, io.Discard, 10)
	ev, code, err := s.Test(t.Context(), protocol.HookEvent{Type: protocol.HookPRMerged})
	if code != 418 || err == nil || err.Error() != "the receiver answered 418" || errors.Unwrap(err) != nil || s.Sequence() != 0 {
		t.Fatalf("test = %d, %#v", code, err)
	}
	r := next(t, got)
	if !r.ev.Test || r.ev.ID != ev.ID || r.ev.Type != protocol.HookPRMerged {
		t.Fatalf("event = %+v", r.ev)
	}
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.header, r.body, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// A receiver that hangs must hold up neither the daemon's work nor its shutdown.
func TestSenderHangingReceiver(t *testing.T) {
	release := make(chan struct{})
	reached := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached <- struct{}{}
		<-release
	}))
	defer srv.Close()
	defer close(release)
	s := testSender(t, protocol.EventWebhookConfig{URL: srv.URL}, io.Discard, 1)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	<-reached
	start := time.Now()
	for range 3 {
		s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	}
	s.Close(50 * time.Millisecond)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("emitting and closing took %s", took)
	}
	// The one being sent, and a summary of those that are too many.
	if len(s.queue) != 2 || s.queue[1].Backlog == nil || s.queue[1].Backlog.Count != 3 {
		t.Fatalf("waiting: %+v", s.queue)
	}
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle}) // after Close: ignored, no panic
}

// keepingTransport fails each request at once and keeps it, as net/http's transport may still write the body and the headers of a request whose Do has returned an error.
type keepingTransport struct{ reqs []*http.Request }

func (k *keepingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	k.reqs = append(k.reqs, r)
	return nil, io.ErrUnexpectedEOF
}

func TestSenderLeavesAFailedRequestAlone(t *testing.T) {
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/", Secret: "s3cret"}
	s := testSender(t, cfg, io.Discard, 10)
	kept := &keepingTransport{}
	s.client = &http.Client{Transport: kept}
	const n = 20
	for i := range n {
		id := strconv.Itoa(i)
		if _, err := s.send(t.Context(), cfg, delivery{id: "id-" + id, eventType: "type-" + id, body: []byte("body-" + id)}); err == nil {
			t.Fatal("a failed request is reported as sent")
		}
	}
	for i, r := range kept.reqs {
		id := strconv.Itoa(i)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "body-"+id || r.ContentLength != int64(len(body)) {
			t.Errorf("request %d has the body %q (%v) of %d bytes", i, body, err, r.ContentLength)
		}
		if got := r.Header.Get("X-Webhook-Id") + " " + r.Header.Get("X-Webhook-Event"); got != "id-"+id+" type-"+id {
			t.Errorf("request %d is announced as %q", i, got)
		}
		if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.Header, []byte("body-"+id), time.Now()); err != nil {
			t.Errorf("the signature of request %d: %v", i, err)
		}
	}
	if len(kept.reqs) != n {
		t.Fatalf("%d requests, want %d", len(kept.reqs), n)
	}
}
