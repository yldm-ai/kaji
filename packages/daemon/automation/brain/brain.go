// Package brain decides what the control computer does about the work of the fleet: whom it answers, what it has repaired and checked, and what it leaves to a person. It only looks at a View and remembers what was tried; the daemon carries the steps out (server/brain.go).
//
// Note: why rules choose and a model without tools only words the answers, see .agents/notes/implemented/feature/2027-01-02-the-control-center-has-a-brain.md.
package brain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// grace leaves the standing policy and a person who is there the time to answer first.
	grace = 2 * time.Minute
	// routineGrace is for asks that the standing policy answers; the brain takes them when it did not.
	routineGrace = 10 * time.Minute
	// settled is how long a task has been In Review before it is checked: who gave it out may be about to.
	settled = 5 * time.Minute
	// rolledOutWithin is how long a merged change may take to reach the hosts before it is checked without that.
	rolledOutWithin = 6 * time.Hour
	// nudgedWithin is how old a session may be that stopped halfway and is asked about it.
	nudgedWithin = 24 * time.Hour
	// A session that was written to recentMost times within recentWithin does not get on by being told more.
	recentWithin = 6 * time.Hour
	recentMost   = 5
	// batch is how many tasks one session checks.
	batch = 4
	// lostAfter is how long the session of a worker may be out of sight before its place is free again.
	lostAfter = 30 * time.Minute
	// rejectedMost is how many checks a task may fail before a person looks at it.
	rejectedMost = 3
	// keptFor is how long the memory keeps what is over.
	keptFor = 24 * time.Hour
	maxLog  = 200
)

// Kinds of Step.
const (
	Ask     = "ask"     // a model decides what the session is answered
	Tell    = "tell"    // Text goes to the session
	Repair  = "repair"  // a new session repairs what Text says
	Check   = "check"   // a new session checks Tasks
	Archive = "archive" // the session is a duplicate, or one of the brain that is done
	PutAway = "putaway" // the card is a duplicate
	Succeed = "succeed" // another agent goes on in the directory of a session that fails
	Grow    = "grow"    // the cloud pool is asked for a node
	Settle  = "settle"  // what a session of the brain found or repaired goes on the task board
	Leave   = "leave"   // a person has to see to it
)

// Session is what the brain knows of a session.
type Session struct {
	protocol.ControlSessionReport
	// Dispatched says that the session was given its work. The brain leaves the others to the person who talks to them.
	Dispatched bool
	// Cut says that a restart cut its prompt off.
	Cut bool
	// Prompt is what it was asked to do, and TaskID and StartedAt are those of its task.
	Prompt, TaskID string
	StartedAt      time.Time
	// Alike says that it may have the same prompt as another session on purpose, as in an arena or a swarm.
	Alike bool
}

// Pull is an open pull request of a session.
type Pull struct {
	protocol.ChangeRequestRef
	Title, HeadSHA string
	Draft          bool
	Conflict       bool
	// ServerID and SessionID name the session that opened it, if one is known.
	ServerID, SessionID string
}

// Host is a computer that can take work.
type Host struct {
	Name     string
	Online   bool
	Pressure string
	// Slots is how many sessions it can start now.
	Slots int
}

// View is the fleet at one moment.
type View struct {
	Now      time.Time
	Sessions []Session
	// Tasks are those on the task board.
	Tasks   []protocol.TaskRecord
	Pulls   []Pull
	Hosts   []Host
	Rollout *protocol.HookRollout
}

// Step is one thing to do.
type Step struct {
	Kind string
	// Case names what it is about in the memory, and Print the state that it is in: the tries of another state do not count.
	Case, Print  string
	Subject, Why string
	Text         string
	Session      *Session
	Tasks        []protocol.TaskRecord
	Repo         string
	PR           int
	// Heads has the commits of the open pull requests that are checked, by URL.
	Heads map[string]string
	// From is the ID of the session whose work a new one goes on with.
	From string
	// Avoid is the serverId of the host that could not do it.
	Avoid string
	// OS is what the computer of a new session has to run, if that matters.
	OS string
}

type planner struct {
	v     View
	m     *Memory
	cfg   protocol.BrainConfig
	steps []Step
	byID  map[[2]string]*Session
	pulls map[string]*Pull
	// slots is how many more sessions may be started.
	slots int
}

