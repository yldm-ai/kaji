//go:build !js

package eventhooks

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// pressure is that of a host of its own, since the events about one host keep their order.
func pressure(id, level, kind string, at time.Time) protocol.HookEvent {
	return protocol.HookEvent{ID: id, Type: protocol.HookHostPressure, Time: at, ServerID: id, Host: &protocol.HookHost{Level: level, Pressure: &protocol.HostPressure{Kind: kind}}}
}

func failure(id string, at time.Time) protocol.HookEvent {
	return protocol.HookEvent{ID: id, Type: protocol.HookSessionFailed, Time: at, ServerID: "b"}
}

func progress(id string, at time.Time) protocol.HookEvent {
	return protocol.HookEvent{ID: id, Type: protocol.HookSessionProgress, Time: at, ServerID: "b"}
}

// What waits together goes out by severity, and a receiver keeps all of it although the order is another than that of the events.
func TestSenderSendsTheMostSevereFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	hold, reached := make(chan struct{}), make(chan struct{}, 10)
	var once sync.Once
	let := func() { once.Do(func() { close(hold) }) }
	var mu sync.Mutex
	var severities []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reached <- struct{}{}
		<-hold
		mu.Lock()
		severities = append(severities, req.Header.Get("X-Webhook-Severity"))
		mu.Unlock()
		r.ServeHTTP(w, req)
	}))
	defer srv.Close()
	defer let()
	s := testSender(t, protocol.EventWebhookConfig{URL: srv.URL}, io.Discard, 10)
	now := time.Now().UTC()
	s.Emit(protocol.HookEvent{ID: "first", Type: protocol.HookHostOffline, Time: now, ServerID: "b"})
	<-reached
	s.Emit(pressure("warning", protocol.PressureWarning, protocol.PressureDisk, now.Add(time.Second)))
	s.Emit(failure("error", now.Add(2*time.Second)))
	s.Emit(pressure("critical", protocol.PressureSevere, protocol.PressureDisk, now.Add(3*time.Second)))
	let()
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	var ids []string
	for _, l := range lines(t, path) {
		ids = append(ids, eventOf(t, l).ID)
	}
	if want := []string{"first", "critical", "error", "warning"}; !slices.Equal(ids, want) {
		t.Errorf("got %q, want %q", ids, want)
	}
	if want := []string{"warning", "critical", "error", "warning"}; !slices.Equal(severities, want) {
		t.Errorf("headers %q, want %q", severities, want)
	}
}

func eventOf(t *testing.T, line string) (ev protocol.HookEvent) {
	t.Helper()
	var l receivedLine
	if err := json.Unmarshal([]byte(line), &l); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(l.Body), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

// Neither a full queue, nor a restart, nor a receiver that refuses them costs an important event that is not old. The rest is counted.
func TestImportantEventsAreNeverLost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	var mu sync.Mutex
	refused := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := req.Header.Get("X-Webhook-Id")
		mu.Lock()
		refused[id]++
		n := refused[id]
		mu.Unlock()
		if strings.HasPrefix(id, "failed") && n <= 2 {
			w.WriteHeader([]int{http.StatusUnauthorized, http.StatusInternalServerError}[n-1])
			return
		}
		r.ServeHTTP(w, req)
	}))
	defer srv.Close()
	url := "http://127.0.0.1:1/"
	file := filepath.Join(t.TempDir(), "queue.json")
	start := func() *Sender {
		cfg := protocol.EventWebhookConfig{URL: url}
		return newSender("srv", file, func() protocol.EventWebhookConfig { return cfg }, quiet, 5, time.Millisecond)
	}
	s := start()
	old := time.Now().UTC().Add(-5 * time.Hour)
	want := map[string]bool{}
	const n = 30
	for i := range n {
		at := old.Add(time.Duration(i) * time.Second)
		if i%2 == 0 {
			at = time.Now().UTC()
		}
		recent := at
		if i%2 != 0 {
			recent = time.Now().UTC().Add(-10 * time.Minute)
		}
		failed, asks := fmt.Sprint("failed", i), fmt.Sprint("asks", i)
		s.Emit(progress(fmt.Sprint("progress", i), at))
		s.Emit(failure(failed, recent))
		s.Emit(question(asks, recent))
		want[failed], want[asks] = true, true
	}
	s.Close(0)
	url = srv.URL
	s = start()
	defer s.Close(0)
	attempts := func() (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, tries := range refused {
			n += tries
		}
		return n
	}
	// Each of about 150 attempts is written to a disk that others may keep busy, so what counts is that they go on.
	for last, at := -1, time.Now(); s.Delivery().Waiting > 0; time.Sleep(5 * time.Millisecond) {
		if n := attempts(); n != last {
			last, at = n, time.Now()
		}
		if time.Since(at) > 10*time.Second {
			t.Fatalf("%d events still wait and none was sent for 10 seconds", s.Delivery().Waiting)
		}
	}
	counted, single := 0, 0
	for _, l := range lines(t, path) {
		ev := eventOf(t, l)
		switch {
		case ev.Backlog != nil:
			counted += ev.Backlog.Count
			if len(ev.Backlog.Types) != 1 || ev.Backlog.Types[protocol.HookSessionProgress] == 0 {
				t.Errorf("summary of %v", ev.Backlog.Types)
			}
		case ev.Type == protocol.HookSessionProgress:
			single++
		case !want[ev.ID]:
			t.Errorf("%s came twice", ev.ID)
		}
		delete(want, ev.ID)
	}
	if len(want) != 0 || counted+single != n || single > 6 {
		t.Errorf("lost %v; %d counted and %d single", want, counted, single)
	}
}

