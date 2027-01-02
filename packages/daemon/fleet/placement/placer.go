//go:build !js

package placement

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// Interval is how often the hosts are asked for their load.
	Interval = 3 * time.Second
	// maxAge is how old a host's load may be for work to go there.
	maxAge = 10 * time.Second
	// askTimeout bounds one request for a host's load.
	askTimeout = 5 * time.Second
)

// Host is a host that new work can go to.
type Host struct {
	// ID is empty for this daemon.
	ID, ServerID, Name string
	Online             bool
	// Busy marks a host that is not online because it is too slow to answer, not because it is away.
	Busy bool
	// Overflow marks a host that gets work only while no other one takes it.
	Overflow bool
	// Cloud marks a cloud node of this daemon.
	Cloud bool
}

// Source lists the hosts, this daemon first, and reads their load.
type Source interface {
	Hosts() []Host
	Load(ctx context.Context, id string) (protocol.HostLoad, error)
}

type reading struct {
	load protocol.HostLoad
	// at is when the load arrived, by this machine's clock. Zero means it never did.
	at time.Time
	// known means that load was read once. It outlives at when the host goes offline, as labels and taints hardly change.
	known    bool
	seenGen  uint64
	outdated bool
	asking   bool
	// history is nil until the host has answered once.
	history *history
	spans   placementHistory
}

// Candidate is a host that takes work, with the load it was judged by.
type Candidate struct {
	Host
	Load protocol.HostLoad
}

// Placer keeps the load of every host and orders the hosts for new work.
type Placer struct {
	src Source
	now func() time.Time

	// refreshing is held during a round of questions.
	refreshing sync.Mutex

	mu           sync.Mutex
	hosts        []Host
	hostReadings []*reading // aligned 1:1 with hosts to avoid per-host map lookups
	readings     map[string]*reading
	// lastChosen is the host whose reservation was most recently observed. It
	// breaks exact ties after that host, so an idle fleet does not keep sending
	// equal work to the first host in the source list. It is nil before the
	// first one, as the ID of this daemon's own host is empty.
	lastChosen *string
	// claims counts, by host, the work that is asking it for room now. See Claim.
	claims           map[string]int
	gen              uint64
	asked            time.Time
	refreshingActive bool
}

func NewPlacer(src Source) *Placer {
	return &Placer{src: src, now: time.Now, readings: map[string]*reading{}, claims: map[string]int{}}
}