// Plan looks at v and returns what to do, the most urgent first. It notes in m what is still open, and the daemon notes there what it tried.
func Plan(v View, m *Memory, cfg protocol.BrainConfig) []Step {
	p := &planner{v: v, m: m, cfg: cfg, byID: map[[2]string]*Session{}, pulls: map[string]*Pull{}}
	for i := range v.Sessions {
		s := &v.Sessions[i]
		p.byID[[2]string{s.ServerID, s.SessionID}] = s
	}
	for i := range v.Pulls {
		p.pulls[v.Pulls[i].URL] = &v.Pulls[i]
	}
	m.begin()
	p.workers()
	p.slots = cfg.Workers() - m.Open()
	p.twins()
	for i := range v.Sessions {
		p.session(&v.Sessions[i])
	}
	for i := range v.Pulls {
		p.conflict(&v.Pulls[i])
	}
	p.rollout()
	p.rejected()
	p.reviews()
	p.room()
	m.end(v.Now)
	return p.steps
}

// add plans s when its case is due: not tried in this state within wait, and not more than most times. What was tried that often goes to a person, for reason; without one it is dropped.
func (p *planner) add(s Step, wait time.Duration, most int, reason string) bool {
	c := p.m.see(s.Case, s.Print, s.Subject)
	switch {
	case c.Person != "":
		return false
	case most > 0 && c.Tries >= most:
		if reason != "" && p.v.Now.Sub(c.At) >= wait {
			s.Kind, s.Why = Leave, reason
			p.steps = append(p.steps, s)
		}
		return false
	case !c.At.IsZero() && p.v.Now.Sub(c.At) < wait:
		return false
	}
	p.steps = append(p.steps, s)
	return true
}

// start plans a new session, if there is a place for one. Without one the case stays open, and is looked at again once a place is free.
func (p *planner) start(s Step, wait time.Duration, most int, reason string) {
	if p.m.Workers[s.Case] != nil || p.slots <= 0 {
		p.m.see(s.Case, s.Print, s.Subject)
		return
	}
	if p.add(s, wait, most, reason) {
		p.slots--
	}
}

func (s *Session) subject() string {
	return fmt.Sprintf("%s (%s on %s)", cmp.Or(s.Title, "a session"), s.SessionID, s.HostName)
}

func (s *Session) working() bool {
	return s.State == protocol.HookStateRunning || s.State == protocol.HookStateWaiting || s.State == protocol.HookStateWaitingReset
}

// reachable reports whether a message gets to the session.
func (s *Session) reachable() bool {
	return s != nil && !s.HostOffline && s.State != protocol.HookStateArchived && s.State != protocol.HookStateClosed
}

func (s *Session) idleFor(now time.Time) time.Duration {
	if s.LastActivityAt == nil {
		return 0
	}
	return now.Sub(*s.LastActivityAt)
}

// workers frees the places of the brain's own sessions that are over.
func (p *planner) workers() {
	for key, w := range p.m.Workers {
		if w.SessionID == "" {
			continue
		}
		s := p.byID[[2]string{w.ServerID, w.SessionID}]
		if s == nil || s.HostOffline {
			if w.Lost.IsZero() {
				w.Lost = p.v.Now
			} else if p.v.Now.Sub(w.Lost) > lostAfter {
				delete(p.m.Workers, key)
			}
			continue
		}
		w.Lost = time.Time{}
		if !protocol.SessionStateFinished(s.State) && s.State != protocol.HookStateFailed && !p.gaveUp(w, s) {
			continue
		}
		if !w.Settled && (len(w.Tasks) > 0 || w.Fixes != "") {
			key := "settle:" + s.SessionID
			if p.add(Step{Kind: Settle, Case: key, Subject: s.subject(), Why: "its work for the brain is over", Session: s}, 2*time.Minute, 5, "its result could not be put on the task board"); p.m.Cases[key].Person == "" {
				continue
			}
		}
		// Its place is free for the next one, while it stays to be read for a while.
		w.Settled = true
		if s.idleFor(p.v.Now) >= settled {
			p.add(Step{Kind: Archive, Case: "own:" + s.SessionID, Subject: s.subject(), Why: "its work for the brain is over", Session: s}, time.Hour, 3, "")
		}
	}
}

