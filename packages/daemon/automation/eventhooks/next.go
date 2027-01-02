//go:build !js

package eventhooks

import (
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Next returns the event to work on now among bodies, which wait in the order of their arrival, and which of them that takes: one of them, or the summary of all that got too old. The rules are those of a Follower.
func Next(bodies [][]byte, now time.Time) ([]byte, []int, error) {
	f := Follower{waiting: make([]waitingEvent, len(bodies))}
	for i, body := range bodies {
		head, _ := parseEventHeadBytes(body)
		f.waiting[i].ev = readEvent(head, body)
	}
	ev, taken, err := f.choose(now)
	return ev.Body, taken, err
}

// News is what a reader has not read.
type News struct {
	// Oldest is when the first of it happened; zero without any.
	Oldest time.Time
	// Asks says that a session in it waits for an answer.
	Asks bool
	// Conflict says that a pull request in it cannot be merged without solving conflicts, by all that is in it.
	Conflict bool
}

// OpenPeek is a Follower that only looks at what the reader of cursor has not read (News): it takes no lock and writes nothing. With feed it reads that instead of the file at path. The cursor has to exist.
func OpenPeek(path, cursor string, feed *Feed) (*Follower, error) {
	seen, err := newSeenEvents()
	if err != nil {
		return nil, err
	}
	f := &Follower{path: path, cursor: cursor, feed: feed, seen: seen}
	if err := f.resume(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// News reads on and says what the reader of the cursor has not read.
func (f *Follower) News() (News, error) {
	if _, err := f.take(); err != nil {
		return News{}, err
	}
	var n News
	open, conflicts := map[string]bool{}, map[string]bool{}
	for i := range f.waiting {
		if f.waiting[i].done {
			continue
		}
		ev := &f.waiting[i].ev.Event
		if n.Oldest.IsZero() || ev.Time.Before(n.Oldest) {
			n.Oldest = ev.Time
		}
		switch {
		case ev.Backlog != nil:
			n.Asks = n.Asks || len(ev.Backlog.Waiting) > 0
		case endsWait(ev):
			delete(open, waitKey(ev))
		case asksIn(ev):
			open[waitKey(ev)] = true
		case ev.PullRequest != nil:
			switch ev.Type {
			case protocol.HookPRConflict:
				conflicts[ev.PullRequest.URL] = true
			case protocol.HookPRConflictSolved, protocol.HookPRMerged, protocol.HookPRClosed:
				delete(conflicts, ev.PullRequest.URL)
			}
		}
	}
	n.Asks = n.Asks || len(open) > 0
	n.Conflict = len(conflicts) > 0
	return n, nil
}

// CaughtUp reports whether all that had happened when the reader began was read, so that the next Poll hands it on.
func (f *Follower) CaughtUp() bool {
	if f.feed == nil {
		return true
	}
	f.feed.mu.Lock()
	defer f.feed.mu.Unlock()
	return f.feed.caughtUp
}

// readEvent reads the event in body, whose head is known.
func readEvent(head eventHead, body []byte) FollowedEvent {
	ev := protocol.HookEvent{}
	if err := jsonv2.Unmarshal(body, &ev, eventJSONUnmarshalOpts); err != nil {
		// A newer Kaji may give a field another form. What every event has is enough to hand it on.
		ev = protocol.HookEvent{ID: head.ID, Type: head.Type, Time: head.Time, ServerID: head.ServerID}
		_ = jsonv2.Unmarshal(body, &struct{ Severity *string }{&ev.Severity}, eventJSONUnmarshalOpts)
	}
	if ev.Severity == "" {
		ev.Severity = ev.Level()
	}
	return FollowedEvent{ev, body}
}
