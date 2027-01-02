package brain

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Case is what was tried about one thing.
type Case struct {
	Print   string `json:"print,omitempty"`
	Subject string `json:"subject,omitempty"`
	Tries   int    `json:"tries,omitempty"`
	// At is when it was last tried.
	At time.Time `json:"at,omitzero"`
	// Person says why it is left to a person, since Since.
	Person string    `json:"person,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// Puts counts how often a model put it off.
	Puts int `json:"puts,omitempty"`
	// Rounds counts how often it came back in another state after it was tried. Only the cases that roundsOf bounds have it.
	Rounds int `json:"rounds,omitempty"`
	// Fails counts the tries that could not be made, for the reason Failure.
	Fails   int    `json:"fails,omitempty"`
	Failure string `json:"failure,omitempty"`
	// From is since when it is in this state, and Away since when the host of its session is out of reach.
	From time.Time `json:"from,omitzero"`
	Away time.Time `json:"away,omitzero"`
	// NoHost is why no host takes its session, since Unplaced, and Passed when another session started for the first time since then.
	NoHost   string    `json:"noHost,omitempty"`
	Unplaced time.Time `json:"unplaced,omitzero"`
	Passed   time.Time `json:"passed,omitzero"`
	seen     bool
	kept     bool
}

// roundsOf is how often the case of key may come back after it was tried, 0 without a bound. Only where another state means that what was done did not hold: for a question it is the next question.
func roundsOf(key string) int {
	switch {
	case strings.HasPrefix(key, "rejected:"):
		return roundsMost
	case strings.HasPrefix(key, "conflict:"):
		return conflictsMost
	}
	return 0
}

// Repaired is where a session of the brain worked on a task, and what it said at the end. The session before it may be put away, and then nothing else says in which repository that was.
type Repaired struct {
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	HostName   string `json:"hostName,omitempty"`
	Said       string `json:"said,omitempty"`
}

// Checked has the commits of the pull requests of a task that passed its check, by URL, and why the brain could not merge them if it tried.
type Checked struct {
	Heads   map[string]string `json:"heads"`
	Failure string            `json:"failure,omitempty"`
}

// Handed is a session whose work another one took over: when it was seen last, and whether the other one works in the same directory, so that its files are not lost with it.
type Handed struct {
	Seen    time.Time `json:"seen"`
	SameDir bool      `json:"sameDir,omitempty"`
}

// Worker is an open session of the brain.
type Worker struct {
	Title     string    `json:"title"`
	ServerID  string    `json:"serverId,omitempty"`
	SessionID string    `json:"sessionId,omitempty"`
	HostName  string    `json:"hostName,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	// Tasks are the IDs of the tasks that it checks.
	Tasks []string `json:"tasks,omitempty"`
	// Heads has the commits of the pull requests that it checks, by URL.
	Heads map[string]string `json:"heads,omitempty"`
	// Fixes is the ID of the task that it repairs or goes on with.
	Fixes string `json:"fixes,omitempty"`
	// From is the ID of the session whose work it goes on with.
	From string `json:"from,omitempty"`
	// Settled says that it is over and what came of it is on the task board.
	Settled bool `json:"settled,omitempty"`
	// Request is what starts the session, to ask for it again after a restart; nil once it runs.
	Request *protocol.CreateWorkspaceRequest `json:"request,omitempty"`
	// Lost is since when its session is out of sight.
	Lost time.Time `json:"lost,omitzero"`
	// For is the case that it works on, when another session of the brain handed that over and it is not its key.
	For string `json:"for,omitempty"`
	// Successor is the session that goes on in the directory of the one in From, until its host said that it runs.
	Successor *protocol.CreateSessionRequest `json:"successor,omitempty"`
	// Passed is when another session started for the first time while this one waited for a host, and Unheard since when a host that may have started it was not heard.
	Passed  time.Time `json:"passed,omitzero"`
	Unheard time.Time `json:"unheard,omitzero"`
	// Keep has it asked for again when no host took it, because the session that it takes the place of was told to stop. That is not before Again.
	Keep  bool      `json:"keep,omitempty"`
	Again time.Time `json:"again,omitzero"`
	// Why is why no host took it the last time.
	Why string `json:"why,omitempty"`
	// Placing says that this daemon waits for a host for it.
	Placing bool `json:"-"`
}

// Trouble is something that stops the brain itself, and not one case: no model decides, or no session can start.
type Trouble struct {
	Why   string    `json:"why"`
	Since time.Time `json:"since"`
	At    time.Time `json:"at"`
}

// Names of a Trouble, which are also those of its case.
const (
	NoJudge = "judge"
	NoStart = "start"
)

