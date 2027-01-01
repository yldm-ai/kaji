//go:build !js

// Package placement measures how busy this machine is against its caps, and picks the least loaded of several hosts for new work.
package placement

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"math"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// cpuSmoothing is the time constant of the CPU reading: a burst, such as a short build or test run, must not turn work away.
	cpuSmoothing = 20 * time.Second
	// cpuMaxGap is how old the previous CPU reading may be to still count.
	cpuMaxGap = time.Minute
	// stolenFades is the time constant in which the share of the CPU that the machine did not get is forgotten. An idle cloud machine out of CPU credits looks free at once, but a build would use up what it earned back within minutes.
	stolenFades = 30 * time.Minute
	// reopenPercent is how far CPU or memory must fall below its cap before a machine that reached it accepts work again.
	reopenPercent = 10
	// reopenShare takes the place of reopenPercent for a cap so low that nothing is that far below it.
	reopenShare = 0.5
	// reopenSessions bounds reopenPercent for the memory of a machine at work: with room for so many sessions it is clear, however small a share of its memory that is.
	reopenSessions = 2
	// idleSessionShare is how much of the memory and the disk space a session is expected to take must be free for the first one on a machine. The expectation is generous, and nothing else would ever free the rest there.
	idleSessionShare = 0.5
	// nearShare is the last part of the CPU or memory cap, which is left to the work that runs already. For the memory it is at most the size of nearSessions sessions, so that a large machine does not keep more free than that.
	nearShare    = 0.1
	nearSessions = 3
	// reservationTTL ends a reservation nobody used, for example because the host that asked for it went away.
	reservationTTL = 2 * time.Minute
	// SettleTime is how long a turn runs before the smoothed readings of its machine show it. Until then it counts with what a session is expected to take: several sessions that are placed within seconds would otherwise all get the same free cores.
	SettleTime = time.Minute
)

// Reading is what the daemon knows about its machine and its work now. Nil values are unknown and do not limit anything.
type Reading struct {
	Cores      int
	CPUPercent *float64
	// CPUFromLoad reports that CPUPercent was derived from Load1 because the
	// host did not provide a busy percentage. A measured CPU percentage takes
	// precedence over a stale load average when deciding whether a host has a
	// free slot.
	CPUFromLoad   bool
	CPUStolen     *float64
	Load1         *float64
	MemoryTotal   uint64
	MemoryPercent *float64
	DiskFree      *uint64

	Running, Workers, Queued int
	// Starting is how many of the running sessions began their turn so recently that the readings do not show what it takes. See SettleTime.
	Starting int
	Draining bool
	// NoAgents means that no provider is ready, and NoGit that git is missing. Sessions can start with neither.
	NoAgents, NoGit bool
}

type gaugeReservation struct {
	id string
	at time.Time
}

// Gauge turns readings into the load of this machine and keeps the reservations of work that is about to start.
type Gauge struct {
	now func() time.Time
	// server is the serverId of the daemon, the value of HostLabelHost.
	server string

	mu           sync.Mutex
	cpu          float64
	cpuAt        time.Time
	lastCPUGap   time.Duration
	lastCPUAlpha float64
	// stolenNow is the smoothed share of the CPU that the machine does not get, and stolen its highest value, which fades.
	stolenNow, stolen float64
	stolenAt          time.Time
	// closed* tracks which caps were reached and are not clear yet.
	closedCPU    bool
	closedMemory bool
	closedDisk   bool
	// Small reservation counts stay inline without map hashing/allocation; >8 spill to reserved.
	inlineRes [8]gaugeReservation
	inlineN   int
	reserved  map[string]time.Time
	// earliest is a lower bound on timestamps currently in reserved.
	earliest time.Time
	// resPrefix and resSeq generate unique reservation IDs without per-call CSPRNG reads.
	resPrefix [17]byte
	resInit   bool
	resSeq    uint64
	// labels and taints are what every load reports. They are built again only when the config has other ones, and never changed afterwards, as the loads that were handed out share them.
	labels, configured map[string]string
	taints             []string
}

func NewGauge() *Gauge {
	return &Gauge{now: time.Now}
}

// NewHostGauge returns the gauge of the daemon with this serverId, by which work can be sent to it.
func NewHostGauge(serverID string) *Gauge {
	g := NewGauge()
	g.server = serverID
	return g
}

func (g *Gauge) nextReservationIDLocked() string {
	if !g.resInit {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		hex.Encode(g.resPrefix[:16], raw[:])
		g.resPrefix[16] = '-'
		g.resInit = true
	}
	g.resSeq++
	var buf [37]byte
	copy(buf[:17], g.resPrefix[:])
	out := strconv.AppendUint(buf[:17], g.resSeq, 10)
	return string(out)
}