// gaveUp reports whether a check ended blocked. What it could not find out is its verdict, and another session checks again later.
func (p *planner) gaveUp(w *Worker, s *Session) bool {
	return len(w.Tasks) > 0 && s.State == protocol.HookStateBlocked && s.idleFor(p.v.Now) >= grace
}

// twin is what two sessions with the same work have in common.
func twin(s *Session) string {
	if s.Title == "" || s.Repository == "" || !s.Dispatched {
		return ""
	}
	return strings.ToLower(s.Repository + "\x00" + strings.Join(strings.Fields(s.Title), " "))
}

// twins puts sessions away whose work another session does: those that failed, and of two that were given the very same prompt the one that has nothing to show.
func (p *planner) twins() {
	p.copies()
	at := map[string]*Session{}
	for i := range p.v.Sessions {
		s := &p.v.Sessions[i]
		if k := twin(s); k != "" && s.working() && !s.HostOffline {
			at[k] = s
		}
	}
	for i := range p.v.Sessions {
		s := &p.v.Sessions[i]
		k := twin(s)
		if k == "" || s.State != protocol.HookStateFailed || s.HostOffline || at[k] == nil || s.Git != nil && (s.Git.Uncommitted > 0 || s.Git.CommitsAhead > 0) {
			continue
		}
		p.add(Step{Kind: Archive, Case: "twin:" + s.SessionID, Subject: s.subject(), Why: "it failed, and " + at[k].SessionID + " does the same work", Session: s}, time.Hour, 3, "")
	}
}

// copies stops the later of two sessions that work on the same prompt in the same repository. Nothing that one of them has done is thrown away: with changes, commits or a pull request it stays.
func (p *planner) copies() {
	first := map[string]*Session{}
	key := func(s *Session) string {
		k := twin(s)
		if k == "" || s.Prompt == "" || s.Alike || s.ParentSessionID != "" || s.HostOffline || !s.working() || p.m.owns(s.SessionID) {
			return ""
		}
		return k + "\x00" + s.Prompt
	}
	better := func(a, b *Session) bool {
		if x, y := a.hasWork(), b.hasWork(); x != y {
			return x
		}
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.SessionID, b.SessionID)) < 0
	}
	for i := range p.v.Sessions {
		s := &p.v.Sessions[i]
		if k := key(s); k != "" && (first[k] == nil || better(s, first[k])) {
			first[k] = s
		}
	}
	for i := range p.v.Sessions {
		s := &p.v.Sessions[i]
		k := key(s)
		if k == "" || first[k] == s || s.hasWork() {
			continue
		}
		p.add(Step{Kind: Archive, Case: "copy:" + s.SessionID, Subject: s.subject(), Why: first[k].SessionID + " was given the same work, and this one has nothing to show yet", Session: s}, time.Hour, 3, "")
	}
}

// hasWork reports whether the session has something to lose. What Git did not say counts as something.
func (s *Session) hasWork() bool {
	return s.Git == nil || s.Git.Uncommitted > 0 || s.Git.CommitsAhead > 0 || len(s.PullRequests) > 0
}

func (p *planner) hasTwin(s *Session) bool {
	_, ok := p.m.Cases["twin:"+s.SessionID]
	return ok
}