// Memory outlives a restart of the daemon, so that nothing is tried twice. It is not safe for concurrent use.
type Memory struct {
	// Dry says that all of it is from a dry run, in which nothing was really tried.
	Dry     bool               `json:"dry,omitempty"`
	Cases   map[string]*Case   `json:"cases"`
	Workers map[string]*Worker `json:"workers"`
	// Wrote has, by session, when the brain wrote to it.
	Wrote map[string][]time.Time `json:"wrote,omitempty"`
	// Checked has, by task, what passed a check and was not merged.
	Checked map[string]Checked `json:"checked,omitempty"`
	// Handed has the sessions whose work another one took over.
	Handed map[string]Handed `json:"handedOver,omitempty"`
	// Repaired has, by task, the session of the brain that last worked on it, until the task is accepted.
	Repaired map[string]Repaired   `json:"repaired,omitempty"`
	Log      []protocol.BrainEntry `json:"log,omitempty"`
	// Troubles are by their names.
	Troubles map[string]*Trouble `json:"troubles,omitempty"`
	// now is when it was last planned with.
	now time.Time
}

// NewMemory is an empty memory.
func NewMemory() *Memory {
	m := &Memory{}
	m.Ready()
	return m
}

// Ready makes a memory usable that was read from a file.
func (m *Memory) Ready() {
	if m.Cases == nil {
		m.Cases = map[string]*Case{}
	}
	if m.Workers == nil {
		m.Workers = map[string]*Worker{}
	}
	if m.Checked == nil {
		m.Checked = map[string]Checked{}
	}
	if m.Handed == nil {
		m.Handed = map[string]Handed{}
	}
	if m.Repaired == nil {
		m.Repaired = map[string]Repaired{}
	}
	if m.Wrote == nil {
		m.Wrote = map[string][]time.Time{}
	}
}

func (m *Memory) begin(now time.Time) {
	m.now = now
	for _, c := range m.Cases {
		c.seen, c.kept = false, false
	}
}

// end closes what no longer shows, and forgets it after a while.
func (m *Memory) end(now time.Time) {
	for key, c := range m.Cases {
		if c.seen {
			continue
		}
		if c.Person != "" {
			// It is over, so what it failed for is too.
			c.Person, c.Since, c.Fails, c.Failure = "", time.Time{}, 0, ""
		}
		if !c.kept && now.Sub(c.At) > keptFor {
			delete(m.Cases, key)
		}
	}
	for id, h := range m.Handed {
		if now.Sub(h.Seen) > keptFor {
			delete(m.Handed, id)
		}
	}
	for id, at := range m.Wrote {
		if at = slices.DeleteFunc(at, func(t time.Time) bool { return now.Sub(t) > recentWithin }); len(at) == 0 {
			delete(m.Wrote, id)
		} else {
			m.Wrote[id] = at
		}
	}
}

// see returns the case of key, which begins anew in another state.
func (m *Memory) see(key, print, subject string) *Case {
	c := m.Cases[key]
	if c == nil || c.Print != print {
		next := &Case{Print: print, From: m.now}
		if c != nil && roundsOf(key) > 0 {
			next.Rounds = c.Rounds
			if c.Tries > 0 {
				next.Rounds++
			}
		}
		c = next
		m.Cases[key] = c
	}
	c.Subject, c.seen = subject, true
	return c
}

// hold leaves a case as it is that cannot be told now, such as that of a task which is being checked.
func (m *Memory) hold(key string) {
	if c := m.Cases[key]; c != nil {
		c.seen = true
	}
}

// keep has the memory remember a case that is over for now and can come back.
func (m *Memory) keep(key string) {
	if c := m.Cases[key]; c != nil {
		c.kept = true
	}
}

// at returns the case of key in the state print, nil if it was not in that.
func (m *Memory) at(key, print string) *Case {
	if c := m.Cases[key]; c != nil && c.Print == print {
		return c
	}
	return nil
}

func (m *Memory) tries(key, print string) int {
	if c := m.at(key, print); c != nil {
		return c.Tries
	}
	return 0
}

// waits reports whether the session of w waits for a person.
func (m *Memory) waits(w *Worker) bool {
	if w.SessionID == "" {
		return false
	}
	for _, kind := range []string{"asks:", "failed:", "cut:"} {
		if c := m.Cases[kind+w.SessionID]; c != nil && c.Person != "" {
			return true
		}
	}
	return false
}

// Places is how many more sessions the brain may start when most may be at work. One that is over, or whose work another one has, takes no place. Those that wait for a person, or for a host for long, take none either, or a few of them would stop everything; but no more than most of them, since work that always ends there is not helped by more of it.
func (m *Memory) Places(most int) int {
	open, waiting := 0, 0
	for _, w := range m.Workers {
		switch {
		case w.Settled || w.SessionID != "" && m.leaves(w.SessionID):
		case m.waits(w), m.waitsLong(w):
			waiting++
		default:
			open++
		}
	}
	return most - open - max(0, waiting-most)
}

