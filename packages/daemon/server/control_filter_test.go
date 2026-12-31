//go:build !js

package server

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// filterBench is a control center with one watched host, which the test speaks for. Its own ticker is stopped, so only the test moves the time.
type filterBench struct {
	t    *testing.T
	d    *Daemon
	c    *controlCenter
	h    *controlHost
	got  <-chan protocol.HookEvent
	seq  int64
	sent int64
}

func newFilterBench(t *testing.T, events string) *filterBench {
	t.Helper()
	d, cl, got := startControlCenter(t, events)
	c := d.control
	c.stop()
	h := &controlHost{id: "h", serverID: "srv-h", name: "alpha", online: true, ready: true, cli: cl, epoch: "one", followedSince: time.Now(), sessions: map[string]protocol.ControlSession{}}
	c.mu.Lock()
	c.hosts[h.id] = h
	c.rebuildHostServerIndexLocked()
	c.mu.Unlock()
	return &filterBench{t: t, d: d, c: c, h: h, got: got, sent: c.sender.Sequence()}
}

func (b *filterBench) set(name string, value any) {
	b.t.Helper()
	if _, err := b.d.cfgMgr.SetConfigValue("control_center."+name, value); err != nil {
		b.t.Fatal(err)
	}
}

func (b *filterBench) host(ev protocol.HookEvent) {
	b.seq++
	defer b.c.takeMerges()
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	b.c.applyLocked(b.h, protocol.ControlEvent{Epoch: "one", Sequence: b.seq, Event: ev})
}

func (b *filterBench) state(id, state string, since *time.Time) {
	b.host(protocol.HookEvent{Type: protocol.HookSessionState, Session: &protocol.HookSession{ID: id}, State: state, NeedsInputSince: since})
}

func (b *filterBench) load(level string) {
	b.host(protocol.HookEvent{Type: protocol.HookHostPressure, Host: &protocol.HookHost{Level: level}})
}

// check looks at h alone: the machine the test runs on may be short of anything.
func (b *filterBench) check(now time.Time) {
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	cfg := b.c.config()
	b.c.escalateLocked(b.h, cfg, now)
	b.c.stallLocked(b.h, cfg, now)
	b.c.pressureLocked(b.h, cfg, now)
}

// want compares the events sent since the last call. The sequence tells how many there are, so none has to be waited for in vain. What asks for somebody and what else is important go beside the rest, and the more severe of those that wait goes first. So only the order of events of one lane and severity is certain, and that of events about the same condition. The events are returned in that of want.
func (b *filterBench) want(what string, want ...string) []protocol.HookEvent {
	b.t.Helper()
	n := b.c.sender.Sequence()
	type sent struct {
		name string
		ev   protocol.HookEvent
		at   int
	}
	var got []string
	lanes := map[string][]sent{}
	for ; b.sent < n; b.sent++ {
		select {
		case ev := <-b.got:
			s := ev.Type
			switch {
			case ev.Session != nil:
				s += " " + ev.Session.ID
			case ev.Host != nil:
				s += " " + ev.Host.Level
			}
			lane := "rest " + ev.Severity
			switch {
			case ev.Asks():
				lane = "asking " + ev.Severity
			case ev.Important():
				lane = "urgent " + ev.Severity
			}
			got, lanes[lane] = append(got, s), append(lanes[lane], sent{s, ev, len(got)})
		case <-time.After(10 * time.Second):
			b.t.Fatalf("%s: an event did not arrive after %v", what, got)
		}
	}
	var evs []protocol.HookEvent
	conditions := map[string]int{}
	for _, name := range want {
		lane := ""
		for i, evs := range lanes {
			if len(evs) > 0 && evs[0].name == name && (lane == "" || evs[0].at < lanes[lane][0].at) {
				lane = i
			}
		}
		if lane == "" {
			break
		}
		next := lanes[lane][0]
		evs, lanes[lane] = append(evs, next.ev), lanes[lane][1:]
		if c := next.ev.Condition(); c != "" {
			if at, ok := conditions[c]; ok && next.at < at {
				b.t.Fatalf("%s: events %q, want %q", what, got, want)
			}
			conditions[c] = next.at
		}
	}
	if len(got) != len(want) || len(evs) != len(want) {
		b.t.Fatalf("%s: events %q, want %q", what, got, want)
	}
	return evs
}

