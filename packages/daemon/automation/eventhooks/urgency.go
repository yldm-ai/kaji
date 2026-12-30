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

// expired returns which of n events are too old to be told by themselves (protocol.HookEvent.Stale) and are only counted. What a session still waits for is told however late, but once: a later event about the same wait that says as much, or its end, takes its place. The end is told late too, unless what it ends was not. at returns nil for an event to leave out, and whether one was told already.
func expired(n int, now time.Time, at func(int) (ev *protocol.HookEvent, told bool)) map[int]bool {
	var old []int
	for i := range n {
		if ev, told := at(i); ev != nil && !told && ev.Stale(now) {
			old = append(old, i)
		}
	}
	if len(old) == 0 {
		return nil
	}
	waits := map[string][]int{}
	for i := range n {
		if ev, _ := at(i); ev != nil && ofWait(ev) {
			waits[ev.Condition()] = append(waits[ev.Condition()], i)
		}
	}
	out := make(map[int]bool, len(old))
	for _, i := range old {
		ev, _ := at(i)
		if !ofWait(ev) {
			// Without a session there is nothing to compare a question with.
			if ev.Session != nil || ev.Type != protocol.HookSessionQuestion && ev.Type != protocol.HookSessionPermission {
				out[i] = true
			}
			continue
		}
		heard, asked := false, false
		over := slices.ContainsFunc(waits[ev.Condition()], func(j int) bool {
			other, told := at(j)
			if j == i {
				return false
			}
			if other.Time.After(ev.Time) || other.Time.Equal(ev.Time) && j > i {
				return covers(other, ev)
			}
			if other.Type != protocol.HookSessionResolved {
				heard, asked = heard || told, true
			}
			return false
		})
		if over || ev.Type == protocol.HookSessionResolved && asked && !heard {
			out[i] = true
		}
	}
	return out
}

// ofWait reports whether ev is about a session that waits for an answer. One that makes no progress is reported as stuck too, but waits for nobody.
func ofWait(ev *protocol.HookEvent) bool {
	return ev.Session != nil && ev.Asks() && (ev.Type != protocol.HookSessionStuck || ev.Stuck == nil || ev.Stuck.Reason == protocol.StuckNoAnswer)
}

// covers reports whether later, a later event about the same wait, makes ev superfluous: the end of the wait does, and so does what names all that the session needs.
func covers(later, ev *protocol.HookEvent) bool {
	switch later.Type {
	case protocol.HookSessionResolved, protocol.HookSessionQuestion, protocol.HookSessionStuck:
		return true
	case protocol.HookSessionState:
		return ev.Type == protocol.HookSessionState || ev.Type == protocol.HookSessionResolved
	}
	return ev.Type == protocol.HookSessionResolved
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
