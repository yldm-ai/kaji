//go:build !js

package server

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ask(id, text string, since time.Time) protocol.ControlNeed {
	return protocol.ControlNeed{SessionNeed: protocol.SessionNeed{Kind: protocol.NeedDecision, Text: text, Since: since}, RequestID: id, Request: &protocol.ControlRequest{Questions: []protocol.SessionQuestionItem{{Question: text}}}}
}

func (b *filterBench) asks(id string, needs ...protocol.ControlNeed) {
	b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &protocol.HookSession{ID: id}, State: protocol.HookStateNeedsInput, NeedsInputSince: &needs[0].Since, Needs: needs})
}

// A wait is told at once, each further question too, again after 10 minutes, and once when it is over, whatever control_center.events lists.
func TestControlCenterTellsAWaitFromBeginningToEnd(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	one, two := ask("q1", "Which database?", start), ask("q2", "Which region?", start.Add(30*time.Second))
	b.state("a", protocol.HookStateRunning, nil)
	b.want("work")
	b.asks("a", one)
	ev := b.want("the question", "session.question a")[0]
	if len(ev.Needs) != 1 || ev.Needs[0].Text != "Which database?" || ev.Needs[0].RequestID != "q1" || ev.Needs[0].AgeSeconds < 60 || ev.Needs[0].Commands == nil || ev.HostName != "alpha" || ev.ServerID != "srv-h" {
		t.Errorf("question = %+v", ev)
	}
	b.asks("a", one)
	b.want("the same again")
	b.asks("a", one, two)
	if ev = b.want("a second question", "session.question a")[0]; len(ev.Needs) != 2 || ev.Needs[1].Text != "Which region?" {
		t.Errorf("second question = %+v", ev)
	}
	b.asks("a", two)
	b.want("one of two answered")
	b.check(start.Add(11 * time.Minute))
	b.want("10 minutes", "session.stuck a")
	b.state("a", protocol.HookStateRunning, nil)
	ev = b.want("the answer", "session.resolved a")[0]
	if ev.State != protocol.HookStateRunning || ev.PreviousState != protocol.HookStateNeedsInput || !ev.NeedsInputSince.Equal(start) || len(ev.Needs) != 2 || ev.Needs[0].Commands != nil || ev.Needs[0].Request != nil || ev.HostName != "alpha" {
		t.Errorf("resolved = %+v", ev)
	}
	b.state("a", protocol.HookStateDone, nil)
	b.want("resolved is sent once")

	b.asks("a", ask("q3", "Again?", start))
	b.state("a", protocol.HookStateArchived, nil)
	if ev = b.want("archived while it waits", "session.question a", "session.resolved a")[1]; ev.State != protocol.HookStateArchived {
		t.Errorf("resolved = %+v", ev)
	}
}

// A session that came to a stop waits for a reply as well.
func TestControlCenterTellsAStopFromBeginningToEnd(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	b.set("no_progress_after", "off")
	b.h.followedSince = time.Now().Add(-time.Hour)
	b.state("a", protocol.HookStateRunning, nil)
	b.state("a", protocol.HookStateWaitingInput, nil)
	since := b.want("the stop", "session.question a")[0].NeedsInputSince
	if since == nil {
		t.Fatal("no time")
	}
	b.check(since.Add(9 * time.Minute))
	b.want("before 10 minutes")
	b.check(since.Add(10 * time.Minute))
	b.want("after 10 minutes", "session.stuck a")
	b.check(since.Add(time.Hour))
	b.want("once")
	b.state("a", protocol.HookStateRunning, nil)
	b.want("the reply", "session.resolved a")
}

