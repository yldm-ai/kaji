//go:build !js

package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// asks has a session of f wait for an answer.
func (f *fleetDaemon) asks(id string) {
	now := time.Now().UTC()
	s := protocol.ControlSession{HookSession: protocol.HookSession{ID: id, Title: id}, State: protocol.HookStateNeedsInput, NeedsInputSince: &now, Requests: []protocol.ControlNeed{ask(id, "Which one?", now)}}
	h := f.eventHooks
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[id] = s
	h.record(protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: s.State, PreviousState: protocol.HookStateRunning, NeedsInputSince: &now, Needs: s.AllNeeds()}, false)
}

// feedReader reads the events of the control computer through one daemon, as kaji control follow does.
type feedReader struct {
	t      *testing.T
	mu     sync.Mutex
	asked  map[string]int
	events map[string]int
}

func (r *feedReader) follow(d *fleetDaemon, cursor string) (stop func()) {
	r.t.Helper()
	feed := &eventhooks.Feed{Ask: d.cl.ControlEvents}
	f, err := eventhooks.OpenFeedFollower(feed, cursor)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(r.t.Context())
	var running sync.WaitGroup
	running.Go(func() { feed.Run(ctx) })
	running.Go(func() {
		for ctx.Err() == nil {
			if err := f.Poll(time.Now(), func(e eventhooks.FollowedEvent) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.events[e.Event.ID]++
				if e.Event.Type == protocol.HookSessionQuestion {
					r.asked[e.Event.Session.ID]++
				}
				return nil
			}); err != nil {
				r.t.Error(err)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return func() { cancel(); running.Wait(); f.Close() }
}

func (r *feedReader) wait(within time.Duration, id string) {
	r.t.Helper()
	waitFor(r.t, within, "the question of "+id, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.asked[id] > 0
	})
}

// A reader hears of a question within seconds, wherever it runs and whichever computer has the control, also of those that were asked while no computer had it. No computer has a webhook here.
func TestReadersFollowTheControlComputer(t *testing.T) {
	d := startFleet(t, 3)
	d[0].add(t, "b", d[1])
	d[0].add(t, "c", d[2])
	wantMesh(t, d...)
	follows := func(control *fleetDaemon, others ...*fleetDaemon) {
		t.Helper()
		waitFor(t, 30*time.Second, "the control computer to watch the others", func() bool {
			for _, o := range others {
				if _, _, err := o.controlLink(); err != nil || o.conn.fleet.Control() != control.ServerID() {
					return false
				}
			}
			control.control.mu.Lock()
			defer control.control.mu.Unlock()
			ready := 0
			for _, h := range control.control.hosts {
				if h.ready {
					ready++
				}
			}
			return control.control.enabled && ready >= len(others)
		})
	}
	if _, err := d[0].cl.ControlPromote(t.Context()); err != nil {
		t.Fatal(err)
	}
	follows(d[0], d[1], d[2])

	cursor := filepath.Join(t.TempDir(), "cursor")
	r := &feedReader{t: t, asked: map[string]int{}, events: map[string]int{}}
	stop := r.follow(d[2], cursor)
	waitFor(t, 10*time.Second, "the reader", func() bool { return d[0].control.journal.ReadSince(time.Minute) })
	time.Sleep(200 * time.Millisecond)
	d[1].asks("first")
	r.wait(5*time.Second, "first")

	d[0].Close()
	for i := range 6 {
		d[1+i%2].asks(fmt.Sprint("meanwhile", i))
	}
	if _, err := d[1].cl.ControlPromote(t.Context()); err != nil {
		t.Fatal(err)
	}
	follows(d[1], d[2])
	for i := range 6 {
		r.wait(20*time.Second, fmt.Sprint("meanwhile", i))
	}
	d[2].asks("after")
	r.wait(5*time.Second, "after")

	// What is asked while the reader is away waits for it.
	stop()
	d[1].asks("away")
	stop = r.follow(d[2], cursor)
	r.wait(5*time.Second, "away")

	// The former control computer comes back without the role and passes a reader on.
	d[0].start(t)
	follows(d[1], d[0], d[2])
	stop()
	stop = r.follow(d[0], cursor)
	d[2].asks("last")
	r.wait(5*time.Second, "last")
	stop()
	for id, n := range r.events {
		if n != 1 {
			t.Errorf("event %s was handed on %d times", id, n)
		}
	}
	if len(r.asked) != 10 {
		t.Errorf("asked %v", r.asked)
	}
}