// Load is the machine's load for reading r under the caps cfg.
func (g *Gauge) Load(r Reading, cfg protocol.PlacementConfig) protocol.HostLoad {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loadLocked(r, cfg, g.now())
}

func (g *Gauge) reservedCountLocked() int {
	if g.reserved != nil {
		return len(g.reserved)
	}
	return g.inlineN
}

// Reserve keeps room for one session if the machine accepts work. The ID is empty when it does not.
func (g *Gauge) Reserve(r Reading, cfg protocol.PlacementConfig) (id string, load protocol.HostLoad) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	load = g.loadLocked(r, cfg, now)
	if !load.Accepting {
		return "", load
	}
	id = g.nextReservationIDLocked()
	if g.reserved != nil {
		g.reserved[id] = now
	} else if g.inlineN < len(g.inlineRes) {
		g.inlineRes[g.inlineN] = gaugeReservation{id: id, at: now}
		g.inlineN++
	} else {
		g.reserved = make(map[string]time.Time, 16)
		for i := 0; i < g.inlineN; i++ {
			g.reserved[g.inlineRes[i].id] = g.inlineRes[i].at
			g.inlineRes[i] = gaugeReservation{}
		}
		g.inlineN = 0
		g.reserved[id] = now
	}
	if g.earliest.IsZero() || now.Before(g.earliest) {
		g.earliest = now
	}
	load.Reserved = g.reservedCountLocked()
	if n := *load.Slots; n > 0 {
		load.Slots = new(n - 1)
	}
	sessionScore := float64(load.Running+load.Reserved+load.Queued) / float64(load.Caps.MaxSessions)
	if sessionScore > load.Score {
		load.Score = sessionScore
	}
	switch {
	case load.Running+load.Reserved >= load.Caps.MaxSessions:
		load.Reason = protocol.PlacementSessions
		load.Accepting, load.Slots = false, new(0)
	case *load.Slots == 0:
		load.Reason, load.Accepting = protocol.PlacementNoSlot, false
	}
	return id, load
}

// Hold keeps a reservation for as long as most, because its work is being created. Release still ends it.
func (g *Gauge) Hold(id string, most time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	// A reservation counts as made at the time that lets it end after most.
	until := g.now().Add(most - reservationTTL)
	if _, ok := g.reserved[id]; ok {
		g.reserved[id] = until
		return
	}
	for i := range g.inlineN {
		if g.inlineRes[i].id == id {
			g.inlineRes[i].at = until
		}
	}
}

// Release ends a reservation, because its session runs now or never will.
func (g *Gauge) Release(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reserved != nil {
		delete(g.reserved, id)
		if len(g.reserved) == 0 {
			g.earliest = time.Time{}
		}
		return
	}
	for i := 0; i < g.inlineN; i++ {
		if g.inlineRes[i].id == id {
			g.inlineN--
			g.inlineRes[i] = g.inlineRes[g.inlineN]
			g.inlineRes[g.inlineN] = gaugeReservation{}
			if g.inlineN == 0 {
				g.earliest = time.Time{}
			}
			return
		}
	}
}

func (g *Gauge) pruneExpiredLocked(now time.Time) {
	if g.reserved != nil {
		if len(g.reserved) == 0 || now.Sub(g.earliest) <= reservationTTL {
			return
		}
		var nextEarliest time.Time
		for id, at := range g.reserved {
			if now.Sub(at) > reservationTTL {
				delete(g.reserved, id)
			} else if nextEarliest.IsZero() || at.Before(nextEarliest) {
				nextEarliest = at
			}
		}
		g.earliest = nextEarliest
		return
	}
	if g.inlineN == 0 || now.Sub(g.earliest) <= reservationTTL {
		return
	}
	var nextEarliest time.Time
	w := 0
	for i := 0; i < g.inlineN; i++ {
		res := g.inlineRes[i]
		if now.Sub(res.at) > reservationTTL {
			continue
		}
		g.inlineRes[w] = res
		w++
		if nextEarliest.IsZero() || res.at.Before(nextEarliest) {
			nextEarliest = res.at
		}
	}
	for i := w; i < g.inlineN; i++ {
		g.inlineRes[i] = gaugeReservation{}
	}
	g.inlineN = w
	g.earliest = nextEarliest
}

// hostLabelsLocked is the labels every host has with the configured ones on top, and the taints, both apart from the config's own memory.
func (g *Gauge) hostLabelsLocked(cfg protocol.PlacementConfig) (map[string]string, []string) {
	if g.labels == nil || ((len(g.configured) != 0 || len(cfg.Labels) != 0) && !maps.Equal(g.configured, cfg.Labels)) {
		g.configured = maps.Clone(cfg.Labels)
		g.labels = map[string]string{protocol.HostLabelOS: runtime.GOOS, protocol.HostLabelArch: runtime.GOARCH}
		maps.Copy(g.labels, cfg.Labels)
		if g.server != "" {
			g.labels[protocol.HostLabelHost] = g.server
		}
	}
	if (len(g.taints) != 0 || len(cfg.Taints) != 0) && !slices.Equal(g.taints, cfg.Taints) {
		g.taints = slices.Clone(cfg.Taints)
	}
	return g.labels, g.taints
}

