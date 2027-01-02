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
	seen   bool
}

// Repaired is where a session of the brain worked on a task, and what it said at the end.
type Repaired struct {
	Branch   string `json:"branch,omitempty"`
	HostName string `json:"hostName,omitempty"`
	Said     string `json:"said,omitempty"`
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
}

// Memory outlives a restart of the daemon, so that nothing is tried twice. It is not safe for concurrent use.
type Memory struct {
	// Dry says that all of it is from a dry run, in which nothing was really tried.
	Dry     bool               `json:"dry,omitempty"`
	Cases   map[string]*Case   `json:"cases"`
	Workers map[string]*Worker `json:"workers"`
	// Wrote has, by session, when the brain wrote to it.
	Wrote map[string][]time.Time `json:"wrote,omitempty"`
	// Checked has, by task, the commits of its pull requests that passed a check and were not merged.
	Checked map[string]map[string]string `json:"checked,omitempty"`
	// Handed has the sessions whose work another one took over, and when they were seen last.
	Handed map[string]time.Time `json:"handed,omitempty"`
	// Repaired has, by task, the session of the brain that last worked on it, until the task is accepted.
	Repaired map[string]Repaired `json:"repaired,omitempty"`
	// Rejected has, by task, how often the brain rejected it since it was accepted last.
	Rejected map[string]int        `json:"rejected,omitempty"`
	Log      []protocol.BrainEntry `json:"log,omitempty"`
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
		m.Checked = map[string]map[string]string{}
	}
	if m.Handed == nil {
		m.Handed = map[string]time.Time{}
	}
	if m.Repaired == nil {
		m.Repaired = map[string]Repaired{}
	}
	if m.Rejected == nil {
		m.Rejected = map[string]int{}
	}
	if m.Wrote == nil {
		m.Wrote = map[string][]time.Time{}
	}
}

func (m *Memory) begin() {
	for _, c := range m.Cases {
		c.seen = false
	}
}

// end closes what no longer shows, and forgets it after a while.
func (m *Memory) end(now time.Time) {
	for key, c := range m.Cases {
		if c.seen {
			continue
		}
		c.Person, c.Since = "", time.Time{}
		if now.Sub(c.At) > keptFor {
			delete(m.Cases, key)
		}
	}
	for id, at := range m.Handed {
		if now.Sub(at) > keptFor {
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
		c = &Case{Print: print}
		m.Cases[key] = c
	}
	c.Subject, c.seen = subject, true
	return c
}

func (m *Memory) tries(key, print string) int {
	if c := m.Cases[key]; c != nil && c.Print == print {
		return c.Tries
	}
	return 0
}

func (m *Memory) recent(sessionID string, now time.Time) (n int) {
	for _, at := range m.Wrote[sessionID] {
		if now.Sub(at) < recentWithin {
			n++
		}
	}
	return n
}

// Open is how many places the sessions of the brain take. One that is over takes none, and neither does one that waits for a person, or a few of those would stop everything else.
func (m *Memory) Open() (n int) {
	for _, w := range m.Workers {
		if c := m.Cases["asks:"+w.SessionID]; w.Settled || w.SessionID != "" && c != nil && c.Person != "" {
			continue
		}
		n++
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

// checks reports whether the session is one of the brain that checks tasks.
func (m *Memory) checks(sessionID string) bool {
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
		key := "review:" + s.Tasks[i].ID
		if c := m.Cases[key]; c != nil {
			try(key, c.Print, c.Subject)
		}
	}
}

// Undo takes back the last try of s, which did not reach its session. The time of it stays, so that it is not tried again at once.
func (m *Memory) Undo(s Step) {
	if c := m.Cases[s.Case]; c != nil && c.Print == s.Print && c.Tries > 0 {
		c.Tries--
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
