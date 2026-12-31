package protocol

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// HookEventsBacklog stands for the events that were not delivered within StaleEventAge. It is sent with any choice of events and has no switch.
const HookEventsBacklog = "events.backlog"

// StaleEventAge is how old an event may be and still be delivered by itself. An older one is news to nobody and is only counted, whatever its severity. A question that is still open by then is told as a new event, or named in the summary (HookBacklog.Waiting).
const StaleEventAge = 30 * time.Minute

// HookBacklog counts the events that were left out because they were too old.
type HookBacklog struct {
	Count int `json:"count"`
	// Types counts them by type.
	Types map[string]int `json:"types"`
	// From and To are when the first and the last of them happened.
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Severity is that of the most severe of them.
	Severity string `json:"severity,omitempty"`
	// Waiting are the sessions that still wait for somebody by all that the reader has, and Resolved those that no longer do although the receiver was told that they did. An event about a session that is newer than its At counts more.
	Waiting  []BacklogWait `json:"waiting,omitempty"`
	Resolved []BacklogWait `json:"resolved,omitempty"`
}

// BacklogWait is where a session stands whose own events were left out.
type BacklogWait struct {
	ServerID string `json:"serverId,omitempty"`
	HostName string `json:"hostName,omitempty"`
	Session  string `json:"sessionId"`
	Title    string `json:"title,omitempty"`
	// At is when the last of the events happened that say so.
	At time.Time `json:"at"`
	// Since is when the session asked, and Needs what for.
	Since *time.Time    `json:"since,omitempty"`
	Needs []SessionNeed `json:"needs,omitempty"`
}

func (w BacklogWait) of(o BacklogWait) bool {
	return w.ServerID == o.ServerID && w.Session == o.Session
}

// AddWait notes that the session of ev waits, or with over that it does so no longer. What is known of it from a later time stays, and several requests of one wait add up.
func (b *HookBacklog) AddWait(ev *HookEvent, over bool) {
	w := BacklogWait{ServerID: ev.ServerID, HostName: ev.HostName, Session: ev.Session.ID, Title: ev.Session.Title, At: ev.Time, Since: ev.NeedsInputSince}
	if !over {
		for _, n := range ev.Needs {
			w.Needs = append(w.Needs, n.SessionNeed)
		}
	}
	b.addWait(w, over)
}

func (b *HookBacklog) addWait(w BacklogWait, over bool) {
	same, other := &b.Waiting, &b.Resolved
	if over {
		same, other = other, same
	}
	if i := slices.IndexFunc(*other, w.of); i >= 0 {
		if (*other)[i].At.After(w.At) {
			return
		}
		*other = slices.Delete(slices.Clone(*other), i, i+1)
	}
	i := slices.IndexFunc(*same, w.of)
	if i < 0 {
		*same = append(*same, w)
		return
	}
	old := (*same)[i]
	if old.At.After(w.At) {
		old, w = w, old
	}
	for _, n := range old.Needs {
		if !slices.Contains(w.Needs, n) {
			w.Needs = append(slices.Clone(w.Needs), n)
		}
	}
	if w.Since == nil || old.Since != nil && old.Since.Before(*w.Since) {
		w.Since = old.Since
	}
	*same = slices.Clone(*same)
	(*same)[i] = w
}

// Add counts ev, or what ev counts when it is a backlog itself.
func (b *HookBacklog) Add(ev *HookEvent) {
	if b.Types == nil {
		b.Types = make(map[string]int, 4)
	}
	if level := ev.Level(); b.Severity == "" || SeverityRank(level) > SeverityRank(b.Severity) {
		b.Severity = level
	}
	if ev.Backlog == nil {
		if b.Count == 0 || ev.Time.Before(b.From) {
			b.From = ev.Time
		}
		if ev.Time.After(b.To) {
			b.To = ev.Time
		}
		b.Count++
		b.Types[ev.Type]++
		return
	}
	more := ev.Backlog
	if b.Count == 0 || more.From.Before(b.From) {
		b.From = more.From
	}
	if more.To.After(b.To) {
		b.To = more.To
	}
	b.Count += more.Count
	for typ, n := range more.Types {
		b.Types[typ] += n
	}
	for _, w := range more.Waiting {
		b.addWait(w, false)
	}
	for _, w := range more.Resolved {
		b.addWait(w, true)
	}
}