// Without pressure_after a severe shortage is sent at once, and once however often it comes and goes.
func TestControlCenterSendsSeverePressureAtOnce(t *testing.T) {
	b := newFilterBench(t, "[host.pressure]")
	b.load(protocol.PressureWarning)
	b.want("a warning")
	b.load(protocol.PressureSevere)
	b.want("severe", "host.pressure severe")
	for range 5 {
		b.load(protocol.PressureNone)
		b.load(protocol.PressureSevere)
	}
	b.want("jitter")
	b.load(protocol.PressureNone)
	b.want("just over")
	b.check(time.Now().Add(6 * time.Minute))
	b.want("over for long", "host.pressure none")
	b.disk(protocol.PressureWarning)
	b.want("a low disk", "host.pressure warning")
	b.load(protocol.PressureSevere)
	b.want("a severe shortage of something else", "host.pressure severe")
}

func TestControlCenterSendsOnlySustainedPressure(t *testing.T) {
	b := newFilterBench(t, "[host.pressure]")
	b.set("pressure_after", "5m")
	now := time.Now()
	for range 20 {
		b.load(protocol.PressureWarning)
		b.load(protocol.PressureSevere)
		b.check(now.Add(4 * time.Minute))
		b.load(protocol.PressureNone)
	}
	b.check(now.Add(time.Hour))
	b.want("jitter")

	b.load(protocol.PressureSevere)
	b.check(now.Add(4 * time.Minute))
	b.want("severe for less than pressure_after")
	if h := b.c.status(t.Context()).Hosts[1]; h.Load == nil || h.Load.Level != protocol.PressureSevere {
		t.Fatalf("the status hides the pressure: %+v", h)
	}
	b.check(now.Add(6 * time.Minute))
	b.want("severe for pressure_after", "host.pressure severe")
	b.load(protocol.PressureSevere)
	b.load(protocol.PressureWarning)
	b.load(protocol.PressureSevere)
	b.check(now.Add(time.Hour))
	b.want("still severe")
	b.load(protocol.PressureNone)
	b.check(now.Add(time.Minute))
	b.want("a short relief")
	b.check(now.Add(6 * time.Minute))
	b.want("the end", "host.pressure none")

	b.set("pressure_after", "0")
	b.load(protocol.PressureWarning)
	b.want("a warning")
	b.set("pressure_level", "warning")
	b.load(protocol.PressureWarning)
	b.want("a warning once it is configured", "host.pressure warning")
}

func TestControlCenterLeavesOutWhatIsNoTransition(t *testing.T) {
	b := newFilterBench(t, "[session.state, session.idle, session.failed, session.question, pr.merged]")
	b.state("a", protocol.HookStateRunning, nil)
	b.want("the first state", "session.state a")
	b.state("a", protocol.HookStateRunning, nil)
	b.want("the same state")

	failed := func(continues bool) {
		b.host(protocol.HookEvent{Type: protocol.HookSessionFailed, Session: &protocol.HookSession{ID: "a"}, Turn: &protocol.HookTurn{ID: "t", Outcome: protocol.HookTurnFailed, Continues: continues}})
	}
	failed(true)
	b.want("a failure the session goes on after")
	failed(false)
	b.want("a failure", "session.failed a")

	since := time.Now()
	b.state("a", protocol.HookStateNeedsInput, &since)
	b.want("a question", "session.state a", "session.question a")
	later := since.Add(time.Second)
	b.state("a", protocol.HookStateNeedsInput, &later)
	b.want("the next request in the same state")
	b.state("a", protocol.HookStateDone, nil)
	if ev := b.want("the end", "session.state a", "session.resolved a")[0]; ev.State != protocol.HookStateDone {
		t.Errorf("state %q, want done", ev.State)
	}

	b.host(protocol.HookEvent{Type: protocol.HookPRMerged, Session: &protocol.HookSession{ID: "a"}})
	b.want("a merge without its pull request")
	b.host(protocol.HookEvent{Type: protocol.HookPRMerged, Session: &protocol.HookSession{ID: "a"}, PullRequest: &protocol.HookPullRequest{ChangeRequestRef: protocol.ChangeRequestRef{URL: "https://github.com/acme/widgets/pull/2", Number: 2}}})
	if ev := b.want("a merge", "pr.merged a")[0]; ev.PullRequest == nil || ev.PullRequest.Number != 2 || ev.HostName != "alpha" {
		t.Errorf("event = %+v", ev)
	}
}