// What was answered while the link of the host was down is told once it is back.
func TestControlCenterTellsTheEndAfterALostLink(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	start := time.Now().UTC().Truncate(time.Second)
	b.asks("a", ask("q1", "Which database?", start))
	b.asks("b", ask("q2", "Which region?", start))
	b.asks("c", ask("q3", "Which name?", start))
	b.want("the questions", "session.question a", "session.question b", "session.question c")
	b.c.watching(b.h, b.h.cli, protocol.ControlWatchResponse{Epoch: "two", Sequence: 1, Sessions: []protocol.ControlSession{
		{HookSession: protocol.HookSession{ID: "a"}, State: protocol.HookStateRunning},
		{HookSession: protocol.HookSession{ID: "b"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &start, Requests: []protocol.ControlNeed{ask("q2", "Which region?", start), ask("q4", "Which size?", start)}},
	}})
	b.want("the link is back", "session.resolved a", "session.question b", "session.resolved c")
}

// A routine ask that came while the link of the host was down is answered like any other, so nobody is asked first.
func TestRoutineAskFromALostLinkIsHeldBack(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second)
	who := protocol.HookSession{ID: "a", Dispatched: true}
	said := &protocol.SessionProgress{Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "Should I push?", Since: start, Routine: true}}}
	now := protocol.ControlSession{HookSession: who, State: protocol.HookStateNeedsInput, NeedsInputSince: &start, Progress: said}
	for name, res := range map[string]protocol.ControlWatchResponse{
		"its events":   {Epoch: "one", Sequence: 2, Resumed: true, Sessions: []protocol.ControlSession{now}, Missed: []protocol.ControlEvent{{Epoch: "one", Sequence: 2, Event: protocol.HookEvent{Type: protocol.HookSessionState, Session: &who, State: now.State, PreviousState: protocol.HookStateRunning, NeedsInputSince: &start, Needs: now.AllNeeds(), Progress: said}}}},
		"its sessions": {Epoch: "two", Sequence: 1, Sessions: []protocol.ControlSession{now}},
	} {
		t.Run("from "+name, func(t *testing.T) {
			b := newFilterBench(t, "[session.question]")
			b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &who, State: protocol.HookStateRunning})
			b.c.mu.Lock()
			b.h.ready = false // as hostsChanged leaves it when the link is back
			b.c.mu.Unlock()
			b.c.watching(b.h, b.h.cli, res)
			b.want("the link is back")
			b.c.mu.Lock()
			defer b.c.mu.Unlock()
			if !b.c.answersLocked(b.h, b.c.config(), b.h.sessions["a"], time.Now()) {
				t.Error("the center does not answer it either")
			}
		})
	}
}

// The end of a wait that a restart of the control center interrupts is told too, by a real daemon and to a real reader.
func TestAnswerReachesTheReaderOverARestart(t *testing.T) {
	recv := newReceiverBench(t)
	home := t.TempDir()
	writeFile(t, home, "config.yaml", "control_center:\n  enabled: true\n  webhook_url: "+recv.url+"\n")
	d := startMockDaemon(t, home, "127.0.0.1:0")
	f, err := eventhooks.OpenFollower(recv.path, recv.path+".cursor")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	var got []protocol.HookEvent
	read := func(typ, id string) (ev protocol.HookEvent) {
		t.Helper()
		waitFor(t, 40*time.Second, typ, func() bool {
			if err := f.Poll(time.Now(), func(e eventhooks.FollowedEvent) error { got = append(got, e.Event); return nil }); err != nil {
				t.Fatal(err)
			}
			for _, e := range got {
				if e.Type == typ && e.Session != nil && e.Session.ID == id {
					ev = e
					return true
				}
			}
			return false
		})
		return ev
	}
	id := runTurn(t, d, "ask me a question")
	if ev := read(protocol.HookSessionQuestion, id); len(ev.Needs) == 0 || ev.Needs[0].Text == "" || ev.Needs[0].Commands == nil {
		t.Errorf("question = %+v", ev)
	}
	answered := time.Now()
	snap, _ := d.sessions.Get(id)
	answers := map[string]string{}
	for _, q := range snap.PendingQuestions[0].Questions {
		answers[cmp.Or(q.Header, q.Question)] = q.Options[0].Label
	}
	if err := d.sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: snap.PendingQuestions[0].ID, Answers: answers}); err != nil {
		t.Fatal(err)
	}
	ev := read(protocol.HookSessionResolved, id)
	if took := time.Since(answered); took > 5*time.Second || ev.PreviousState != protocol.HookStateNeedsInput || len(ev.Needs) == 0 {
		t.Errorf("resolved after %s: %+v", took, ev)
	}

	id = runTurn(t, d, "ask me a question")
	read(protocol.HookSessionQuestion, id)
	d.Close()
	d = startMockDaemon(t, home, "127.0.0.1:0")
	if snap, _ := d.sessions.Get(id); len(snap.PendingQuestions) != 0 {
		t.Fatal("the question outlived the restart, so this test needs another end for it")
	}
	read(protocol.HookSessionResolved, id)
}