// session sees to one that waits, failed or stopped.
func (p *planner) session(s *Session) {
	if !s.Dispatched || s.HostOffline {
		return
	}
	if p.m.leaves(s.SessionID) {
		p.handed(s)
		return
	}
	switch {
	case s.State == protocol.HookStateBlocked && p.m.checks(s.SessionID):
		// See gaveUp.
	case protocol.StateAsks(s.State) && len(s.Needs) > 0:
		p.asks(s)
	case s.State == protocol.HookStateFailed && !p.hasTwin(s) && !p.m.owns(s.SessionID):
		p.failed(s)
	case s.Cut && s.State == protocol.HookStateWaitingInput:
		p.write(Step{Kind: Tell, Case: "cut:" + s.SessionID, Print: stamp(s.LastActivityAt), Subject: s.subject(), Why: "a restart cut its prompt off", Text: "A restart of the daemon cut your last turn off. Look at what is done already, and go on from there.", Session: s})
	case s.Stuck != nil && s.Stuck.Reason == protocol.StuckNoProgress:
		// The message waits until the turn reads it, so a turn that hangs stays as it is, and a person hears of it.
		p.add(Step{Kind: Tell, Case: "slow:" + s.SessionID, Print: stamp(s.ProgressAt), Subject: s.subject(), Why: s.Stuck.Text, Text: "Nobody has seen progress from you for a while. If you wait for something that does not end, stop waiting and find another way. Then say with report_progress what you do now and how far you are, or report blocked with exactly what is missing.", Session: s}, time.Hour, 1, "it was asked and still shows no progress")
	case s.Stuck != nil && s.Stuck.Reason == protocol.StuckStopped && s.idleFor(p.v.Now) < nudgedWithin && !p.m.owns(s.SessionID):
		// Once is enough: a session that is really done says so, and the others have been asked.
		p.add(Step{Kind: Tell, Case: "stopped:" + s.SessionID, Print: stamp(s.ProgressAt), Subject: s.subject(), Why: "it stopped in the phase " + s.Phase, Text: "You ended your turn in the phase " + s.Phase + " without saying that the work is done. If something is left, go on with it now. If all of it is done, report the phase done with one sentence about the result. If you cannot go on, report blocked and say exactly what is missing.", Session: s}, nudgedWithin, 1, "")
	}
}

// handed puts a session away once another one has its work. What it still says does not matter any more, unless it has files that exist nowhere else.
func (p *planner) handed(s *Session) {
	_, ok := p.m.Handed[s.SessionID]
	if ok {
		// It is forgotten a while after the session is gone.
		p.m.Handed[s.SessionID] = p.v.Now
	}
	if !ok || s.working() || s.idleFor(p.v.Now) < grace {
		return
	}
	step := Step{Kind: Archive, Case: "handed:" + s.SessionID, Subject: s.subject(), Why: "another session has its work", Session: s}
	if s.Git == nil || s.Git.Uncommitted > 0 {
		step.Kind, step.Why = Leave, "another session has its work, and this one may have files that are not committed"
		p.add(step, 0, 0, "")
		return
	}
	p.add(step, time.Hour, 3, "")
}

// failed has a model look at a session that failed. When the same error comes again, such as that of a login that ended or of a model that is not there, more words do not help: another agent goes on in the same directory.
func (p *planner) failed(s *Session) {
	if idle := s.idleFor(p.v.Now); idle < grace || idle > nudgedWithin {
		return
	}
	step := Step{Kind: Ask, Case: "failed:" + s.SessionID, Print: sameError(s.Error), Subject: s.subject(), Why: "its last turn failed: " + cut(s.Error, 200), Session: s, Repo: s.Repository}
	if p.m.tries(step.Case, step.Print) == 0 || !p.cfg.Covers(s.Repository) {
		p.write(step)
		return
	}
	step.Kind = Succeed
	p.start(step, 5*time.Minute, 2, "it fails again and again, and no other agent could go on with its work")
}

// sameError is what an error has in common with the next one of its kind: request IDs, times and counts differ each time, and a status such as 503 does not.
func sameError(text string) string {
	words := strings.FieldsFunc(text, func(c rune) bool { return unicode.IsSpace(c) || strings.ContainsRune(`()[]{}<>"',;:=`, c) })
	return cut(strings.Join(slices.DeleteFunc(words, func(w string) bool { return strings.ContainsAny(w, "0123456789") && len(w) != 3 }), " "), 200)
}

// write plans a message to a session that was not written to too often.
func (p *planner) write(s Step) {
	if p.m.recent(s.Session.SessionID, p.v.Now) >= recentMost {
		s.Kind, s.Why = Leave, fmt.Sprintf("the brain wrote to it %d times within %d hours and it does not get on", recentMost, int(recentWithin/time.Hour))
		p.add(s, 0, 0, "")
		return
	}
	p.add(s, 15*time.Minute, 2, "it was answered twice and still waits")
}