// session.stuck does not depend on control_center.events, which here leaves it out.
func TestControlCenterEscalatesUnansweredSessions(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	start := time.Now().UTC().Truncate(time.Second)
	b.state("a", protocol.HookStateNeedsInput, &start)
	b.want("the question", "session.question a")
	b.check(start.Add(10*time.Minute - time.Second))
	b.want("before 10 minutes")
	b.check(start.Add(10 * time.Minute))
	if ev := b.want("after 10 minutes", "session.stuck a")[0]; ev.State != protocol.HookStateNeedsInput || ev.NeedsInputSince == nil || !ev.NeedsInputSince.Equal(start) || ev.HostName != "alpha" {
		t.Errorf("event = %+v", ev)
	}
	b.check(start.Add(5 * time.Hour))
	b.want("the same request again")

	// The next request has its own time, also when the session did not leave the state in between.
	next := start.Add(time.Hour)
	b.state("a", protocol.HookStateNeedsInput, &next)
	b.check(next.Add(9 * time.Minute))
	b.want("the next request, before its time")
	b.check(next.Add(10 * time.Minute))
	b.want("the next request", "session.stuck a")
	b.state("a", protocol.HookStateRunning, nil)
	b.check(next.Add(9 * time.Hour))
	b.want("an answered session", "session.resolved a")

	b.set("needs_input_after", "30m")
	b.state("a", protocol.HookStateNeedsInput, &start)
	b.want("a question", "session.question a")
	b.h.online = false
	b.check(start.Add(time.Hour))
	b.want("a host that is away")
	b.h.online = true
	b.check(start.Add(29 * time.Minute))
	b.want("before the configured time")
	b.check(start.Add(30 * time.Minute))
	b.want("the configured time", "session.stuck a")

	b.set("needs_input_after", "off")
	b.state("b", protocol.HookStateNeedsInput, &start)
	b.check(start.Add(9 * time.Hour))
	b.want("switched off", "session.question b")
}

func TestControlCenterShowsHowLongSessionsWait(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	old, fresh := time.Now().Add(-12*time.Minute), time.Now().Add(-2*time.Minute)
	b.state("fresh", protocol.HookStateNeedsInput, &fresh)
	b.state("old", protocol.HookStateNeedsInput, &old)
	b.c.mu.Lock()
	for _, id := range []string{"fresh", "old"} {
		s := b.h.sessions[id]
		s.Requests = []protocol.ControlNeed{{RequestID: "q-" + id, SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Since: *s.NeedsInputSince}}}
		b.h.sessions[id] = s
	}
	b.c.mu.Unlock()
	b.state("done", protocol.HookStateDone, nil)
	// A host of an earlier version does not say since when and has no answerable need.
	b.host(protocol.HookEvent{ID: "x", Type: protocol.HookSessionState, Time: fresh.Add(time.Minute), Session: &protocol.HookSession{ID: "older-host"}, State: protocol.HookStateNeedsInput})
	b.c.mu.Lock()
	b.h.setSessions([]protocol.ControlSession{b.h.sessions["fresh"], b.h.sessions["old"], b.h.sessions["done"], {HookSession: protocol.HookSession{ID: "older-host"}, State: protocol.HookStateNeedsInput}})
	b.c.mu.Unlock()

	list := b.c.digest(t.Context()).NeedsInput
	if len(list) != 2 || list[0].Session.ID != "old" || list[1].Session.ID != "fresh" {
		t.Fatalf("waiting = %+v", list)
	}
	if w := list[0]; !w.Stuck || w.AgeSeconds < 12*60 || w.AgeSeconds > 13*60 || list[1].Stuck {
		t.Errorf("waiting = %+v", list)
	}
	st := b.c.status(t.Context())
	if len(st.NeedsInput) != 2 || !slices.ContainsFunc(st.Hosts[1].Sessions, func(s protocol.ControlSession) bool { return s.ID == "done" && s.State == protocol.HookStateDone }) {
		t.Errorf("status = %+v", st)
	}
}