func (g *Gauge) loadLocked(r Reading, cfg protocol.PlacementConfig, now time.Time) protocol.HostLoad {
	g.pruneExpiredLocked(now)
	caps := cfg.Effective(r.Cores, r.MemoryTotal)
	caps.Labels, caps.Taints = g.hostLabelsLocked(cfg)
	l := protocol.HostLoad{
		Cores:         r.Cores,
		CPUFromLoad:   r.CPUFromLoad,
		Load1:         r.Load1,
		MemoryPercent: r.MemoryPercent,
		DiskFree:      r.DiskFree,
		Running:       r.Running,
		Reserved:      g.reservedCountLocked(),
		Starting:      min(r.Starting, r.Running),
		Workers:       r.Workers,
		Queued:        r.Queued,
		Caps:          caps,
		CollectedAt:   now.UTC(),
	}
	if r.CPUPercent != nil {
		v := g.smoothCPU(*r.CPUPercent, now)
		l.CPUPercent = &v
	}

	if r.CPUStolen != nil {
		if v := g.holdStolen(*r.CPUStolen, now); v >= 1 {
			l.CPUStolenPercent = &v
		}
	}

	// Queued work counts for the order of hosts, as it runs here next, but not as a session that runs.
	l.Score = float64(l.Running+l.Reserved+l.Queued) / float64(caps.MaxSessions)

	cpu := false
	if l.CPUPercent == nil {
		g.closedCPU = false
	} else {
		v := *l.CPUPercent
		limit := float64(caps.MaxCPUPercent)
		if s := v / limit; s > l.Score {
			l.Score = s
		}
		// A smoothed reading only approaches 100, so it is rounded for a cap of 100 to be reached.
		cpu = updateClosed(&g.closedCPU, math.Round(v) >= limit, v <= reopenAt(limit))
	}

	memory := false
	if l.MemoryPercent == nil {
		g.closedMemory = false
	} else {
		v := *l.MemoryPercent
		limit := float64(caps.MaxMemoryPercent)
		if s := v / limit; s > l.Score {
			l.Score = s
		}
		reopen := reopenAt(limit)
		if l.Running+l.Reserved == 0 {
			// The margin keeps sessions that come and go from opening and closing the machine. Without any, it would only wait for memory that other programs may hold for days.
			reopen = limit
		} else if r.MemoryTotal > 0 {
			room := 100 * reopenSessions * caps.SessionMemoryGB / (float64(r.MemoryTotal) / (1 << 30))
			reopen = max(reopen, limit-room)
		}
		memory = updateClosed(&g.closedMemory, v >= limit, v <= reopen)
	}

	disk := false
	if l.DiskFree != nil {
		least := float64(caps.MinFreeDiskGB) * (1 << 30)
		free := float64(*l.DiskFree)
		reopen := least * protocol.PlacementReopenDisk
		if l.Running+l.Reserved == 0 {
			// As for the memory: no session ends here that would free the margin.
			reopen = least
		}
		disk = updateClosed(&g.closedDisk, free < least, free >= reopen)
	}

	switch {
	case caps.Role == protocol.HostRoleControl:
		l.Reason = protocol.PlacementControlOnly
	case caps.Disabled:
		l.Reason = protocol.PlacementOff
	case r.Draining:
		l.Reason = protocol.PlacementDraining
	case disk:
		l.Reason = protocol.PlacementDisk
	case memory:
		l.Reason = protocol.PlacementMemory
	case cpu:
		l.Reason = protocol.PlacementCPU
	case r.NoGit:
		l.Reason = protocol.PlacementNoGit
	case r.NoAgents:
		l.Reason = protocol.PlacementNoAgents
	case l.Running+l.Reserved >= caps.MaxSessions:
		l.Reason = protocol.PlacementSessions
	}
	l.Accepting = l.Reason == ""
	// When CPU telemetry is unavailable, processes that queue for the cores (or
	// for disk while a full swap keeps them busy) slow new work down even where
	// the rest of the reading looks idle. Work waits until the average is down
	// again, which takes a minute or two after a burst.
	queue := 0.0
	if r.CPUFromLoad {
		queue = l.LoadPerCore()
	}
	if queue > 1 {
		l.Score = max(l.Score, queue)
	}
	l.Slots = new(0)
	if l.Accepting {
		l.NearCap = nearCap(&l, r.MemoryTotal)
	}
	if l.Accepting && queue <= 1 && l.NearCap == "" {
		l.Slots = new(freeSlots(&l, r.MemoryTotal))
	}
	if l.Accepting && *l.Slots == 0 {
		l.Reason, l.Accepting = protocol.PlacementNoSlot, false
	}
	return l
}