func (p *planner) asks(s *Session) {
	since := s.Needs[0].Since
	routine := true
	for _, n := range s.Needs {
		routine = routine && n.Routine
		if n.Since.Before(since) {
			since = n.Since
		}
	}
	wait := grace
	if routine {
		wait = routineGrace
	}
	if p.v.Now.Sub(since) < wait {
		return
	}
	step := Step{Kind: Ask, Case: "asks:" + s.SessionID, Print: fmt.Sprint(since.Unix()), Subject: s.subject(), Why: cut(s.Needs[0].Text, 300), Session: s}
	if why := forPerson(s.Needs); why != "" {
		step.Kind, step.Why = Leave, why
		p.add(step, 0, 0, "")
		return
	}
	p.write(step)
}

// forPerson says why needs are not for a model to answer, or "". A permission lets the session do something, and a credential or a code is not known here.
func forPerson(needs []protocol.ControlNeed) string {
	for _, n := range needs {
		switch {
		case n.Code != "":
			return "somebody has to confirm a sign-in: " + cut(n.Text, 300)
		case n.Kind == protocol.NeedCredentials:
			return "it needs credentials: " + cut(n.Text, 300)
		case n.RequestID != "" && n.ListedIn() == protocol.ListPermit:
			return "it asks for a permission: " + cut(n.Text, 300)
		}
	}
	return ""
}

// conflict has the conflicts of a pull request solved, first by the session that opened it.
func (p *planner) conflict(pull *Pull) {
	if !pull.Conflict || pull.Draft {
		return
	}
	s := p.byID[[2]string{pull.ServerID, pull.SessionID}]
	step := Step{Kind: Tell, Case: "conflict:" + pull.URL, Print: pull.HeadSHA, Subject: pull.Label() + " " + pull.Title, Why: "it cannot be merged without solving conflicts", Session: s, Repo: pull.ProjectPath, PR: pull.Number}
	const left = "its conflicts are still there after three tries"
	if s.reachable() && s.Dispatched && p.m.tries(step.Case, step.Print) == 0 {
		if s.State == protocol.HookStateRunning {
			// It may be at it, and is asked once it stops.
			p.m.see(step.Case, step.Print, step.Subject)
			return
		}
		step.Text = "Your pull request " + pull.URL + " can no longer be merged without solving conflicts. Merge its base branch into it, solve the conflicts so that the intent of both sides stays, run the tests of what you touched, and push. Do not force-push, and do not start or wait for CI."
		p.add(step, 30*time.Minute, 3, left)
		return
	}
	if !p.cfg.Covers(pull.ProjectPath) {
		return
	}
	step.Kind, step.Session = Repair, nil
	step.Text = "The pull request " + pull.URL + " cannot be merged without solving conflicts, and the session that opened it does not solve them. Merge its base branch into its branch, solve the conflicts so that the intent of both sides stays, run the tests of what you touched, and push to the same branch. Do not force-push."
	p.start(step, 30*time.Minute, 3, left)
}

// rollout has somebody look at a version that does not work on a host.
func (p *planner) rollout() {
	r := p.v.Rollout
	if r == nil || r.Client != "" || !p.cfg.Covers(r.Repository) {
		return
	}
	var bad []string
	for _, h := range r.Hosts {
		if h.State == protocol.RolloutHostFailed || h.RolledBack {
			bad = append(bad, strings.TrimSpace(h.Name+" "+h.Reason))
		}
	}
	for _, l := range r.LostPullRequests {
		bad = append(bad, fmt.Sprintf("lost #%d %s", l.Number, l.Title))
	}
	if r.FinishedAt != nil && r.Error != "" && !r.LiveEverywhere {
		bad = append(bad, r.Error)
	}
	if len(bad) == 0 {
		return
	}
	slices.Sort(bad)
	what := strings.Join(bad, "; ")
	p.start(Step{Kind: Repair, Case: "rollout:" + cmp.Or(r.Version, r.Commit), Subject: "the rollout of Kaji " + r.Version, Why: what, Repo: r.Repository,
		Text: "The rollout of Kaji " + r.Version + " (commit " + r.Commit + ") has a problem: " + what + "\n\nFind out why with `kaji control status`, `kaji rollout status` and the logs of the hosts concerned. If the version has a defect, repair it in a pull request with a test. If a host is the cause, bring it back to work without touching what other sessions do there. Report which hosts run the version at the end."},
		2*time.Hour, 2, "two sessions did not get the rollout to work")
}