func (m *Memory) recent(sessionID string, now time.Time) (n int) {
	for _, at := range m.Wrote[sessionID] {
		if now.Sub(at) < recentWithin {
			n++
		}
	}
	return n
}

func (m *Memory) owns(sessionID string) bool {
	for _, w := range m.Workers {
		if w.SessionID == sessionID {
			return true
		}
	}
	return false
}

// Answers is what the brain answered the session, as far as its log goes back.
func (m *Memory) Answers(sessionID string) string {
	var out []string
	for _, e := range m.Log {
		if e.Did == protocol.BrainAnswered && !e.DryRun && e.Case == "asks:"+sessionID {
			out = append(out, e.Text)
		}
	}
	return strings.Join(out, "; ")
}

// sees notes that a session is still there whose work another one has, and returns what is known of that.
func (m *Memory) sees(sessionID string) (Handed, bool) {
	h, ok := m.Handed[sessionID]
	if ok {
		h.Seen = m.now
		m.Handed[sessionID] = h
	}
	return h, ok
}

// Real is a new memory with what really happened, for the switch to a dry run or back. What was only written down in a dry run is then really done.
func (m *Memory) Real(dry bool) *Memory {
	next := NewMemory()
	next.Dry, next.Log, next.Workers = dry, m.Log, m.Workers
	next.Wrote, next.Checked, next.Handed, next.Repaired = m.Wrote, m.Checked, m.Handed, m.Repaired
	return next
}

// leaves reports whether another session has the work of this one, or is about to take it.
func (m *Memory) leaves(sessionID string) bool {
	if _, ok := m.Handed[sessionID]; ok {
		return true
	}
	for _, w := range m.Workers {
		if w.From == sessionID {
			return true
		}
	}
	return false
}

// Checks reports whether the session is one of the brain that checks tasks.
func (m *Memory) Checks(sessionID string) bool {
	for _, w := range m.Workers {
		if w.SessionID == sessionID {
			return len(w.Tasks) > 0
		}
	}
	return false
}

// Tried counts a try of s.
func (m *Memory) Tried(s Step, now time.Time) {
	try := func(key, print, subject string) {
		c := m.see(key, print, subject)
		c.Tries, c.At = c.Tries+1, now
	}
	if s.Kind != Check {
		try(s.Case, s.Print, s.Subject)
		return
	}
	for i := range s.Tasks {
		key := reviewKey(s.Tasks[i].ID)
		if c := m.Cases[key]; c != nil {
			try(key, c.Print, c.Subject)
		}
	}
}

// reviewKey is the case of a task that is checked. A session checks several, so each counts for itself.
func reviewKey(task string) string { return "review:" + task }

// mergeKey is the case of a task that passed its check and waits to be merged.
func mergeKey(task string) string { return "merge:" + task }

// Fail takes the last try of s back, which could not be made, and counts that instead. The time of it stays, so that it is not tried again at once.
func (m *Memory) Fail(s Step, why string) {
	if c := m.at(s.Case, s.Print); c != nil && c.Tries > 0 {
		c.Tries, c.Fails, c.Failure = c.Tries-1, c.Fails+1, cut(why, 300)
	}
}

// Worked notes that the last try of s was made, so that those that failed before it count no more.
func (m *Memory) Worked(s Step) {
	if c := m.at(s.Case, s.Print); c != nil {
		c.Fails, c.Failure = 0, ""
	}
}

// casesOf are those that the session of w is for, which was started for the case of key.
func (m *Memory) casesOf(key string, w *Worker) []*Case {
	keys := []string{key}
	if len(w.Tasks) > 0 {
		keys = nil
		for _, id := range w.Tasks {
			keys = append(keys, reviewKey(id))
		}
	}
	var out []*Case
	for _, key := range keys {
		if c := m.Cases[key]; c != nil {
			out = append(out, c)
		}
	}
	return out
}

// NotStarted takes the try back of the session of w, which could not start for the case of key. That says nothing about the case: see Trouble.
func (m *Memory) NotStarted(key string, w *Worker, why string, now time.Time) {
	for _, c := range m.casesOf(key, w) {
		c.Tries = max(0, c.Tries-1)
		if c.NoHost = cut(why, 300); c.Unplaced.IsZero() {
			c.Unplaced = now
		}
	}
}

// Started notes that the session of w runs, which was started for the case of key. So what still waits does not wait because nothing can start.
func (m *Memory) Started(key string, w *Worker, now time.Time) {
	for _, c := range m.Cases {
		if c.NoHost != "" && c.Passed.IsZero() {
			c.Passed = now
		}
	}
	for _, other := range m.Workers {
		if other.SessionID == "" && other.Passed.IsZero() {
			other.Passed = now
		}
	}
	delete(m.Troubles, NoStart)
	for _, c := range m.casesOf(key, w) {
		c.NoHost, c.Unplaced, c.Passed = "", time.Time{}, time.Time{}
	}
}

