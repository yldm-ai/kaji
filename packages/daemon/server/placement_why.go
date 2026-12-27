//go:build !js

package server

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxRefusalWords bounds what a host's own error adds to the line about a placement.
const maxRefusalWords = 200

// placementStatus is the state of all hosts, with the reason for the next one and the last decision. The control computer knows it.
func (d *Daemon) placementStatus(ctx context.Context) protocol.PlacementStatus {
	if d.isControl() {
		return d.ownPlacementStatus(ctx)
	}
	st, err := d.controlPlacement(ctx)
	if err != nil {
		st = d.ownPlacementStatus(ctx)
		st.Why = st.Control.Name + ", which places new work, does not answer, so it starts here: " + st.Why
	}
	return st
}

// ownPlacementStatus is placementStatus without a question to the control computer.
func (d *Daemon) ownPlacementStatus(ctx context.Context) protocol.PlacementStatus {
	st := d.conn.placer.Status(ctx)
	st.Why, st.Last = whyNext(st), d.conn.lastPlaced.Load()
	if !d.isControl() {
		_, h, err := d.controlLink()
		st.Control = &protocol.PlacementControl{ServerID: d.conn.fleet.Control(), Name: h.Name, Online: err == nil}
	} else if len(st.Hosts) > 1 {
		st.Control = &protocol.PlacementControl{ServerID: d.cfgMgr.ServerID(), Name: st.Hosts[0].Name, Online: true}
	}
	return st
}

// whyNoWork is the line of the digest about a host that takes no work or holds sessions back.
func whyNoWork(h *protocol.PlacementHost) string {
	if h == nil {
		return ""
	}
	var why []string
	if h.Reason != "" {
		why = append(why, placementReason(h.Reason, h.Load, protocol.HostRules{}))
	}
	if l := h.Load; l != nil {
		// The taint of a control computer hides that it is overloaded as well.
		if l.Reason != "" && l.Reason != h.Reason {
			why = append(why, placementReason(l.Reason, l, protocol.HostRules{}))
		}
		if q := l.LoadPerCore(); q > 1 && l.Reason != protocol.PlacementNoSlot {
			why = append(why, fmt.Sprintf("its load average is %.0f on %d cores", *l.Load1, l.Cores))
		}
		if l.Held == 1 {
			why = append(why, "1 session waits to go on")
		} else if l.Held > 1 {
			why = append(why, fmt.Sprintf("%d sessions wait to go on", l.Held))
		}
	}
	return strings.Join(why, "; ")
}

// whyNext says why the next host of st is next, or why none is.
func whyNext(st protocol.PlacementStatus) string {
	var ready []placement.Candidate
	for _, h := range st.Hosts {
		if h.Reason != "" {
			continue
		}
		c := placement.Candidate{Host: placement.Host{ID: h.ID, ServerID: h.ServerID, Name: h.Name}, Load: *h.Load}
		if h.Next {
			ready = slices.Insert(ready, 0, c)
		} else {
			ready = append(ready, c)
		}
	}
	if len(ready) > 0 {
		return whyPlaced(ready[0], ready, st, nil, protocol.HostRules{})
	}
	why := make([]string, len(st.Hosts))
	for i, h := range st.Hosts {
		why[i] = h.Name + ": " + placementReason(h.Reason, h.Load, protocol.HostRules{})
	}
	return "no host takes new work (" + strings.Join(why, "; ") + ")"
}

// whyPlaced says in one line why chosen goes before every other host. ready are the hosts that could be asked, chosen among them, with the loads they were ordered by, st has the reasons of the others, and passed says why a host that was asked, or would have been, did not get the work.
func whyPlaced(chosen placement.Candidate, ready []placement.Candidate, st protocol.PlacementStatus, passed map[string]string, rules protocol.HostRules) string {
	parts := []string{chosen.Name + " " + usedWords(&chosen.Load) + slotWords(&chosen.Load)}
	known := map[string]bool{}
	for _, c := range ready {
		known[c.ID] = true
		if c.ID == chosen.ID {
			continue
		}
		words := c.Name + " " + usedWords(&c.Load)
		if why, ok := passed[c.ID]; ok {
			parts = append(parts, words+" was passed over: "+why)
			continue
		}
		_, by := placement.Compare(&chosen.Load, &c.Load)
		switch by {
		case placement.AdvantageRoom:
			words += " has no free slot"
		case placement.AdvantageLoad:
			words += " is more loaded"
		case placement.AdvantageSlots:
			words += " is as loaded but has fewer free slots"
		case placement.AdvantageSessions:
			words += " is as loaded but runs more sessions"
		default:
			words += " is equal but listed later"
		}
		parts = append(parts, words)
	}
	for _, h := range st.Hosts {
		if !known[h.ID] {
			parts = append(parts, h.Name+" takes no work: "+cmp.Or(passed[h.ID], placementReason(h.Reason, h.Load, rules)))
		}
	}
	return strings.Join(parts, "; ")
}

// usedWords names the share of its limits that a host uses and the reading behind it, such as "at 64% of its limits (CPU 51%)".
func usedWords(l *protocol.HostLoad) string {
	type reading struct {
		share float64
		words string
	}
	var most reading
	add := func(share float64, format string, args ...any) {
		if share > most.share {
			most = reading{share, fmt.Sprintf(format, args...)}
		}
	}
	if l.CPUPercent != nil && l.Caps.MaxCPUPercent > 0 {
		add(*l.CPUPercent/float64(l.Caps.MaxCPUPercent), "CPU %.0f%%", *l.CPUPercent)
	}
	if l.MemoryPercent != nil && l.Caps.MaxMemoryPercent > 0 {
		add(*l.MemoryPercent/float64(l.Caps.MaxMemoryPercent), "memory %.0f%%", *l.MemoryPercent)
	}
	if n := l.Running + l.Reserved + l.Queued; l.Caps.MaxSessions > 0 {
		add(float64(n)/float64(l.Caps.MaxSessions), "%d of %d sessions", n, l.Caps.MaxSessions)
	}
	if q := l.LoadPerCore(); q > 1 {
		add(q, "load average %.0f on %d cores", *l.Load1, l.Cores)
	}
	words := fmt.Sprintf("at %.0f%% of its limits", math.Round(100*l.Score))
	if most.words != "" {
		words += " (" + most.words + ")"
	}
	return words
}

func slotWords(l *protocol.HostLoad) string {
	switch {
	case l.Slots == nil:
		return ""
	case *l.Slots == 1:
		return " with 1 free slot"
	}
	return fmt.Sprintf(" with %d free slots", *l.Slots)
}

// passedOver writes the refusals of hosts for whyPlaced.
func passedOver(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, rules protocol.HostRules) map[string]string {
	out := map[string]string{}
	for _, h := range st.Hosts {
		if refused[h.ID] == "" {
			continue
		}
		out[h.ID] = placementReason(refused[h.ID], h.Load, rules)
		if err := noClone[h.ID]; err != nil && refused[h.ID] == protocol.PlacementNoProject {
			words := []rune("could not clone the project: " + strings.Join(strings.Fields(err.Error()), " "))
			if len(words) > maxRefusalWords {
				words = append(words[:maxRefusalWords], '…')
			}
			out[h.ID] = string(words)
		}
	}
	return out
}
