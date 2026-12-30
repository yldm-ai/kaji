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

// StaleEventAge is how old an event may be and still be delivered by itself. An older one is news to nobody and is only counted, whatever its severity. Only what a session still waits for is told however late (eventhooks.expired).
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
	return fmt.Sprintf("%s from %s to %s UTC could not be delivered in time and are left out: %s. `kaji control status` shows how things are now.", what, b.From.UTC().Format(layout), b.To.UTC().Format(layout), strings.Join(types, ", "))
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