// NoRoom notes that no host took the session of w, which was started for the case of key, and reports whether that is news. Where others started meanwhile, it is about that session and no Trouble of all.
func (m *Memory) NoRoom(key string, w *Worker, why string, now time.Time) bool {
	if !w.Passed.IsZero() || slices.ContainsFunc(m.casesOf(key, w), func(c *Case) bool { return !c.Passed.IsZero() }) {
		return false
	}
	return m.Trouble(NoStart, why, now)
}

// waitsLong reports whether w has waited for a host for long.
func (m *Memory) waitsLong(w *Worker) bool {
	return w.SessionID == "" && m.now.Sub(w.StartedAt) >= lostAfter
}

// unsuited reports whether a person has to hear of work that no host has taken since then: others started half an hour ago and it did not, or nothing says that none can start.
func (m *Memory) unsuited(since, passed time.Time) bool {
	if !passed.IsZero() {
		return m.now.Sub(passed) >= lostAfter
	}
	t := m.Troubles[NoStart]
	return m.now.Sub(since) >= lostAfter && (t == nil || t.At.Sub(t.Since) < troubleAfter)
}

// Trouble notes that name went wrong, and reports whether that is news.
func (m *Memory) Trouble(name, why string, now time.Time) bool {
	if m.Troubles == nil {
		m.Troubles = map[string]*Trouble{}
	}
	t := m.Troubles[name]
	news := t == nil
	if news {
		t = &Trouble{Since: now}
		m.Troubles[name] = t
	}
	t.Why, t.At = cut(why, 300), now
	return news
}

// Works reports whether a session of the brain sees to the case of key.
func (m *Memory) Works(key string) bool {
	if m.Workers[key] != nil {
		return true
	}
	for _, w := range m.Workers {
		if w.For == key {
			return true
		}
	}
	return false
}

// Retry forgets what was tried about a case, so that the brain takes it up again. It reports whether there is one.
func (m *Memory) Retry(key string) bool {
	if m.Cases[key] == nil {
		return false
	}
	delete(m.Cases, key)
	delete(m.Troubles, key)
	kind, id, _ := strings.Cut(key, ":")
	delete(m.Wrote, id)
	if kind == "merge" {
		// In review it is checked again, and merged if the brain may do that. In Done it stays known as not merged.
		if _, ok := m.Checked[id]; ok {
			m.Checked[id] = Checked{}
		}
	}
	return true
}

// Undo takes back the last try of s, which did not reach its session. The time of it stays, so that it is not tried again at once.
func (m *Memory) Undo(s Step) {
	if c := m.Cases[s.Case]; c != nil && c.Print == s.Print && c.Tries > 0 {
		c.Tries--
	}
}

// Put notes that a model put s off, which is no answer.
func (m *Memory) Put(s Step) {
	m.Undo(s)
	if c := m.at(s.Case, s.Print); c != nil {
		c.Puts++
	}
}

// Told notes that the brain wrote to the session.
func (m *Memory) Told(sessionID string, now time.Time) {
	m.Wrote[sessionID] = append(m.Wrote[sessionID], now)
}

// Leave leaves the case of s to a person.
func (m *Memory) Leave(s Step, why string, now time.Time) {
	c := m.see(s.Case, s.Print, s.Subject)
	c.Person, c.Since, c.At = why, now, now
}

// Write adds an entry to the log.
func (m *Memory) Write(e protocol.BrainEntry) {
	m.Log = append(m.Log, e)
	if n := len(m.Log) - maxLog; n > 0 {
		m.Log = slices.Delete(m.Log, 0, n)
	}
}

// Status is the memory as the command line shows it.
func (m *Memory) Status() protocol.ControlBrainStatus {
	out := protocol.ControlBrainStatus{Persons: []protocol.BrainCase{}, Workers: []protocol.BrainWorker{}, Log: slices.Clone(m.Log)}
	slices.Reverse(out.Log)
	for key, c := range m.Cases {
		if c.Person != "" {
			out.Persons = append(out.Persons, protocol.BrainCase{Case: key, Subject: c.Subject, Why: c.Person, Since: c.Since})
		}
	}
	for key, w := range m.Workers {
		out.Workers = append(out.Workers, protocol.BrainWorker{Key: key, Title: w.Title, SessionID: w.SessionID, HostName: w.HostName, StartedAt: w.StartedAt})
	}
	slices.SortFunc(out.Persons, func(a, b protocol.BrainCase) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Case, b.Case))
	})
	slices.SortFunc(out.Workers, func(a, b protocol.BrainWorker) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.Key, b.Key))
	})
	return out
}