func TestControlCenterLeavesOutADigestWithoutNews(t *testing.T) {
	b := newFilterBench(t, "[host.offline]")
	b.set("needs_input_after", "off")
	b.state("a", protocol.HookStateRunning, nil)
	now := time.Now()
	b.c.tick(now)
	hour := func(what string, want ...string) {
		t.Helper()
		now = now.Add(time.Hour)
		b.c.tick(now)
		b.want(what, want...)
	}
	const digest = protocol.HookControlDigest
	hour("the first digest", digest)
	b.load(protocol.PressureWarning)
	hour("only the load changed")
	b.state("a", protocol.HookStateDone, nil)
	hour("a session is done", digest)
	hour("nothing changed")
	b.set("digest_unchanged", true)
	hour("digest_unchanged", digest)
	b.set("digest_unchanged", false)
	since := time.Now()
	b.state("a", protocol.HookStateNeedsInput, &since)
	b.c.mu.Lock()
	s := b.h.sessions["a"]
	s.Requests = []protocol.ControlNeed{{RequestID: "q-a", SessionNeed: protocol.SessionNeed{Kind: protocol.NeedInput, Since: since}}}
	b.h.sessions["a"] = s
	b.c.mu.Unlock()
	hour("a session waits", digest)
	hour("it still waits", digest)
}

// A daemon tells the control centers, and not its own webhook, when a session in the state needs_input waits for another request than before.
func TestNextRequestRestartsTheWait(t *testing.T) {
	d, _, got := startControlCenter(t, "[session.state, session.question]")
	id := runTurn(t, d, "ask me a question")
	nextControlEvent(t, got, "the question", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionQuestion && ev.Session.ID == id
	})
	old := time.Now().Add(-time.Hour).UTC()
	h := d.eventHooks
	h.mu.Lock()
	s := h.sessions[id]
	asked := *s.NeedsInputSince
	s.NeedsInputSince = &old
	h.sessions[id] = s
	h.mu.Unlock()
	d.control.mu.Lock()
	d.control.local.sessions[id] = s
	d.control.mu.Unlock()
	webhook, center := h.sender.Sequence(), d.control.sender.Sequence()
	h.sessionChanged(id, false)
	list := d.control.digest(t.Context()).NeedsInput
	if len(list) != 1 || !list[0].Since.Equal(asked) || list[0].Stuck {
		t.Errorf("waiting = %+v, want since %s", list, asked)
	}
	if h.sender.Sequence() != webhook || d.control.sender.Sequence() != center {
		t.Error("the unchanged state was sent")
	}
}

// Two sessions link the pull request, and only the one that opened it hears of the merge, once.
func TestMergedPullRequestIsReportedOnce(t *testing.T) {
	d, _, got := startControlCenter(t, "[pr.merged]")
	link := func(url, origin string) string {
		t.Helper()
		ref, ok := protocol.ParseChangeRequestURL(url)
		if !ok {
			t.Fatal(url)
		}
		snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.store.SaveSessionPRRef(protocol.SessionPRRef{SessionID: snap.ID, Origin: origin, FirstSeenAt: time.Now(), ChangeRequestRef: ref, Status: &protocol.ChangeRequestStatus{State: "open", HeadSha: "a1"}}); err != nil {
			t.Fatal(err)
		}
		return snap.ID
	}
	const own, other = "https://github.com/acme/widgets/pull/2", "https://github.com/acme/widgets/pull/3"
	link(own, protocol.SessionPRRefMentioned)
	id := link(own, protocol.SessionPRRefCreated)
	link(other, protocol.SessionPRRefMentioned)
	d.cr.applyPRRefStatus(own, protocol.ChangeRequestStatus{State: "open", HeadSha: "b2"}, nil)
	d.cr.noteMerged(other)
	d.cr.noteMerged(own)
	d.cr.applyPRRefStatus(own, protocol.ChangeRequestStatus{State: protocol.PRChangeMerged, HeadSha: "b2", ChecksState: "passed"}, nil)
	if n := d.control.sender.Sequence(); n != 1 {
		t.Fatalf("%d events, want one", n)
	}
	if ev := nextControlEvent(t, got, "the merge", func(protocol.HookEvent) bool { return true }); ev.Type != protocol.HookPRMerged || ev.Session.ID != id || ev.PullRequest.URL != own {
		t.Errorf("event = %+v", ev)
	}
	refs, err := d.store.ListSessionPRRefs(id)
	if err != nil || len(refs) != 1 || refs[0].Status.State != protocol.PRChangeMerged || refs[0].Status.HeadSha != "b2" {
		t.Errorf("refs = %+v, %v", refs, err)
	}
}