// Run keeps the load of all hosts fresh until ctx ends. A daemon without other hosts has nothing to choose from and is only measured for its history, but not while it still starts.
func (p *Placer) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for starting := true; ; starting = false {
		if len(p.src.Hosts()) > 1 || !starting && p.sampleDue() {
			p.Refresh(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Refresh asks every host in reach for its load. Whoever orders the hosts meanwhile waits until all answers are in: choosing earlier would favor the host that answers first. A host that still owes an answer is not asked twice, and one that is slow does not hold up the others for longer than an Interval.
func (p *Placer) Refresh(ctx context.Context) {
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	p.refresh(ctx)
}

type refreshAskItem struct {
	id string
	r  *reading
}

func (p *Placer) askHosts(actx context.Context, cancel context.CancelFunc, toAsk []refreshAskItem, done chan struct{}) {
	var rem atomic.Int32
	rem.Store(int32(len(toAsk)))
	for _, item := range toAsk {
		go func(id string, r *reading) {
			load, err := p.src.Load(actx, id)
			p.mu.Lock()
			r.asking, r.outdated = false, protocol.IsUnsupportedRPCError(err)
			if err == nil {
				r.load, r.at, r.known = load, p.now(), true
				if r.history == nil {
					r.history = &history{}
				}
				r.history.add(&r.load, r.at)
			}
			p.mu.Unlock()
			if rem.Add(-1) == 0 {
				cancel()
				close(done)
			}
		}(item.id, item.r)
	}
}

func (p *Placer) refresh(ctx context.Context) {
	hosts := p.src.Hosts()
	var askBuf [32]refreshAskItem
	toAsk := askBuf[:0]
	if len(hosts) > len(askBuf) {
		toAsk = make([]refreshAskItem, 0, len(hosts))
	}

	p.mu.Lock()
	p.refreshingActive = true
	p.hosts, p.asked = hosts, p.now()
	p.gen++
	gen := p.gen
	if cap(p.hostReadings) < len(hosts) {
		p.hostReadings = make([]*reading, len(hosts))
	} else {
		p.hostReadings = p.hostReadings[:len(hosts)]
	}
	for i, h := range hosts {
		r := p.readings[h.ID]
		if r == nil {
			r = &reading{}
			p.readings[h.ID] = r
		}
		p.hostReadings[i] = r
		r.seenGen = gen
		if !h.Online {
			r.at = time.Time{}
			continue
		}
		if r.asking {
			continue
		}
		r.asking = true
		toAsk = append(toAsk, refreshAskItem{id: h.ID, r: r})
	}
	if len(p.readings) > len(hosts) {
		for id, r := range p.readings {
			if r.seenGen != gen {
				delete(p.readings, id)
			}
		}
	}
	p.mu.Unlock()

	if len(toAsk) > 0 {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTimeout)
		done := make(chan struct{})
		p.askHosts(actx, cancel, toAsk, done)
		select {
		case <-done:
		case <-ctx.Done():
		default:
			timer := time.NewTimer(Interval)
			select {
			case <-done:
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}
	p.mu.Lock()
	// Record the decision after the round, including hosts we could not ask.
	// An interrupted caller does not establish that a host failed.
	if ctx.Err() == nil {
		now := p.now()
		for i, h := range p.hosts {
			r := p.hostReadings[i]
			r.spans.observe(now.Unix(), reasonFor(h, r, now, anyWork), &r.load)
		}
	}
	p.refreshingActive = false
	p.mu.Unlock()
}

// anyWork is work without rules. Taints keep it off a host.
var anyWork protocol.HostRules

// reasonFor says why host h gets no work with these rules, or "".
func reasonFor(h Host, r *reading, now time.Time, rules protocol.HostRules) string {
	switch {
	case h.Busy:
		return protocol.PlacementNoAnswer
	case !h.Online:
		return protocol.PlacementOffline
	case r != nil && r.outdated:
		return protocol.PlacementOutdated
	case r == nil || r.at.IsZero() || now.Sub(r.at) > maxAge:
		return protocol.PlacementNoAnswer
	}
	if protocol.PlacementClosed(r.load.Reason) {
		// Work that tolerates its taints does not get in either.
		return r.load.Reason
	}
	reason := cmp.Or(mismatch(r, rules), r.load.Reason)
	if reason == "" && !r.load.HasRoom() {
		// A daemon that predates this reason accepts work without a free slot.
		return protocol.PlacementNoSlot
	}
	return reason
}

// mismatch says whether the host of r lacks a label or has a taint that keeps this work off it for good.
func mismatch(r *reading, rules protocol.HostRules) string {
	if len(rules.NodeSelector) == 0 && len(r.load.Caps.Taints) == 0 {
		return ""
	}
	reason, _ := rules.Mismatch(r.load.Caps.Labels, r.load.Caps.Taints)
	return reason
}

// Advantage is what puts one host before another.
type Advantage string

const (
	AdvantageRoom     Advantage = "room"     // it has a free slot and the other has none
	AdvantageCores    Advantage = "cores"    // it has the cores for builds and the other is small
	AdvantageLoad     Advantage = "load"     // it uses less of its limits, or will with what is about to start
	AdvantageSlots    Advantage = "slots"    // as loaded, with more free slots
	AdvantageSessions Advantage = "sessions" // as loaded and as roomy, with fewer sessions
	AdvantageNone     Advantage = ""         // the hosts are equal and take turns
)

// Compare orders two hosts that take work: negative when a goes first. by is what decided. Loads are compared in whole percent, so that noise below that does not outweigh the number of free slots, and with what the sessions are expected to take that no reading shows yet.
func Compare(a, b *protocol.HostLoad) (order int, by Advantage) {
	if a.HasRoom() != b.HasRoom() {
		if a.HasRoom() {
			return -1, AdvantageRoom
		}
		return 1, AdvantageRoom
	}
	if small(a) != small(b) {
		if small(b) {
			return -1, AdvantageCores
		}
		return 1, AdvantageCores
	}
	if c := cmp.Compare(math.Round(100*expectedScore(a)), math.Round(100*expectedScore(b))); c != 0 {
		return c, AdvantageLoad
	}
	if c := cmp.Compare(slots(b), slots(a)); c != 0 {
		return c, AdvantageSlots
	}
	if c := cmp.Compare(a.Running+a.Reserved, b.Running+b.Reserved); c != 0 {
		return c, AdvantageSessions
	}
	return 0, AdvantageNone
}

// expectedScore is the score of a host once the sessions that are about to start there, or just did, keep its cores busy. Its free slots count them in the same way. Without them, a host that is one percent less loaded would get work until its sessions alone outweigh that.
func expectedScore(l *protocol.HostLoad) float64 {
	if l.CPUPercent == nil || l.Cores <= 0 || l.Caps.MaxCPUPercent <= 0 {
		return l.Score
	}
	unseen := 100 * float64(l.Reserved+l.Starting) * l.Caps.SessionCores / float64(l.Cores)
	return max(l.Score, (*l.CPUPercent+unseen)/float64(l.Caps.MaxCPUPercent))
}

// small reports a host that builds take too long on, so that it gets what the larger ones have no room for. Without a count of cores nothing is known against it.
func small(l *protocol.HostLoad) bool { return l.Cores > 0 && l.Cores <= protocol.SmallHostCores }

// slots is the number of free slots. A daemon that predates them and accepts work counts as having one, since nothing more is known.
func slots(l *protocol.HostLoad) int {
	if l.Slots == nil {
		return 1
	}
	return *l.Slots
}

// fresh refreshes unless that was just done, and waits for a round that is under way.
func (p *Placer) fresh(ctx context.Context) {
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	p.mu.Lock()
	old := p.asked.IsZero() || p.now().Sub(p.asked) >= Interval
	p.mu.Unlock()
	if old {
		p.refresh(ctx)
	}
}

// lockFresh acquires p.mu after ensuring readings are fresh, skipping p.refreshing on the common fresh path.
func (p *Placer) lockFresh(ctx context.Context) time.Time {
	p.mu.Lock()
	now := p.now()
	if !p.refreshingActive && !p.asked.IsZero() && now.Sub(p.asked) < Interval {
		return now
	}
	p.mu.Unlock()
	p.fresh(ctx)
	p.mu.Lock()
	return p.now()
}

// Order lists the hosts that new work with these rules may go to, the least loaded first, with their loads as they are once the work that is asking them now is there. See Compare and Claim.
func (p *Placer) Order(ctx context.Context, rules protocol.HostRules) []Candidate {
	now := p.lockFresh(ctx)
	defer p.mu.Unlock()
	return p.orderLocked(now, rules)
}

func (p *Placer) orderLocked(now time.Time, rules protocol.HostRules) []Candidate {
	out := make([]Candidate, 0, len(p.hosts))
	for i, h := range p.hosts {
		if r := p.hostReadings[i]; reasonFor(h, r, now, rules) == "" {
			out = append(out, Candidate{Host: h, Load: withClaims(r.load, p.claims[h.ID])})
		}
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		if a.Overflow != b.Overflow {
			return overflowLast(a.Overflow)
		}
		if c, _ := Compare(&a.Load, &b.Load); c != 0 {
			return c
		}
		return cmp.Compare(p.tieRankLocked(a.ID), p.tieRankLocked(b.ID))
	})
	return out
}

// overflowLast orders two hosts of which only one is for overflow, and a tells whether the first is that.
func overflowLast(a bool) int {
	if a {
		return 1
	}
	return -1
}

// tieStartLocked returns the index in p.hosts just after the host that most
// recently accepted a reservation, or 0 before the first reservation or when
// that host is no longer listed.
func (p *Placer) tieStartLocked() int {
	if p.lastChosen != nil {
		for i, h := range p.hosts {
			if h.ID == *p.lastChosen {
				return (i + 1) % max(len(p.hosts), 1)
			}
		}
	}
	return 0
}

// tieRankLocked starts just after the host that most recently accepted a
// reservation. Before the first reservation it preserves the source order.
func (p *Placer) tieRankLocked(id string) int {
	start := p.tieStartLocked()
	for i, h := range p.hosts {
		if h.ID == id {
			return (i - start + len(p.hosts)) % len(p.hosts)
		}
	}
	return len(p.hosts)
}

// Note replaces what is known about a host with the load it just answered with.
func (p *Placer) Note(id string, load protocol.HostLoad) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.noteLocked(id, load)
}

func (p *Placer) noteLocked(id string, load protocol.HostLoad) {
	if r := p.readings[id]; r != nil {
		r.load, r.at, r.known = load, p.now(), true
	}
}

// Closed reports whether a user had closed the host to placed work when it was last read, which may be long ago for one that is offline.
func (p *Placer) Closed(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.readings[id]
	return r != nil && r.known && protocol.PlacementClosed(r.load.Reason)
}

// Last returns what the host last told of itself, which may be long ago for one that is offline. It is empty for a host that never answered.
func (p *Placer) Last(id string) protocol.HostLoad {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.readings[id]; r != nil && r.known {
		return r.load
	}
	return protocol.HostLoad{}
}

// NoteChosen records a host that accepted a reservation, so exact ties rotate
// after real placements rather than after capability or repository refusals.
func (p *Placer) NoteChosen(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readings[id] != nil {
		p.lastChosen = &id
	}
}

// Status lists all hosts with their load, and why they get no work that has no rules. Next is the host that Order puts first for such work. A host that was added, renamed or came back since the last round is asked at once, as whoever did that goes on with it right away.
func (p *Placer) Status(ctx context.Context) protocol.PlacementStatus {
	hosts := p.src.Hosts()
	now := p.lockFresh(ctx)
	defer p.mu.Unlock()
	if !slices.Equal(p.hosts, hosts) {
		p.mu.Unlock()
		p.Refresh(ctx)
		p.mu.Lock()
		now = p.now()
	}
	return p.statusLocked(now, anyWork)
}

// StatusFor is Status for work with these rules, from the readings at hand: it asks no host. A host that such work may never go to says so even while it is offline, as far as its labels and taints were read before, so that nobody waits for it.
func (p *Placer) StatusFor(rules protocol.HostRules) protocol.PlacementStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.statusLocked(p.now(), rules)
	for i := range st.Hosts {
		h, r := &st.Hosts[i], p.hostReadings[i]
		if r == nil || !r.known {
			continue
		}
		if never := mismatch(r, rules); never != "" {
			load := r.load
			h.Reason, h.Load = never, &load
		}
	}
	return st
}

func (p *Placer) statusLocked(now time.Time, rules protocol.HostRules) protocol.PlacementStatus {
	st := protocol.PlacementStatus{Hosts: make([]protocol.PlacementHost, len(p.hosts))}
	loads := make([]protocol.HostLoad, 0, len(p.hosts))
	next, nextRank := -1, 0
	start := p.tieStartLocked()
	for i, h := range p.hosts {
		r := p.hostReadings[i]
		out := protocol.PlacementHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Overflow: h.Overflow, Cloud: h.Cloud, Reason: reasonFor(h, r, now, rules)}
		if r != nil && !r.at.IsZero() {
			loads = append(loads, r.load)
			out.Load = &loads[len(loads)-1]
		}
		st.Hosts[i] = out
		if out.Reason != "" {
			continue
		}
		rank := (i - start + len(p.hosts)) % len(p.hosts)
		if next >= 0 {
			c, _ := Compare(out.Load, st.Hosts[next].Load)
			if out.Overflow != st.Hosts[next].Overflow {
				c = overflowLast(out.Overflow)
			}
			if c > 0 || c == 0 && rank >= nextRank {
				continue
			}
		}
		next, nextRank = i, rank
	}
	if next >= 0 {
		st.Hosts[next].Next = true
	}
	return st
}
