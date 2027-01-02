//go:build !js

package eventhooks

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A queue of a day hands out the new question first and then one summary of the rest.
func TestNextOfAQueueOfYesterday(t *testing.T) {
	now := time.Now().UTC()
	var queue [][]byte
	for _, ev := range append(dayOld(now), wait("fresh", protocol.HookSessionQuestion, "fresh", now, now)) {
		b, _ := json.Marshal(ev)
		queue = append(queue, b)
	}
	first, taken, err := Next(queue, now)
	if err != nil || len(taken) != 1 || taken[0] != len(queue)-1 {
		t.Fatalf("first took %v: %v", taken, err)
	}
	second, taken, err := Next(queue[:len(queue)-1], now)
	if err != nil || len(taken) != len(queue)-1 {
		t.Fatalf("second took %d of %d: %v", len(taken), len(queue)-1, err)
	}
	var got [2]protocol.HookEvent
	for i, b := range [][]byte{first, second} {
		if err := json.Unmarshal(b, &got[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got[0].ID != "fresh" || got[1].Backlog == nil || got[1].Backlog.Count != len(queue)-1 || len(got[1].Backlog.Waiting) != 1 || got[1].Backlog.Waiting[0].Session != "open" {
		t.Errorf("got %+v", got)
	}
}

// A conflict of a pull request is news that cannot wait until it is solved or the pull request is gone, each pull request by itself.
func TestNewsOfAConflict(t *testing.T) {
	now := time.Now().UTC()
	event := func(typ, url string) waitingEvent {
		return waitingEvent{ev: FollowedEvent{Event: protocol.HookEvent{Type: typ, Time: now, PullRequest: &protocol.HookPullRequest{URL: url}}}}
	}
	conflict := event(protocol.HookPRConflict, "a")
	for _, c := range []struct {
		name string
		then []waitingEvent
		want bool
	}{
		{"alone", nil, true},
		{"solved", []waitingEvent{event(protocol.HookPRConflictSolved, "a")}, false},
		{"merged", []waitingEvent{event(protocol.HookPRMerged, "a")}, false},
		{"closed", []waitingEvent{event(protocol.HookPRClosed, "a")}, false},
		{"another solved", []waitingEvent{event(protocol.HookPRConflictSolved, "b")}, true},
		{"back again", []waitingEvent{event(protocol.HookPRConflictSolved, "a"), conflict}, true},
		{"behind", []waitingEvent{event(protocol.HookPRBehind, "a")}, true},
	} {
		path := filepath.Join(t.TempDir(), "events.jsonl")
		f := openFollower(t, path)
		f.waiting = append([]waitingEvent{conflict}, c.then...)
		if n, err := f.News(); err != nil || n.Conflict != c.want || n.Asks {
			t.Errorf("%s: %+v, %v", c.name, n, err)
		}
	}
}

// A peek says what the reader of a cursor has not read, and leaves that to the reader.
func TestPeekLeavesTheNewsToTheReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r, f, now := openReceiver(t, path, ""), openFollower(t, path), time.Now().UTC()
	// The reader holds the lock of its cursor, which a peek does not need.
	peek, err := OpenPeek(path, f.cursor, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peek.Close)
	check := func(what string, oldest time.Time, asks bool) {
		t.Helper()
		if n, err := peek.News(); err != nil || !n.Oldest.Equal(oldest) || n.Asks != asks {
			t.Errorf("%s: %+v, %v", what, n, err)
		}
	}
	send := func(ev protocol.HookEvent) {
		t.Helper()
		b, _ := json.Marshal(ev)
		if code := post(r, string(b), nil); code != 200 {
			t.Fatal(code)
		}
	}
	check("nothing", time.Time{}, false)
	send(failure("failed", now))
	check("a failure", now, false)
	send(wait("asked", protocol.HookSessionQuestion, "s", now.Add(time.Second), now))
	check("a question", now, true)
	send(wait("answered", protocol.HookSessionResolved, "s", now.Add(2*time.Second), now))
	check("an answered question", now, false)
	read := 0
	if err := f.Poll(now, func(FollowedEvent) error { read++; return nil }); err != nil || read != 3 {
		t.Errorf("the reader got %d events: %v", read, err)
	}
}