func repoOf(r *protocol.TaskRecord) string {
	for i := len(r.PullRequests) - 1; i >= 0; i-- {
		for _, ref := range protocol.ExtractChangeRequestRefs(r.PullRequests[i].URL) {
			return ref.ProjectPath
		}
	}
	return ""
}

func taskSubject(r *protocol.TaskRecord) string { return r.ID + " " + cmp.Or(r.Title, r.Prompt) }

func (p *planner) sessionOf(r *protocol.TaskRecord) *Session {
	return p.byID[[2]string{cmp.Or(r.ContinuedOn, r.ServerID), r.SessionID}]
}

// rejected has tasks repaired that did not pass their check, first by the session that did the work.
func (p *planner) rejected() {
	for i := range p.v.Tasks {
		r := &p.v.Tasks[i]
		if !r.AwaitsAcceptance() || r.Card.Column == protocol.TaskColumnReview || r.Acceptance == nil {
			continue
		}
		s := p.sessionOf(r)
		if s != nil && s.working() {
			continue
		}
		step := Step{Kind: Tell, Case: "rejected:" + r.ID, Print: fmt.Sprint(r.Acceptance.At.Unix()), Subject: taskSubject(r), Why: "it did not pass its check: " + cut(r.Acceptance.Note, 300), Session: s, Tasks: []protocol.TaskRecord{*r}, Repo: cmp.Or(repoOf(r), p.home())}
		if r.Acceptance.By == protocol.TaskByBrain && p.m.Rejected[r.ID] >= rejectedMost {
			// Each rejection is a new state, so its own tries do not end this.
			step.Kind, step.Why = Leave, fmt.Sprintf("it did not pass %d checks, and repairing it does not help: %s", p.m.Rejected[r.ID], cut(r.Acceptance.Note, 300))
			p.add(step, 0, 0, "")
			continue
		}
		if s.reachable() && s.Dispatched && p.m.tries(step.Case, step.Print) == 0 {
			step.Text = "Your work on \"" + r.Title + "\" did not pass its check on a real machine. " + r.Acceptance.By + " found: " + cmp.Or(r.Acceptance.Note, "no reason was given") + "\n\nRepair the cause, show on a real machine that it works, push it, to its pull request if it has one, and report done with what you saw."
			p.add(step, time.Hour, 3, "")
			continue
		}
		if !p.cfg.Covers(step.Repo) {
			continue
		}
		if p.slots == 1 && p.cfg.Workers() > 1 {
			// The last place is for checks, or a few old repairs would keep everything that is In Review waiting.
			p.m.see(step.Case, step.Print, step.Subject)
			continue
		}
		step.Kind, step.Session = Repair, nil
		where := "Repair the cause in its open pull request, or in a new one if that is merged or closed,"
		if len(r.PullRequests) == 0 {
			where = "Repair the cause, push it to a branch, with a pull request only if the work in this repository goes through them,"
		}
		if last, ok := p.m.Repaired[r.ID]; ok && last.Branch != "" {
			where = "The last session worked on the branch " + last.Branch + ", so begin there. " + where
		}
		step.Text = fmt.Sprintf("The task %s did not pass its check on a real machine.\n\nTask: %s\nWhat it was: %s\nPull requests: %s\nFound by %s: %s\n\n%s and show on a real machine that it works. If what was found is so on purpose, such as a pull request that has to stay open, or is over by now, change nothing and say so. The task goes back to In Review by itself when you report done.", r.ID, r.Title, r.Prompt, cmp.Or(pullList(r), "none"), r.Acceptance.By, cmp.Or(r.Acceptance.Note, "no reason was given"), where)
		p.start(step, 2*time.Hour, 3, "three tries did not repair it")
	}
}

func (p *planner) home() string {
	if len(p.cfg.Repos) == 0 {
		return ""
	}
	return p.cfg.Repos[0]
}

func pullList(r *protocol.TaskRecord) string {
	var out []string
	for _, q := range r.PullRequests {
		out = append(out, q.URL+" ("+cmp.Or(q.State, "unknown")+")")
	}
	return strings.Join(out, ", ")
}