// A laptop that slept for a day tells what its sessions wait for now, at once and with the time they asked, and nothing of what was asked and answered in between.
func TestHostThatWasAwayForADayTellsWhatIsNow(t *testing.T) {
	b := newFilterBench(t, "[session.question, session.failed, host.pressure]")
	b.state("open", protocol.HookStateRunning, nil)
	b.state("answered", protocol.HookStateRunning, nil)
	b.c.mu.Lock()
	epoch, seq := b.h.epoch, b.h.seq
	b.h.ready = false // as hostsChanged leaves it when the link is back
	b.c.mu.Unlock()
	old := time.Now().UTC().Add(-25 * time.Hour).Truncate(time.Second)
	res := protocol.ControlWatchResponse{Epoch: epoch, Resumed: true, Sessions: []protocol.ControlSession{
		{HookSession: protocol.HookSession{ID: "open"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &old, Requests: []protocol.ControlNeed{ask("q1", "Which color?", old)}},
		{HookSession: protocol.HookSession{ID: "answered"}, State: protocol.HookStateRunning},
	}}
	miss := func(ev protocol.HookEvent) {
		seq++
		ev.ID, ev.Time = "missed", old
		res.Missed = append(res.Missed, protocol.ControlEvent{Epoch: epoch, Sequence: seq, Event: ev})
	}
	for _, id := range []string{"open", "answered"} {
		who := protocol.HookSession{ID: id}
		miss(protocol.HookEvent{Type: protocol.HookSessionState, Session: &who, State: protocol.HookStateNeedsInput, PreviousState: protocol.HookStateRunning, NeedsInputSince: &old, Needs: []protocol.ControlNeed{ask("q-"+id, "Which color?", old)}})
	}
	who := protocol.HookSession{ID: "answered"}
	miss(protocol.HookEvent{Type: protocol.HookSessionFailed, Session: &who, State: protocol.HookStateRunning})
	miss(protocol.HookEvent{Type: protocol.HookSessionState, Session: &who, State: protocol.HookStateRunning, PreviousState: protocol.HookStateNeedsInput})
	miss(protocol.HookEvent{Type: protocol.HookHostPressure, Host: &protocol.HookHost{Level: protocol.PressureSevere}})
	res.Sequence = seq
	b.c.watching(b.h, b.h.cli, res)
	ev := b.want("the link is back", "session.question open")[0]
	if time.Since(ev.Time) > time.Minute || ev.NeedsInputSince == nil || !ev.NeedsInputSince.Equal(old) || len(ev.Needs) != 1 || ev.Needs[0].AgeSeconds < 25*3600 {
		t.Errorf("question = %+v", ev)
	}
	b.c.mu.Lock()
	at := b.h.seq
	b.c.mu.Unlock()
	if at != seq {
		t.Errorf("goes on after %d, want %d", at, seq)
	}
}

// What the webhook could not deliver for half an hour is told as it stands now: a question that is still open as news, and one that was answered not at all. While the host is away nobody knows.
func TestAnOldQuestionIsToldAsItStands(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	since := time.Now().UTC().Add(-18 * time.Hour).Truncate(time.Second)
	b.asks("a", ask("q1", "Which database?", since), ask("q2", "Which region?", since.Add(time.Minute)))
	b.want("the question", "session.question a")
	old := protocol.HookEvent{ID: "old", Type: protocol.HookSessionPermission, Time: since, ServerID: "srv-h", Session: &protocol.HookSession{ID: "a"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &since}
	online := func(on bool) {
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		b.h.online = on
	}
	stands := func(what string, ev protocol.HookEvent, want eventhooks.Standing) protocol.HookEvent {
		t.Helper()
		next, got := b.d.standingFleetWait(ev)
		if got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
		return next
	}
	ev := stands("open", old, eventhooks.StandingOpen)
	if ev.ID == "old" || ev.Type != protocol.HookSessionQuestion || time.Since(ev.Time) > time.Minute || !ev.NeedsInputSince.Equal(since) || len(ev.Needs) != 2 || ev.Needs[0].AgeSeconds < 18*3600 || ev.Needs[0].Commands == nil || ev.HostName != "alpha" {
		t.Errorf("got %+v", ev)
	}
	online(false)
	stands("away", old, eventhooks.StandingUnknown)
	online(true)
	b.state("a", protocol.HookStateRunning, nil)
	stands("answered", old, eventhooks.StandingOver)
	gone := old
	gone.ServerID = "srv-removed"
	stands("of a removed host", gone, eventhooks.StandingOver)
}

// A host that is removed, such as a cloud node that is destroyed, sends no more events, so the center ends the waits there. They would stay open forever for everyone who reads the events.
func TestRemovedHostEndsItsWaits(t *testing.T) {
	since := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	asked := func(t *testing.T) *filterBench {
		b := newFilterBench(t, "[session.question]")
		b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &protocol.HookSession{ID: "a", Title: "Move the database"}, State: protocol.HookStateNeedsInput, NeedsInputSince: &since, Needs: []protocol.ControlNeed{ask("q1", "Which database?", since)}})
		b.want("the question", "session.question a")
		return b
	}
	ended := func(t *testing.T, b *filterBench) {
		t.Helper()
		ev := b.want("the host is gone", "session.resolved a")[0]
		if ev.ServerID != "srv-h" || ev.HostName != "alpha" || ev.State != protocol.HookStateArchived || ev.Session.Title != "Move the database" || ev.NeedsInputSince == nil || !ev.NeedsInputSince.Equal(since) {
			t.Errorf("end = %+v of %+v", ev, ev.Session)
		}
		b.c.hostsChanged()
		b.want("once")
	}
	t.Run("while the center runs", func(t *testing.T) {
		b := asked(t)
		b.c.hostsChanged()
		ended(t, b)
	})
	t.Run("while the center is down", func(t *testing.T) {
		b := asked(t)
		b.c.saveState()
		raw, err := os.ReadFile(b.c.stateFile())
		if err != nil {
			t.Fatal(err)
		}
		var st savedControlState
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		delete(st.Hosts, "")
		b.c.mu.Lock()
		delete(b.c.hosts, b.h.id)
		b.c.saved = st.Hosts
		b.c.mu.Unlock()
		b.c.hostsChanged()
		ended(t, b)
	})
	t.Run("not when it has another address", func(t *testing.T) {
		b := asked(t)
		if _, err := b.d.hub.AddHost(protocol.ConnectedHost{ID: "h2", ServerID: "srv-h", Name: "alpha", URL: "ws://127.0.0.1:1/ws"}); err != nil {
			t.Fatal(err)
		}
		b.c.hostsChanged()
		b.want("the other address")
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		if h := b.c.hosts["h2"]; h == nil || !h.told["a"].Since.Equal(since) {
			t.Errorf("host = %+v", h)
		}
	})
	t.Run("not when the setting is turned off", func(t *testing.T) {
		b := asked(t)
		b.set("enabled", false)
		b.c.hostsChanged()
		at := b.c.journal.Read(t.Context(), protocol.ControlEventsRequest{}, 0)
		kept := b.c.journal.Read(t.Context(), protocol.ControlEventsRequest{Stream: at.Stream}, 0).Events
		if len(kept) == 0 || slices.ContainsFunc(kept, func(e protocol.ControlJournalEvent) bool {
			return strings.Contains(string(e.Event), protocol.HookSessionResolved)
		}) {
			t.Errorf("events = %+v", kept)
		}
	})
}