func (b *HookBacklog) describe() string {
	types := slices.SortedFunc(maps.Keys(b.Types), func(x, y string) int {
		if n := b.Types[y] - b.Types[x]; n != 0 {
			return n
		}
		return strings.Compare(x, y)
	})
	for i, typ := range types {
		types[i] = fmt.Sprintf("%d %s", b.Types[typ], typ)
	}
	what := fmt.Sprintf("%d events", b.Count)
	if b.Count == 1 {
		what = "1 event"
	}
	const layout = "2006-01-02 15:04"
	out := fmt.Sprintf("%s from %s to %s UTC could not be delivered in time and are left out: %s. `kaji control status` shows how things are now.", what, b.From.UTC().Format(layout), b.To.UTC().Format(layout), strings.Join(types, ", "))
	for _, w := range b.Waiting {
		out += " " + w.who() + " still waits"
		if w.Since != nil {
			out += " since " + w.Since.UTC().Format(layout) + " UTC"
		}
		for i, n := range w.Needs {
			out += []string{": ", "; "}[min(i, 1)] + needWords(n.Kind) + ": " + n.Text
		}
		out = strings.TrimRight(out, ".") + "."
	}
	if n := len(b.Resolved); n > 0 {
		who := make([]string, n)
		for i, w := range b.Resolved {
			who[i] = w.who()
		}
		out += " No longer waiting: " + strings.Join(who, ", ") + "."
	}
	return out
}

func (w BacklogWait) who() string {
	out := w.Session
	if w.Title != "" {
		out = fmt.Sprintf("%q (%s)", oneLine(w.Title, 60), w.Session)
	}
	if w.HostName != "" {
		out += " on " + w.HostName
	}
	return out
}

// Failure reports whether ev says that something failed.
func (ev *HookEvent) Failure() bool {
	switch {
	case strings.HasSuffix(ev.Type, ".failed"), strings.HasSuffix(ev.Type, "_failed"), ev.Type == HookDaemonConfigError, ev.Type == HookSessionPromptCut:
		return true
	case ev.Swarm != nil:
		return ev.Type == HookSwarmWorkerFinished && ev.Swarm.Outcome == SwarmTaskFailed
	case ev.Cleanup != nil:
		return ev.Cleanup.Outcome == CleanupFailed
	}
	return false
}

// Asks reports whether ev says that a session waits for somebody, or no longer does. Such an event does not wait behind the others.
func (ev *HookEvent) Asks() bool {
	switch ev.Type {
	case HookSessionQuestion, HookSessionPermission, HookSessionStuck, HookSessionResolved:
		return true
	case HookSessionState:
		return ev.State == HookStateNeedsInput
	}
	return false
}

// Stale reports whether ev is too old at now to be delivered by itself.
func (ev *HookEvent) Stale(now time.Time) bool {
	return !ev.Time.IsZero() && now.Sub(ev.Time) > StaleEventAge && ev.Type != HookEventsBacklog
}

// EventLatency sums up how long events took from when they happened until the receiver had them, for the last ones delivered.
type EventLatency struct {
	Count     int   `json:"count"`
	P50Millis int64 `json:"p50Millis"`
	P95Millis int64 `json:"p95Millis"`
	MaxMillis int64 `json:"maxMillis"`
}

// NewEventLatency sums up took, or returns nil without any.
func NewEventLatency(took []time.Duration) *EventLatency {
	if len(took) == 0 {
		return nil
	}
	sorted := slices.Clone(took)
	slices.Sort(sorted)
	at := func(percent int) int64 { return sorted[(len(sorted)*percent+99)/100-1].Milliseconds() }
	return &EventLatency{Count: len(sorted), P50Millis: at(50), P95Millis: at(95), MaxMillis: at(100)}
}

func (l EventLatency) String() string {
	ms := func(n int64) time.Duration { return time.Duration(n) * time.Millisecond }
	return fmt.Sprintf("%s in the middle, %s for 95%%, at most %s, over %d events", ms(l.P50Millis), ms(l.P95Millis), ms(l.MaxMillis), l.Count)
}