func (r *reviewed) hasOpenPull() bool {
	return slices.ContainsFunc(r.PullRequests, func(q protocol.TaskPullRequest) bool { return q.State == "open" })
}

// reviewed is a task In Review that can be checked.
type reviewed struct {
	*protocol.TaskRecord
	repo string
}

// rank is the order of checks: an open pull request holds the most up, and what a card without one was about is the least certain.
func (r *reviewed) rank() int {
	switch {
	case r.hasOpenPull():
		return 0
	case len(r.PullRequests) > 0:
		return 1
	}
	return 2
}

// reviews has the tasks In Review checked, several by one session.
func (p *planner) reviews() {
	busy := map[string]bool{}
	for _, w := range p.m.Workers {
		for _, id := range w.Tasks {
			busy[id] = true
		}
		if !w.Settled {
			// The card of an archived session is In Review at once, while another one goes on with the work.
			busy[w.Fixes] = true
		}
	}
	newest := map[string]*protocol.TaskRecord{}
	same := func(r *protocol.TaskRecord) string {
		if r.Title == "" || r.Prompt == "" {
			return ""
		}
		return r.Title + "\x00" + r.Prompt
	}
	for i := range p.v.Tasks {
		r := &p.v.Tasks[i]
		if k := same(r); k != "" && (newest[k] == nil || r.CreatedAt.After(newest[k].CreatedAt)) {
			newest[k] = r
		}
	}
	var open []*reviewed
	for i := range p.v.Tasks {
		r := &reviewed{TaskRecord: &p.v.Tasks[i]}
		if !r.OnBoard() || r.Card.Column != protocol.TaskColumnReview || busy[r.ID] || !protocol.TaskStatusEnded(r.Status) || p.v.Now.Sub(r.StatusAt) < settled {
			continue
		}
		if n := newest[same(r.TaskRecord)]; n != nil && n.ID != r.ID && r.Status == protocol.TaskArchived && len(r.PullRequests) == 0 && r.EditedAt().IsZero() {
			p.add(Step{Kind: PutAway, Case: "card:" + r.ID, Subject: taskSubject(r.TaskRecord), Why: "the same work was given out again as " + n.ID, Tasks: []protocol.TaskRecord{*r.TaskRecord}}, time.Hour, 3, "")
			continue
		}
		if s := p.sessionOf(r.TaskRecord); s != nil && (s.working() || protocol.StateAsks(s.State)) {
			continue
		}
		if a := r.Acceptance; a != nil && a.Status == protocol.TaskAccepted && a.By == protocol.TaskByBrain && r.hasOpenPull() && !p.cfg.Merge {
			if p.passed(r) {
				continue
			}
		}
		if r.repo = cmp.Or(repoOf(r.TaskRecord), p.home()); !p.cfg.Covers(r.repo) || p.held(r) {
			continue
		}
		open = append(open, r)
	}
	slices.SortStableFunc(open, func(a, b *reviewed) int {
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), b.StatusAt.Compare(a.StatusAt), cmp.Compare(a.ID, b.ID))
	})
	for len(open) > 0 {
		repo, mac, now := open[0].repo, open[0].needsMac(), []protocol.TaskRecord{}
		open = slices.DeleteFunc(open, func(r *reviewed) bool {
			if r.repo != repo || r.needsMac() != mac || len(now) == batch {
				return false
			}
			if p.slots > 0 && p.dueCheck(r) {
				now = append(now, *r.TaskRecord)
			}
			return true
		})
		if len(now) == 0 {
			continue
		}
		p.slots--
		p.steps = append(p.steps, Step{Kind: Check, Case: "check:" + now[0].ID, Subject: fmt.Sprintf("%d tasks In Review in %s", len(now), repo), Why: titles(now), Text: checkPrompt(now, p.v.Rollout), Tasks: now, Repo: repo, Heads: p.heads(now)})
	}
}

// heads are the commits that a check of tasks is about.
func (p *planner) heads(tasks []protocol.TaskRecord) map[string]string {
	out := map[string]string{}
	for i := range tasks {
		for _, q := range tasks[i].PullRequests {
			if pull := p.pulls[q.URL]; pull != nil {
				out[q.URL] = pull.HeadSHA
			}
		}
	}
	return out
}