// The end of a question does not come before it, although it is less severe than the escalation in between and than other questions.
func TestTheEndOfAWaitKeepsItsPlace(t *testing.T) {
	now := time.Now()
	on := func(id, session, typ string) protocol.HookEvent {
		ev := protocol.HookEvent{ID: id, Type: typ, Time: now, ServerID: "b", Session: &protocol.HookSession{ID: session}}
		ev.Severity = ev.Level()
		return ev
	}
	evs := []protocol.HookEvent{
		on("progress", "a", protocol.HookSessionProgress), on("done", "c", protocol.HookSessionIdle),
		on("a asks", "a", protocol.HookSessionQuestion), on("a resolved", "a", protocol.HookSessionResolved), on("a asks again", "a", protocol.HookSessionQuestion),
		on("b asks", "b", protocol.HookSessionQuestion), on("b stuck", "b", protocol.HookSessionStuck), on("b resolved", "b", protocol.HookSessionResolved),
		on("failed", "c", protocol.HookSessionFailed),
	}
	var got []string
	done := map[int]bool{}
	for {
		i := mostUrgent(len(evs), time.Now(), func(i int) *protocol.HookEvent {
			if done[i] {
				return nil
			}
			return &evs[i]
		})
		if i < 0 {
			break
		}
		done[i] = true
		got = append(got, evs[i].ID)
	}
	if want := []string{"b asks", "b stuck", "failed", "a asks", "a resolved", "a asks again", "b resolved", "done", "progress"}; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A host that is back is not reported before it is reported offline, nor instead of it.
func TestTheEndOfAnOutageFollowsItsBeginning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	srv := httptest.NewServer(r)
	defer srv.Close()
	url := "http://127.0.0.1:1/"
	file := filepath.Join(t.TempDir(), "queue.json")
	start := func() *Sender {
		cfg := protocol.EventWebhookConfig{URL: url}
		return newSender("srv", file, func() protocol.EventWebhookConfig { return cfg }, quiet, 5, time.Millisecond)
	}
	s := start()
	old := time.Now().UTC().Add(-20 * time.Minute)
	for i, typ := range []string{protocol.HookHostOffline, protocol.HookHostOnline, protocol.HookHostOffline, protocol.HookHostOnline} {
		s.Emit(protocol.HookEvent{ID: fmt.Sprint(typ, i), Type: typ, Time: old.Add(time.Duration(i) * time.Minute), ServerID: "b"})
	}
	s.Close(0)
	url = srv.URL
	s = start()
	defer s.Close(0)
	waitUntil(t, func() bool { return s.Delivery().Waiting == 0 })
	var got []string
	for _, l := range lines(t, path) {
		got = append(got, eventOf(t, l).ID)
	}
	if want := []string{"host.offline0", "host.online1", "host.offline2", "host.online3"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A reader that has a lot to catch up on begins with the errors, also those of a Kaji without severities.
func TestFollowerHandsOnTheMostSevereFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r := openReceiver(t, path, "")
	f := openFollower(t, path)
	now := time.Now().UTC()
	old := now.Add(-3 * time.Hour)
	for _, ev := range []protocol.HookEvent{
		progress("old progress", old), progress("progress", now), question("question", now), failure("old failure", old), failure("failure", now),
		pressure("critical", protocol.PressureSevere, protocol.PressureDisk, now), pressure("old warning", protocol.PressureWarning, protocol.PressureDisk, old),
	} {
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	var got []string
	if err := f.Poll(now, func(e FollowedEvent) error {
		if e.Event.Backlog != nil {
			e.Event.ID = fmt.Sprint("backlog of ", e.Event.Backlog.Count)
		}
		got = append(got, e.Event.Severity+" "+e.Event.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"critical critical", "error failure", "warning question", "error backlog of 3", "debug progress"}; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