// nearCap names the cap that the machine is so close to that it gets no new work, although a session would still fit by its size: what runs there already needs the rest when it grows. It is empty with a clear distance to both.
func nearCap(l *protocol.HostLoad, memoryTotal uint64) string {
	if l.CPUPercent != nil && *l.CPUPercent >= float64(l.Caps.MaxCPUPercent)*(1-nearShare) {
		return protocol.PlacementCPU
	}
	if l.MemoryPercent == nil || memoryTotal == 0 {
		return ""
	}
	gb := float64(memoryTotal) / (1 << 30)
	limit := float64(l.Caps.MaxMemoryPercent) / 100 * gb
	margin := min(limit*nearShare, nearSessions*l.Caps.SessionMemoryGB)
	if l.Running+l.Reserved == 0 && margin < l.Caps.SessionMemoryGB {
		// The system alone brings an idle laptop this close, so freeSlots decides there.
		return ""
	}
	if limit-*l.MemoryPercent/100*gb <= margin {
		return protocol.PlacementMemory
	}
	return ""
}

// freeSlots is how many more sessions fit between what the whole machine uses now, whoever uses it, and its caps. Sessions at work are part of the readings, while reserved ones and those that just started are not yet.
func freeSlots(l *protocol.HostLoad, memoryTotal uint64) int {
	unseen := float64(l.Reserved + l.Starting)
	free := float64(l.Caps.MaxSessions - l.Running - l.Reserved)
	// first makes room for the first session on an idle machine where most of one fits.
	first := func(sessions float64) float64 {
		if l.Running+l.Reserved == 0 && sessions >= idleSessionShare {
			return max(sessions, 1)
		}
		return sessions
	}
	if l.CPUPercent != nil && l.Cores > 0 {
		limit := float64(l.Caps.MaxCPUPercent)
		if l.CPUStolenPercent != nil {
			limit *= 1 - *l.CPUStolenPercent/100
		}
		cores := float64(l.Cores) * (limit - *l.CPUPercent) / 100
		free = min(free, cores/l.Caps.SessionCores-unseen)
	}
	if l.MemoryPercent != nil && memoryTotal > 0 {
		gb := float64(memoryTotal) / (1 << 30) * (float64(l.Caps.MaxMemoryPercent) - *l.MemoryPercent) / 100
		free = min(free, first(gb/l.Caps.SessionMemoryGB)-unseen)
	}
	if l.DiskFree != nil {
		gb := float64(*l.DiskFree)/(1<<30) - float64(l.Caps.MinFreeDiskGB)
		free = min(free, first(gb/l.Caps.SessionDiskGB)-unseen)
	}
	return int(max(free, 0))
}

// reopenAt is the reading at which a machine that reached limit accepts work again.
func reopenAt(limit float64) float64 { return max(limit-reopenPercent, limit*reopenShare) }

// updateClosed remembers that a cap was reached until it is clear again, and reports whether it holds work back.
func updateClosed(closed *bool, reached, clear bool) bool {
	if reached {
		*closed = true
	} else if clear {
		*closed = false
	}
	return *closed
}

// holdStolen smooths the share v of the CPU that the machine did not get, as smoothCPU does, and returns its highest value, less what has faded since.
func (g *Gauge) holdStolen(v float64, now time.Time) float64 {
	gap := now.Sub(g.stolenAt)
	switch {
	case g.stolenAt.IsZero() || gap > cpuMaxGap:
		g.stolenNow = v
	case gap > 0:
		g.stolenNow += (v - g.stolenNow) * (1 - math.Exp(-float64(gap)/float64(cpuSmoothing)))
	}
	g.stolen = max(g.stolenNow, g.stolen*math.Exp(-float64(max(gap, 0))/float64(stolenFades)))
	g.stolenAt = now
	return g.stolen
}

func (g *Gauge) smoothCPU(v float64, now time.Time) float64 {
	gap := now.Sub(g.cpuAt)
	if g.cpuAt.IsZero() || gap > cpuMaxGap {
		g.cpu = v
	} else if gap > 0 {
		alpha := g.lastCPUAlpha
		if gap != g.lastCPUGap {
			alpha = 1 - math.Exp(-float64(gap)/float64(cpuSmoothing))
			g.lastCPUGap = gap
			g.lastCPUAlpha = alpha
		}
		g.cpu += (v - g.cpu) * alpha
	}
	g.cpuAt = now
	return g.cpu
}