// passed leaves a task to a person whose pull request passed its check and waits to be merged. It reports false once the pull request has other commits than those, which are checked again.
func (p *planner) passed(r *reviewed) bool {
	checked := p.m.Checked[r.ID]
	for _, q := range r.PullRequests {
		if pull := p.pulls[q.URL]; pull != nil && checked[q.URL] != pull.HeadSHA {
			return false
		}
	}
	p.add(Step{Kind: Leave, Case: "merge:" + r.ID, Print: fmt.Sprint(r.Acceptance.At.Unix()), Subject: taskSubject(r.TaskRecord), Why: "it passed its check on a real machine and can be merged: " + pullList(r.TaskRecord), Tasks: []protocol.TaskRecord{*r.TaskRecord}}, 0, 0, "")
	return true
}

// needsMac guesses whether a check needs a Mac. Such tasks have a batch of their own, as the others would wait for a Mac with them.
func (r *reviewed) needsMac() bool {
	text := strings.ToLower(r.Title + " " + r.Prompt)
	return slices.ContainsFunc([]string{"ios", "iphone", "ipad", "xcode", "testflight", "macos", "simulator", "模拟器", "手机"}, func(w string) bool {
		if w != "ios" {
			return strings.Contains(text, w)
		}
		return slices.Contains(strings.FieldsFunc(text, func(c rune) bool { return c < 'a' || c > 'z' }), w)
	})
}

func titles(tasks []protocol.TaskRecord) string {
	var out []string
	for i := range tasks {
		out = append(out, taskSubject(&tasks[i]))
	}
	return strings.Join(out, "; ")
}

// held reports whether the task cannot be checked yet: its pull request has conflicts or is a draft, or its merged change did not reach the hosts.
func (p *planner) held(r *reviewed) bool {
	for _, q := range r.PullRequests {
		if pull := p.pulls[q.URL]; pull != nil && (pull.Conflict || pull.Draft) {
			return true
		}
		if ro := p.v.Rollout; ro != nil && q.State == "merged" && q.Rollout == nil && strings.EqualFold(ro.Repository, r.repo) && p.v.Now.Sub(r.UpdatedAt) < rolledOutWithin {
			return true
		}
	}
	return false
}

// dueCheck reports whether the task was not checked too often in its state. Each task counts for itself, as it can be in another batch the next time.
func (p *planner) dueCheck(r *reviewed) bool {
	print := r.Status
	for _, q := range r.PullRequests {
		print += " " + q.URL + " " + q.State
		if pull := p.pulls[q.URL]; pull != nil {
			print += " " + pull.HeadSHA
		}
	}
	if r.Acceptance != nil {
		// It was repaired since.
		print += " " + fmt.Sprint(r.Acceptance.At.Unix())
	}
	key := "review:" + r.ID
	c := p.m.see(key, print, taskSubject(r.TaskRecord))
	switch {
	case c.Person != "":
		return false
	case c.Tries >= 2:
		if p.v.Now.Sub(c.At) >= 2*time.Hour {
			p.steps = append(p.steps, Step{Kind: Leave, Case: key, Print: print, Subject: taskSubject(r.TaskRecord), Why: "two sessions could not decide whether it works"})
		}
		return false
	}
	return c.Tries == 0 || p.v.Now.Sub(c.At) >= 2*time.Hour
}

// room asks for a cloud node before work has to wait: no host can start anything, and one is severely short of something.
func (p *planner) room() {
	slots, short := 0, ""
	for _, h := range p.v.Hosts {
		if !h.Online {
			continue
		}
		slots += h.Slots
		if h.Pressure == protocol.PressureSevere {
			short = h.Name
		}
	}
	if slots > 0 || short == "" {
		return
	}
	p.add(Step{Kind: Grow, Case: "room", Subject: "the fleet", Why: "no host can start work, and " + short + " is severely short of CPU, memory or disk", Repo: p.home()}, 10*time.Minute, 0, "")
}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return fmt.Sprint(t.Unix())
}

// cut shortens s to one line of at most n characters.
func cut(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}
