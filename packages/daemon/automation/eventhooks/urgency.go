//go:build !js

package eventhooks

import (
	"slices"
	"strconv"
	"time"

	"github.com/tidwall/sjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mostUrgent returns the index of the event to handle first among n, or -1: the most severe one, among those what a session waits for, and then the oldest. Those older than protocol.StaleEventAge come after the important ones that are not: behind a reader that falls back, everything new would otherwise arrive as late as the oldest is. at returns nil for an event to leave out. Events about the same protocol.HookEvent.Condition keep their order within the new ones and within the old ones: the earlier one then goes with the urgency of the later one, without pulling an old event ahead of new ones.
func mostUrgent(n int, now time.Time, at func(int) *protocol.HookEvent) int {
	best, first := -1, -1
	var freshConds, oldConds map[string]int
	for i := n - 1; i >= 0; i-- {
		ev := at(i)
		if ev == nil {
			continue
		}
		rank := 2 * protocol.SeverityRank(ev.Severity)
		if ev.Backlog != nil {
			// Its severity says what to look at. It is not urgent.
			rank = 2 * protocol.SeverityRank(protocol.SeverityInfo)
		}
		if ev.Asks() {
			rank++
		}
		c := ev.Condition()
		fresh := now.Sub(ev.Time) <= protocol.StaleEventAge && (c != "" || ev.Important())
		if fresh {
			rank += 2 * len(protocol.Severities)
		}
		if c != "" {
			conds := &oldConds
			if fresh {
				conds = &freshConds
			}
			if *conds == nil {
				*conds = map[string]int{}
			}
			rank = max(rank, (*conds)[c])
			(*conds)[c] = rank
		}
		if rank >= best {
			best, first = rank, i
		}
	}
	return first
}

// expired returns which of n events are too old to be told by themselves (protocol.HookEvent.Stale) and are only counted, and which of those tell where a wait stands: the last question of a session that nothing here ends, and the end of one that was told. A later event about the same wait that says as much takes the place of an earlier one. at returns nil for an event to leave out, and whether one was told already.
func expired(n int, now time.Time, at func(int) (ev *protocol.HookEvent, told bool)) (old map[int]bool, standing []int) {
	for i := range n {
		if ev, told := at(i); ev != nil && !told && ev.Stale(now) {
			if old == nil {
				old = map[int]bool{}
			}
			old[i] = true
		}
	}
	if len(old) == 0 {
		return nil, nil
	}
	waits := map[string][]int{}
	for i := range n {
		if ev, _ := at(i); ev != nil && ofWait(ev) {
			waits[waitKey(ev)] = append(waits[waitKey(ev)], i)
		}
	}
	for i := range n {
		if !old[i] {
			continue
		}
		ev, _ := at(i)
		ends := endsWait(ev)
		if !ofWait(ev) {
			continue
		}
		heard, asked := false, false
		over := slices.ContainsFunc(waits[waitKey(ev)], func(j int) bool {
			other, told := at(j)
			if j == i {
				return false
			}
			if other.Time.After(ev.Time) || other.Time.Equal(ev.Time) && j > i {
				return covers(other, ev)
			}
			if !endsWait(other) {
				heard, asked = heard || told, true
			}
			return false
		})
		if !over && (!ends || heard || !asked) {
			standing = append(standing, i)
		}
	}
	return old, standing
}

// noteStanding names in b where the waits stand that expired found.
func noteStanding(b *protocol.HookBacklog, standing []int, at func(int) *protocol.HookEvent) {
	for _, i := range standing {
		ev := at(i)
		b.AddWait(ev, endsWait(ev))
	}
}

func waitKey(ev *protocol.HookEvent) string { return ev.ServerID + " " + ev.Session.ID }

// asksIn reports whether ev says that a session waits for an answer. One that makes no progress is reported as stuck too, but waits for nobody.
func asksIn(ev *protocol.HookEvent) bool {
	return ev.Session != nil && ev.Asks() && ev.Type != protocol.HookSessionResolved && (ev.Type != protocol.HookSessionStuck || ev.Stuck == nil || ev.Stuck.Reason == protocol.StuckNoAnswer)
}

// ofWait reports whether ev says that a session waits for an answer or no longer does.
func ofWait(ev *protocol.HookEvent) bool { return asksIn(ev) || endsWait(ev) }

// endsWait reports whether ev says that a session no longer waits. Only a control center sends session.resolved; the webhook of a single daemon tells it with the next state.
func endsWait(ev *protocol.HookEvent) bool {
	if ev.Session == nil {
		return false
	}
	switch ev.Type {
	case protocol.HookSessionResolved:
		return true
	case protocol.HookSessionState, protocol.HookSessionArchived:
		return ev.PreviousState == protocol.HookStateNeedsInput && ev.State != protocol.HookStateNeedsInput
	}
	return false
}

// covers reports whether later, a later event about the same wait, makes ev superfluous: the end of the wait does, and so does what names all that the session needs.
func covers(later, ev *protocol.HookEvent) bool {
	if endsWait(later) {
		return true
	}
	switch later.Type {
	case protocol.HookSessionQuestion, protocol.HookSessionStuck:
		return true
	case protocol.HookSessionState:
		return ev.Type == protocol.HookSessionState || endsWait(ev)
	}
	return endsWait(ev)
}

// aged is ev with the ages of its needs as they are at now, as it may have waited since it was made. The end of a wait keeps how long that took.
func aged(ev protocol.HookEvent, now time.Time) protocol.HookEvent {
	if len(ev.Needs) > 0 && ev.Type != protocol.HookSessionResolved {
		ev.Needs = protocol.WithAges(ev.Needs, now)
		ev.Summary = ev.Describe()
	}
	return ev
}

// agedBody is aged for an event that is handed on as it arrived: fields that this version does not know stay.
func agedBody(e FollowedEvent, now time.Time) (FollowedEvent, error) {
	next := aged(e.Event, now)
	if slices.EqualFunc(next.Needs, e.Event.Needs, func(a, b protocol.ControlNeed) bool { return a.AgeSeconds == b.AgeSeconds }) {
		return e, nil
	}
	body, err := sjson.SetBytes(e.Body, "summary", next.Summary)
	for i := range next.Needs {
		if err != nil {
			return e, err
		}
		body, err = sjson.SetBytes(body, "needs."+strconv.Itoa(i)+".ageSeconds", next.Needs[i].AgeSeconds)
	}
	return FollowedEvent{next, body}, err
}
