//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/repo/repowatch"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	controlWatchTimeout = 15 * time.Second
	controlWatchRetry   = 5 * time.Second
	// controlDetailsTimeout bounds how long a digest or a status waits for the details of the hosts.
	controlDetailsTimeout = 5 * time.Second
	// controlProgressEvery is the least time between two session.progress of a session. A change of its phase and what it needs are sent at once.
	controlProgressEvery = 5 * time.Minute
	// controlTick is how often the center looks whether a digest is due and whether the config changed its role.
	controlTick = 5 * time.Second
	// controlSleepGap is the time without a tick after which the computer is taken to have slept. A long digest stays below it.
	controlSleepGap = time.Minute
	// controlRefreshTimeout bounds how long a digest or a status waits for the hosts of idle tasks.
	controlRefreshTimeout = 5 * time.Second
	// controlReaderGone is how long after its last question a reader of the events still counts as one.
	controlReaderGone = 5 * time.Minute
)

var (
	errNoControlCenter  = errors.New("this daemon is not a control center")
	errNoControlWebhook = errors.New("the control center has no webhook; set control_center.webhook_url in its config.yaml")
)

// controlCenter merges the events of this daemon and of its connected hosts, keeps the state they add up to and the register of tasks (control_tasks.go), and posts to the configured webhook. It changes nothing about where work goes, and all it does to a session is to have its daemon answer routine asks (control_answers.go), unless its brain is on (brain.go). While the role is off it follows this daemon only, which costs nothing and sends nothing.
type controlCenter struct {
	d       *Daemon
	sender  *eventhooks.Sender
	journal *eventhooks.Journal
	local   *controlHost
	stopped context.Context
	stop    context.CancelFunc

	// choosing makes reading the setting and taking the role for it one step. It is taken before mu.
	choosing sync.Mutex

	// mu is taken after the locks of eventHooks.
	mu     sync.Mutex
	closed bool
	// enabled is the role as the hosts were last followed with, and wanted the setting as it was last read.
	enabled, wanted bool
	hosts           map[string]*controlHost // by connected host ID
	hostByServerID  map[string]*controlHost // reverse index: serverID -> *controlHost
	tasks           map[string]store.ControlTask
	taskBySession   map[[2]string]string // reverse index: [serverID, sessionID] -> task key
	taskOrder       []string             // cached task keys sorted by (RegisteredAt, Key)
	taskOrderValid  bool
	taskOrderCount  int
	// keys serializes what is done to one task; a lock is a full channel.
	keys map[string]chan struct{}
	// nextDigest is zero while no digest is due.
	nextDigest time.Time
	// lastDigest is what the last sent digest said (digestKeyLocked).
	lastDigest string
	// lastTick is when tick last ran, by the wall clock, which goes on while the computer sleeps.
	lastTick time.Time
	// branches holds what git said about the directories of this daemon's sessions.
	branches branchReads
	// merges are the merged pull requests that hosts reported and takeMerges has to pass on.
	merges []repowatch.Event
	// saved is what the last run knew of the hosts, until they are watched again (control_state.go).
	saved map[string]savedControlHost
	// resumeAt is when this daemon's own sessions are compared with resume, their states at the end of the last run, and atStart has those they had when this one began.
	resumeAt        time.Time
	resume, atStart map[string]protocol.ControlSession
	// untold says that the center just got the role, so nobody was told here of this daemon's sessions that wait already.
	untold bool
	// restored says that the last run had the role too, and its state was read.
	restored bool
	saveMu   sync.Mutex
	// written is the content of the state file. stateRev increments on any mutation to persisted state under c.mu.
	written  []byte
	stateRev uint64
	savedRev uint64
	// rollouts follows the versions of the hosts, and following waits for its goroutine.
	rollouts  *controlRollouts
	following sync.WaitGroup
	// brain acts on what the center sees (brain.go).
	brain *fleetBrain
}

type sentProgress struct {
	at       time.Time
	progress *protocol.SessionProgress
}

// controlHost is the last known state of one daemon.
type controlHost struct {
	id, serverID, name, err string
	// version is the version of Kaji it runs, or ran when it was last online.
	version  string
	online   bool
	sessions map[string]protocol.ControlSession
	load     *protocol.HookHost
	gc       *protocol.GCSummary

	// cli is the link being watched, nil while the host is offline.
	cli   *client.Client
	epoch string
	seq   int64
	// ready is set once the watch was answered; events that overtake the answer wait in pending.
	ready   bool
	pending []protocol.ControlEvent
	// pendingOverflow means events arrived faster than the first watch could be answered.
	// The next watch must catch up from h.seq instead of treating the snapshot as complete.
	pendingOverflow bool
	// offline runs from the loss of the link until the host is reported offline.
	offline         *time.Timer
	reportedOffline bool

	// stopped holds since when a session is waiting_input that was in another state before, until that is reported.
	stopped map[string]time.Time
	// escalated holds, by session, the request that session.stuck was sent for.
	escalated map[string]time.Time
	// told holds, by session, the waits that session.resolved is still to end (control_waits.go).
	told map[string]toldWait
	// answers holds, by session, the routine asks it had answered.
	answers map[string]*routineAnswers
	// diskLow is the worst level that was sent for the disk during the shortage.
	diskLow string
	// reportsProgress says that the daemon tells of the progress of its sessions. stalled holds, by session, the last progress that session.stuck was sent for, and followedSince is from when on a lack of progress counts: the center may just have started, or the computer have slept.
	reportsProgress bool
	stalled         map[string]time.Time
	followedSince   time.Time
	// progressSent has the progress of a session that was last sent, and progressHeld the newest one since that waits for its turn.
	progressSent map[string]sentProgress
	progressHeld map[string]protocol.HookEvent
	// details is the last answer to control.host.request.
	details *protocol.HostDetails
	// underPressure is what host.pressure said last, and pressureChanged since when load says otherwise; zero while they agree.
	underPressure   bool
	pressureChanged time.Time
	// severe says that a severe shortage of CPU or memory was sent during the shortage.
	severe bool
}

func (h *controlHost) setSessions(sessions []protocol.ControlSession) {
	last := h.sessions
	h.sessions = make(map[string]protocol.ControlSession, len(sessions))
	for _, s := range sessions {
		h.put(s, last[s.ID], time.Now())
	}
}

// put stores s, whose last known state is last. A host too old to say since when a session waits is taken to have asked when the center first heard of it.
func (h *controlHost) put(s, last protocol.ControlSession, heard time.Time) {
	switch {
	case !protocol.StateAsks(s.State):
		s.NeedsInputSince = nil
	case s.NeedsInputSince != nil:
	case last.State == s.State && last.NeedsInputSince != nil:
		s.NeedsInputSince = last.NeedsInputSince
	default:
		heard = heard.UTC()
		s.NeedsInputSince = &heard
	}
	h.sessions[s.ID] = s
}

// current says whether h's state is known to be up to date.
func (c *controlCenter) current(h *controlHost) bool { return h == c.local || h.online && h.ready }

func (h *controlHost) stopTimer() {
	if h.offline != nil {
		h.offline.Stop()
		h.offline = nil
	}
}

func newControlCenter(d *Daemon, sessions []protocol.ControlSession) *controlCenter {
	serverID := d.cfgMgr.ServerID()
	c := &controlCenter{
		d:              d,
		sender:         eventhooks.New(serverID, filepath.Join(d.cfgMgr.HomeDir(), "control-webhook-queue.json"), func() protocol.EventWebhookConfig { return d.cfgMgr.Config().ControlCenter.Webhook() }, d.standingFleetWait, d.logger()),
		journal:        eventhooks.OpenJournal(filepath.Join(d.cfgMgr.HomeDir(), "control-events.jsonl"), d.logger()),
		local:          &controlHost{serverID: serverID, version: Version, name: d.ownName(), online: true, load: &protocol.HookHost{Level: protocol.PressureNone}, gc: d.gc.lastFreed(), reportsProgress: true, followedSince: time.Now()},
		hosts:          map[string]*controlHost{},
		hostByServerID: map[string]*controlHost{},
		tasks:          map[string]store.ControlTask{},
		taskBySession:  map[[2]string]string{},
		keys:           map[string]chan struct{}{},
		stateRev:       1,
	}
	c.stopped, c.stop = context.WithCancel(context.Background())
	c.wanted = c.config().Enabled
	c.rollouts = newControlRollouts(c)
	c.brain = newFleetBrain(c)
	tasks, err := d.store.ListControlTasks()
	if err != nil {
		d.logger().Error("control center: read tasks", "error", err)
	}
	for _, t := range tasks {
		c.setTaskLocked(t)
	}
	c.local.setSessions(sessions)
	c.syncTasksLocked(c.local)
	c.loadState(time.Now())
	return c
}

// start follows the hosts and sends the digests until close.
func (c *controlCenter) start() {
	c.hostsChanged()
	c.following.Go(func() { c.rollouts.run(c.stopped) })
	c.following.Go(func() { c.brain.run(c.stopped) })
	go func() {
		t := time.NewTicker(controlTick)
		defer t.Stop()
		for {
			select {
			case <-c.stopped.Done():
				return
			case now := <-t.C:
				c.d.pages.sync()
				c.d.tailnetEntry.sync()
				c.tick(now)
				c.saveState()
			}
		}
	}()
}

func (c *controlCenter) close() {
	c.stop()
	c.following.Wait()
	c.mu.Lock()
	c.closed = true
	for _, h := range c.hosts {
		h.stopTimer()
	}
	c.mu.Unlock()
	c.saveState()
	c.journal.Close()
	c.sender.Close(eventHookCloseGrace)
}

// wants reports whether anybody is told of events of this type: the webhook, or those who read the journal.
func (c *controlCenter) wants(eventType string) bool {
	return c.d.isControl() && (c.sender.Wants(eventType) || c.config().Reports(eventType))
}

// emit sends ev to the webhook and keeps it for those who read the events here. A computer without the role sends nothing: control.moved was the last event there, and its own ones would make the file of its receiver look as if the fleet still reported to it.
func (c *controlCenter) emit(ev protocol.HookEvent) {
	if !c.d.isControl() {
		return
	}
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	ev.ServerID = cmp.Or(ev.ServerID, c.local.serverID)
	if c.config().Reports(ev.Type) {
		c.journal.Add(ev)
	}
	c.sender.Emit(ev)
}

// digested reports whether anybody gets the digests.
func (c *controlCenter) digested(cfg protocol.ControlCenterConfig) bool {
	return cfg.Webhook().URL != "" || cfg.Enabled && c.journal.ReadSince(controlReaderGone)
}

// events answers a reader of the events.
func (c *controlCenter) events(ctx context.Context, req protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error) {
	res := c.journal.Read(ctx, req, protocol.ControlEventsWait)
	if !c.on() {
		// The control moved while the reader waited. It asks the new control computer next.
		return protocol.ControlEventsResponse{}, c.d.errNotControl()
	}
	res.ServerID, res.Name = c.local.serverID, c.d.ownName()
	return res, nil
}

func (c *controlCenter) config() protocol.ControlCenterConfig {
	return c.d.cfgMgr.Config().ControlCenter
}

// on reports whether this daemon is the control center: it is set to be one, and is the control computer.
func (c *controlCenter) on() bool { return c.config().Enabled && c.d.isControl() }

// takeUpSetting takes the role when somebody turned the setting on here since it was last read, after the choice of the other computer.
func (c *controlCenter) takeUpSetting() protocol.ControlCenterConfig {
	c.choosing.Lock()
	defer c.choosing.Unlock()
	cfg := c.config()
	c.mu.Lock()
	chosen := cfg.Enabled && !c.wanted
	c.wanted = cfg.Enabled
	c.mu.Unlock()
	if chosen && c.d.sharesHosts() && !c.d.isControl() {
		if err := c.d.conn.fleet.Promote(); err != nil {
			c.d.logger().Error("become the control computer", "error", err)
		}
	}
	return cfg
}

// promote turns the setting on and takes the role. The next tick does not take that for a new choice, which would undo one made elsewhere since.
func (c *controlCenter) promote() error {
	c.choosing.Lock()
	defer c.choosing.Unlock()
	if _, err := c.d.cfgMgr.UpdateConfig(func(cfg *protocol.DaemonConfig) { cfg.ControlCenter.Enabled = true }); err != nil {
		return err
	}
	c.mu.Lock()
	c.wanted = true
	c.mu.Unlock()
	return c.d.conn.fleet.Promote()
}

// takeUpRole follows the hosts, or no longer follows them, when the role or the setting changed since they were last followed.
func (c *controlCenter) takeUpRole() protocol.ControlCenterConfig {
	cfg := c.takeUpSetting()
	c.mu.Lock()
	changed := c.on() != c.enabled
	c.mu.Unlock()
	if changed {
		c.hostsChanged()
	}
	return cfg
}

// tick takes up a changed role, reports what has lasted too long, and sends the digest when it is due and says something. The first one goes out a whole interval after the center started or got its webhook.
func (c *controlCenter) tick(now time.Time) {
	cfg := c.takeUpRole()
	// The config was validated when it was read.
	interval, _ := cfg.Digest()
	c.mu.Lock()
	if wall := now.Round(0); !c.lastTick.IsZero() && wall.Sub(c.lastTick) > controlSleepGap {
		c.local.followedSince = now
	}
	c.lastTick = now.Round(0)
	c.resumeLocalLocked(now)
	if c.untold && c.enabled && c.atStart == nil {
		c.untold = false
		c.waitingLocked(c.local)
	}
	for _, h := range c.hostsLocked() {
		c.stoppedLocked(h, now)
		c.answerLocked(h, cfg, now)
		c.escalateLocked(h, cfg, now)
		c.stallLocked(h, cfg, now)
		c.progressDueLocked(h, now)
		c.pressureLocked(h, cfg, now)
	}
	due := false
	switch latest := now.Add(interval); {
	case interval == 0 || !c.digested(cfg):
		if !c.nextDigest.IsZero() {
			c.nextDigest = time.Time{}
			c.stateRev++
		}
	case c.nextDigest.IsZero() || c.nextDigest.After(latest):
		c.nextDigest = latest
		c.stateRev++
	case !now.Before(c.nextDigest):
		due, c.nextDigest = true, latest
		c.stateRev++
	}
	c.mu.Unlock()
	if due {
		digest := c.digest(c.stopped)
		c.mu.Lock()
		news := cfg.DigestUnchanged || len(digest.NeedsInput) > 0 || len(digest.Blocked) > 0 || len(digest.PullRequests) > 0 || c.digestKeyLocked(digest) != c.lastDigest
		c.mu.Unlock()
		if news {
			c.emitDigest(digest)
		}
		if n := len(digest.PullRequests); n > 0 {
			// The next periodic digest has only newer ones.
			c.d.pulls.watcher.Forget(digest.PullRequests[n-1].ID)
		}
	}
}

// stoppedLocked sends session.question for the sessions of h that came to a stop and go on only when somebody says so. It waits for a moment, as a session looks like that too until its daemon has taken it up again after a restart.
func (c *controlCenter) stoppedLocked(h *controlHost, now time.Time) {
	if !c.current(h) {
		return
	}
	for id, since := range h.stopped {
		if now.Sub(since) < controlResumeAfter {
			continue
		}
		delete(h.stopped, id)
		c.stateRev++
		if s, ok := h.sessions[id]; ok {
			// Not now, which stoppedAtOnceLocked puts ahead: the question would seem to come after its answer.
			c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionQuestion, Session: &s.HookSession, State: s.State, NeedsInputSince: &since})
		}
	}
}

// escalateLocked sends session.stuck, once per request, for the sessions of h that have waited for an answer too long. A host that is away is left out: whether its sessions still wait is not known until it is back.
func (c *controlCenter) escalateLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	for id, since := range h.escalated {
		if at, ok := h.waitingSince(h.sessions[id]); !ok || !at.Equal(since) {
			delete(h.escalated, id)
			c.stateRev++
		}
	}
	after, _ := cfg.StuckAfter()
	if after == 0 || !c.current(h) || !c.wants(protocol.HookSessionStuck) {
		return
	}
	type candidate struct {
		s     protocol.ControlSession
		since time.Time
		stuck *protocol.ControlStuck
	}
	var ready []candidate
	for _, s := range h.sessions {
		since, ok := h.waitingSince(s)
		if !ok {
			continue
		}
		if _, sent := h.escalated[s.ID]; sent {
			continue
		}
		if stuck := protocol.NoAnswer(since, now, after); stuck != nil {
			ready = append(ready, candidate{s: s, since: since, stuck: stuck})
		}
	}
	if len(ready) == 0 {
		return
	}
	if len(ready) > 1 {
		slices.SortFunc(ready, func(a, b candidate) int {
			return cmp.Or(a.since.Compare(b.since), cmp.Compare(a.s.ID, b.s.ID))
		})
	}
	if h.escalated == nil {
		h.escalated = make(map[string]time.Time, len(ready))
	}
	for _, r := range ready {
		since := r.since
		h.escalated[r.s.ID] = since
		c.stateRev++
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionStuck, Session: &r.s.HookSession, State: r.s.State, NeedsInputSince: &since, Needs: r.s.AllNeeds(), Progress: r.s.Progress, Stuck: r.stuck})
	}
}

// stallLocked sends session.stuck for the unfinished sessions of h that have shown no progress for too long, once until they do again.
func (c *controlCenter) stallLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	after, _ := cfg.ProgressAfter()
	if after == 0 || !h.reportsProgress || !c.current(h) || !c.wants(protocol.HookSessionStuck) {
		return
	}
	for id := range h.stalled {
		if _, ok := h.sessions[id]; !ok {
			delete(h.stalled, id)
			c.stateRev++
		}
	}
	if len(h.sessions) == 0 {
		return
	}
	type stalledItem struct {
		id string
		s  protocol.ControlSession
		at time.Time
	}
	var pending []stalledItem
	var childProgress map[string]time.Time
	childProgressBuilt := false
	for id, s := range h.sessions {
		ownAt := s.ProgressAt
		if ownAt == nil {
			continue
		}
		// Fast reject using own ProgressAt: child progress can only move at forward, never backward.
		if s.State != protocol.HookStateRunning && s.State != protocol.HookStateWaiting &&
			s.State != protocol.HookStateDone && s.State != protocol.HookStateWaitingInput {
			continue
		}
		if s.State == protocol.HookStateWaiting && phaseOf(s.Progress) == protocol.PhaseDone {
			// It is finished, and what it left running, such as a development server, makes no progress.
			continue
		}
		if s.State == protocol.HookStateDone || s.State == protocol.HookStateWaitingInput {
			phase := phaseOf(s.Progress)
			if phase == "" || phase == protocol.PhaseDone {
				continue
			}
		}
		if s.WaitingSince() != nil {
			continue
		}
		ownCounted := *ownAt
		if h.followedSince.After(ownCounted) {
			ownCounted = h.followedSince
		}
		if now.Sub(ownCounted) < after {
			continue
		}
		at := *ownAt
		if s.State == protocol.HookStateWaiting {
			if !childProgressBuilt {
				childProgressBuilt = true
				for _, child := range h.sessions {
					if child.ParentSessionID != "" && child.ProgressAt != nil && child.ProgressAt.After(childProgress[child.ParentSessionID]) {
						if childProgress == nil {
							childProgress = make(map[string]time.Time)
						}
						childProgress[child.ParentSessionID] = *child.ProgressAt
					}
				}
			}
			if cp, ok := childProgress[id]; ok && cp.After(at) {
				at = cp
			}
		}
		counted := at
		if h.followedSince.After(counted) {
			counted = h.followedSince
		}
		if sent, ok := h.stalled[id]; ok && sent.Equal(at) || now.Sub(counted) < after {
			continue
		}
		pending = append(pending, stalledItem{id: id, s: s, at: at})
	}
	if len(pending) == 0 {
		return
	}
	if len(pending) > 1 {
		slices.SortFunc(pending, func(a, b stalledItem) int { return cmp.Compare(a.id, b.id) })
	}
	if h.stalled == nil {
		h.stalled = make(map[string]time.Time, len(pending))
	}
	for _, item := range pending {
		h.stalled[item.id] = item.at
		c.stateRev++
		at := item.at
		stuck := protocol.NoProgress(item.s.State, phaseOf(item.s.Progress), false, &at, now, after)
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionStuck, Session: &item.s.HookSession, State: item.s.State, Progress: item.s.Progress, Stuck: stuck})
	}
}

func phaseOf(p *protocol.SessionProgress) string {
	if p == nil {
		return ""
	}
	return p.Phase
}

// progressAt is the last sign of progress that counts for s. A session that waits for the ones it started gets on when they do.
func (h *controlHost) progressAt(s protocol.ControlSession) *time.Time {
	at := s.ProgressAt
	if s.State != protocol.HookStateWaiting || at == nil {
		return at
	}
	for _, child := range h.sessions {
		if child.ParentSessionID == s.ID && child.ProgressAt != nil && child.ProgressAt.After(*at) {
			at = child.ProgressAt
		}
	}
	return at
}

// askingSessions lists the sessions of h that wait for an answer, or said what they need and work on, the longest wait first.
func askingSessions(h *controlHost) []protocol.ControlSession {
	var out []protocol.ControlSession
	for _, s := range h.sessions {
		if s.AskedSince() != nil {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b protocol.ControlSession) int {
		return cmp.Or(a.AskedSince().Compare(*b.AskedSince()), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// diskLevel is the level of load when the machine is short of disk, else empty.
func diskLevel(load *protocol.HookHost) string {
	if load.Pressure == nil || load.Pressure.Kind != protocol.PressureDisk {
		return ""
	}
	return load.Level
}

// pressureLocked sends host.pressure once h has been at a level to report for long enough, and again once it has been below it for as long. What happens in between is noise. A full disk is not: it does not pass by itself, so a low one is sent at once, and once more when it gets severe.
func (c *controlCenter) pressureLocked(h *controlHost, cfg protocol.ControlCenterConfig, now time.Time) {
	if !c.current(h) || !c.wants(protocol.HookHostPressure) {
		return
	}
	load := h.load
	if load == nil {
		load = &protocol.HookHost{Level: protocol.PressureNone}
	}
	disk := diskLevel(load)
	if disk != "" && disk != h.diskLow && h.diskLow != protocol.PressureSevere {
		h.diskLow, h.underPressure, h.pressureChanged = disk, true, time.Time{}
		c.stateRev++
		c.sendLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
		return
	}
	if load.Level == protocol.PressureSevere && !h.severe && disk == "" && cfg.PressureAfter == "" {
		// Sessions suffer already. How long it lasts only decides when it counts as over.
		h.severe, h.underPressure, h.pressureChanged = true, true, time.Time{}
		c.stateRev++
		c.sendLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
		return
	}
	under := disk != "" || cfg.ReportsPressure(load.Level)
	if under == h.underPressure {
		h.pressureChanged = time.Time{}
		return
	}
	if h.pressureChanged.IsZero() {
		h.pressureChanged = now
	}
	if after, _ := cfg.PressureSustain(); now.Sub(h.pressureChanged) >= after {
		h.underPressure, h.pressureChanged = under, time.Time{}
		if !under {
			h.diskLow, h.severe = "", false
		}
		c.stateRev++
		c.sendLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
	}
}

// sendDigest builds the digest and queues it for the webhook.
func (c *controlCenter) sendDigest(ctx context.Context) protocol.ControlDigest {
	digest := c.digest(ctx)
	c.emitDigest(digest)
	return digest
}

func (c *controlCenter) emitDigest(digest protocol.ControlDigest) {
	c.mu.Lock()
	if key := c.digestKeyLocked(digest); key != c.lastDigest {
		c.lastDigest = key
		c.stateRev++
	}
	c.mu.Unlock()
	c.emit(protocol.HookEvent{Type: protocol.HookControlDigest, HostName: c.d.ownName(), Digest: &digest})
}

// digestKeyLocked is what a digest says apart from pull requests, which are news each time, and from what changes all the time: the load, of which only a reported pressure counts, freed disk space, the wording of a connection error, how long a session has waited and what it does at the moment. How far a session is counts.
func (c *controlCenter) digestKeyLocked(digest protocol.ControlDigest) string {
	digest.NeedsInput, digest.Blocked, digest.Inbox, digest.PullRequests, digest.FinishedEarlier = nil, nil, nil, nil, 0
	digest.Sessions, digest.TaskLedger = sessionsNews(digest.Sessions), ledgerNews(digest.TaskLedger)
	if r := digest.Rollout; r != nil {
		// Whether a host is away at the moment is no news about a rollout.
		key := protocol.HookRollout{Version: r.Version, Commit: r.Commit}
		for _, h := range r.Hosts {
			key.Hosts = append(key.Hosts, protocol.RolloutHost{ServerID: h.ServerID, Name: h.Name, Version: h.Version})
		}
		digest.Rollout = &key
	}
	digest.Hosts = slices.Clone(digest.Hosts)
	for i := range digest.Hosts {
		d := &digest.Hosts[i]
		// What changes in the details is an event of its own. The placement has a reading of the load, and gives it as the reason why a host takes no work.
		d.Load, d.Placement, d.GC, d.Details = nil, nil, nil, nil
		if !d.Online {
			d.Error = ""
		}
		if h := c.hostOfLocked(d.ServerID); h != nil && h.underPressure {
			d.Load = &protocol.HookHost{Level: protocol.PressureSevere}
		}
	}
	key, _ := marshalWireJSON(&digest)
	return string(key)
}

// emitLocked records what ev says about h and sends it on if it is news to whoever manages the work.
func (c *controlCenter) emitLocked(h *controlHost, ev protocol.HookEvent) {
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	asked, archived := false, false
	if ev.Session != nil {
		defer c.resolvedLocked(h, *ev.Session)
	}
	switch ev.Type {
	case protocol.HookSessionStarted:
		if s, ok := h.sessions[ev.Session.ID]; ok && h.reportsProgress {
			s.ProgressAt = &ev.Time
			h.sessions[s.ID] = s
			c.stateRev++
		}
	case protocol.HookSessionProgress:
		last, known := h.sessions[ev.Session.ID]
		if !known {
			return
		}
		next := last
		next.HookSession, next.Progress, next.ProgressAt = *ev.Session, ev.Progress, &ev.Time
		h.sessions[last.ID] = next
		c.stateRev++
		if !c.phaseLocked(h, last, ev) {
			c.progressLocked(h, ev, time.Now())
		}
		// A session can say what it needs and work on with the rest. When it has stopped, the change of its state asks.
		c.askedAtWorkLocked(h, last, ev)
		return
	case protocol.HookSessionState:
		last, known := h.sessions[ev.Session.ID]
		// A need that was told while the session worked on is told again when it stops, since only then does it wait for that. Once is enough: news of a pull request starts turns that end with the same need.
		asked = h.toldStop(ev)
		if ev.State == protocol.HookStateArchived {
			archived = known
			if known {
				delete(h.sessions, ev.Session.ID)
				c.stateRev++
			}
		} else {
			next := protocol.ControlSession{HookSession: *ev.Session, State: ev.State, NeedsInputSince: ev.NeedsInputSince, Progress: ev.Progress, Result: ev.Result, Error: ev.Error}
			if ev.State != protocol.HookStateRunning {
				next.Cut = last.Cut
			}
			for _, n := range ev.Needs {
				if n.RequestID != "" {
					next.Requests = append(next.Requests, n)
				}
			}
			if h.reportsProgress {
				next.ProgressAt = &ev.Time
			}
			h.put(next, last, ev.Time)
			c.stateRev++
			ev.NeedsInputSince = h.sessions[ev.Session.ID].NeedsInputSince
		}
		if key := c.taskOfLocked(h.serverID, ev.Session.ID); key != "" {
			c.setTaskStateLocked(key, ev.State)
		}
		if !known && ev.State != protocol.HookStateArchived {
			c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: ev.Time, Type: protocol.HookSessionCreated, Session: ev.Session, State: ev.State})
		}
		if known && ev.State != protocol.HookStateArchived {
			c.phaseLocked(h, last, ev)
		}
		if known && last.State == ev.State {
			c.askedMoreLocked(h, last, ev)
			return
		}
		if known {
			// A need can come with the state, such as one that is reported as the session goes on.
			defer c.askedAtWorkLocked(h, last, ev)
		}
		if h == c.local {
			// It has now been told of, so resumeLocalLocked leaves it out.
			delete(c.resume, ev.Session.ID)
		}
		if protocol.SessionStateFinished(ev.State) || ev.State == protocol.HookStateFailed {
			// The end says more than the progress before it.
			delete(h.progressHeld, ev.Session.ID)
		}
		if _, hadStopped := h.stopped[ev.Session.ID]; hadStopped {
			delete(h.stopped, ev.Session.ID)
			c.stateRev++
		}
		if known && ev.State == protocol.HookStateWaitingInput {
			if h.stopped == nil {
				h.stopped = map[string]time.Time{}
			}
			h.stopped[ev.Session.ID] = time.Now()
			c.stateRev++
		}
	case protocol.HookSessionFinished, protocol.HookSessionIdle:
		c.readSoon(ev)
	case protocol.HookSessionFailed:
		c.readSoon(ev)
		// The session goes on by itself, and how that ends is reported.
		if ev.Turn != nil && ev.Turn.Continues {
			return
		}
	case protocol.HookHostPressure:
		h.load = ev.Host
		c.stateRev++
		c.pressureLocked(h, c.config(), time.Now())
		return
	case protocol.HookHostGC:
		h.gc = ev.GC
	}
	c.sendLocked(h, ev)
	if archived {
		delete(h.progressSent, ev.Session.ID)
		ev.Type, ev.ID = protocol.HookSessionArchived, uuid.NewString()
		c.sendLocked(h, ev)
		return
	}
	if ev.Type == protocol.HookSessionState && protocol.StateAsks(ev.State) && !asked && !c.asksPermission(ev) && !c.answersLocked(h, c.config(), h.sessions[ev.Session.ID], time.Now()) {
		ev.Type, ev.ID = protocol.HookSessionQuestion, uuid.NewString()
		c.sendLocked(h, ev)
	}
}

// phaseLocked sends session.phase when ev, whose progress is newer than that of last, names another phase, and reports whether it did. It has all of the progress, so session.progress is left out then.
func (c *controlCenter) phaseLocked(h *controlHost, last protocol.ControlSession, ev protocol.HookEvent) bool {
	before, now := phaseOf(last.Progress), phaseOf(ev.Progress)
	if now == "" || now == before || !c.wants(protocol.HookSessionPhase) {
		return false
	}
	ev.ID, ev.Type, ev.PreviousState, ev.PreviousPhase = uuid.NewString(), protocol.HookSessionPhase, "", before
	c.sendLocked(h, ev)
	h.noteProgress(ev, time.Now())
	return true
}

func (h *controlHost) noteProgress(ev protocol.HookEvent, now time.Time) {
	if h.progressSent == nil {
		h.progressSent, h.progressHeld = map[string]sentProgress{}, map[string]protocol.HookEvent{}
	}
	h.progressSent[ev.Session.ID] = sentProgress{now, ev.Progress}
	delete(h.progressHeld, ev.Session.ID)
}

// progressLocked sends the progress of a session, at most every controlProgressEvery. What comes sooner waits, and only the newest of it is sent.
func (c *controlCenter) progressLocked(h *controlHost, ev protocol.HookEvent, now time.Time) {
	if !c.wants(protocol.HookSessionProgress) {
		return
	}
	id := ev.Session.ID
	sent, ok := h.progressSent[id]
	switch {
	case ok && ev.Progress.Equal(sent.progress):
		delete(h.progressHeld, id)
		return
	case ok && now.Sub(sent.at) < controlProgressEvery:
		h.progressHeld[id] = ev
		return
	}
	h.noteProgress(ev, now)
	c.sendLocked(h, ev)
}

// progressDueLocked sends the progress that waited long enough.
func (c *controlCenter) progressDueLocked(h *controlHost, now time.Time) {
	for id, ev := range h.progressHeld {
		if _, ok := h.sessions[id]; !ok {
			delete(h.progressHeld, id)
			continue
		}
		c.progressLocked(h, ev, now)
	}
}

// asksPermission reports whether everything that ev waits for is told by session.permission_requested, so that session.question would only repeat it.
func (c *controlCenter) asksPermission(ev protocol.HookEvent) bool {
	return len(ev.Needs) > 0 && c.wants(protocol.HookSessionPermission) && !slices.ContainsFunc(ev.Needs, func(n protocol.ControlNeed) bool {
		return n.RequestID == "" || n.Kind != protocol.NeedApproval
	})
}

// readSoon has the pull requests of the session's repository read now. The end of a turn is when a session has most likely opened or merged one.
func (c *controlCenter) readSoon(ev protocol.HookEvent) {
	if ev.Session != nil && ev.Session.Repository != "" {
		c.d.pulls.watcher.Soon(ev.Session.Repository)
	}
}

// newNeed reports whether next has a need that last had not.
func newNeed(last, next *protocol.SessionProgress) bool {
	if next == nil {
		return false
	}
	return slices.ContainsFunc(next.Needs, func(n protocol.SessionNeed) bool { return last == nil || !slices.Contains(last.Needs, n) })
}

// sendLocked passes ev to the webhook as an event of h.
func (c *controlCenter) sendLocked(h *controlHost, ev protocol.HookEvent) {
	c.emit(c.addressLocked(h, ev, true))
}

// addressLocked says which host, task and commands belong to ev. With told, the webhook is told of the wait that ev names.
func (c *controlCenter) addressLocked(h *controlHost, ev protocol.HookEvent, told bool) protocol.HookEvent {
	// The link pinned the host's identity; what the event itself says about it does not count.
	ev.ServerID, ev.HostName, ev.TaskKey = h.serverID, h.name, ""
	if ev.Session == nil {
		ev.Session = c.sessionOfLocked(h, ev)
	}
	if ev.Session != nil {
		ev.TaskKey = c.taskOfLocked(h.serverID, ev.Session.ID)
		on := ""
		if h != c.local {
			on = " --on " + h.id
		}
		if ev.Type != protocol.HookSessionResolved {
			ev.Needs = protocol.WithCommands(ev.Needs, ev.Session.ID, on)
		}
	}
	ev.Needs = protocol.WithAges(ev.Needs, time.Now())
	if told {
		c.noteWaitLocked(h, ev)
	}
	return ev
}

// sessionOfLocked is the session behind an event of a swarm or a placement: the worker, or else the one that leads the swarm.
func (c *controlCenter) sessionOfLocked(h *controlHost, ev protocol.HookEvent) *protocol.HookSession {
	var ids []string
	if s := ev.Swarm; s != nil {
		ids = append(ids, s.WorkerSessionID, s.LeadSessionID)
	}
	if p := ev.Placement; p != nil {
		ids = append(ids, p.SessionID)
	}
	for _, id := range ids {
		if s, ok := h.sessions[id]; ok {
			return &s.HookSession
		}
	}
	return nil
}

func (c *controlCenter) localEvent(ev protocol.HookEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
	case slices.Contains(protocol.RolloutEventTypes, ev.Type):
		c.rollouts.hear(c.local.serverID, ev)
	default:
		c.emitLocked(c.local, ev)
		c.stoppedAtOnceLocked(c.local, ev)
	}
}

// stoppedAtOnceLocked has stoppedLocked send ev without its wait when the daemon of h has been followed for long enough, so that it is not taking up its sessions after a start.
func (c *controlCenter) stoppedAtOnceLocked(h *controlHost, ev protocol.HookEvent) {
	if ev.Type == protocol.HookSessionState && ev.State == protocol.HookStateWaitingInput && time.Since(h.followedSince) >= controlResumeAfter {
		c.stoppedLocked(h, time.Now().Add(controlResumeAfter))
	}
}

// hostsChanged follows the host links: it watches a host whose link came up and starts the clock on one whose link is down. Without the role it lets go of all of them.
func (c *controlCenter) hostsChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	was := c.enabled
	if c.enabled = c.on(); was && !c.enabled {
		c.movedLocked()
		c.journal.Wake()
	} else if c.enabled && !was {
		c.untold = !c.restored
	}
	c.restored = false
	var list []protocol.ConnectedHost
	if c.enabled {
		var err error
		if list, err = c.d.listHosts(); err != nil {
			c.d.logger().Warn("control center: list hosts", "error", err)
			return
		}
	}
	// The same daemon may be saved under several addresses; the one that is connected counts.
	slices.SortStableFunc(list, func(a, b protocol.ConnectedHost) int {
		return cmp.Compare(offlineRank(a), offlineRank(b))
	})
	seen := map[string]bool{c.local.serverID: true}
	followed := make(map[string]bool, len(list))
	for _, ch := range list {
		if ch.Disabled || ch.ServerID != "" && seen[ch.ServerID] {
			continue
		}
		seen[ch.ServerID], followed[ch.ID] = true, true
		h := c.hosts[ch.ID]
		if h == nil {
			h = &controlHost{id: ch.ID, sessions: map[string]protocol.ControlSession{}}
			c.restoreLocked(h, ch.ServerID)
			c.hosts[ch.ID] = h
			c.stateRev++
		}
		if h.serverID != ch.ServerID {
			c.stateRev++
		}
		h.name, h.serverID, h.version = cmp.Or(ch.Name, ch.ID), ch.ServerID, cmp.Or(ch.Version, h.version)
		cli, _, err := c.d.conn.links.Client(ch.ID)
		switch {
		case err != nil:
			h.cli, h.online = nil, false
			if ch.Error != "" {
				h.err = ch.Error
			}
			if h.offline == nil && !h.reportedOffline {
				grace, _ := c.config().OfflineGrace()
				h.offline = time.AfterFunc(grace, func() { c.reportOffline(h) })
			}
		case cli != h.cli:
			h.stopTimer()
			h.cli, h.online, h.err, h.ready, h.pending = cli, true, "", false, nil
			if h.reportedOffline {
				h.reportedOffline = false
				c.stateRev++
				c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOnline})
			}
			go c.watch(h, cli)
		}
	}
	for id, h := range c.hosts {
		if !followed[id] {
			h.stopTimer()
			h.cli = nil
			delete(c.hosts, id)
			c.stateRev++
			if c.enabled {
				c.removedLocked(h)
			}
		}
	}
	if c.enabled {
		// What is left is of hosts that were removed.
		if len(c.saved) > 0 {
			c.stateRev++
		}
		for _, id := range slices.Sorted(maps.Keys(c.saved)) {
			old := c.saved[id]
			c.removedLocked(&controlHost{id: id, serverID: old.ServerID, name: cmp.Or(old.Name, id), sessions: old.Sessions, told: old.Told})
		}
		c.saved = nil
	}
	c.rebuildHostServerIndexLocked()
}

// movedLocked tells the webhook of a computer that was the control computer that nothing more comes, and which one is it now. Whoever reads there would otherwise take the silence for a quiet fleet. Without a webhook, or when the setting was turned off here, nothing is sent.
func (c *controlCenter) movedLocked() {
	_, h, _ := c.d.controlLink()
	c.sender.Emit(protocol.HookEvent{Type: protocol.HookControlMoved, HostName: c.d.ownName(), Control: &protocol.PlacementControl{ServerID: c.d.conn.fleet.Control(), Name: h.Name, Online: h.Status == "online"}})
}

func offlineRank(h protocol.ConnectedHost) int {
	if h.Status == "online" {
		return 0
	}
	return 1
}

func (c *controlCenter) reportOffline(h *controlHost) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.online || h.reportedOffline || c.hosts[h.id] != h {
		return
	}
	// It is on and catches up or reconnecting after a drop. The link gives up on it after a while, and then it is reported.
	if c.d.conn.links.Busy(h.id) || c.d.conn.links.Reconnecting(h.id) {
		grace, _ := c.config().OfflineGrace()
		h.offline = time.AfterFunc(max(grace, time.Second), func() { c.reportOffline(h) })
		return
	}
	h.offline, h.reportedOffline = nil, true
	c.stateRev++
	c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOffline, Error: h.err})
}

// watch asks the daemon behind cli for its events and brings h up to date with it.
func (c *controlCenter) watch(h *controlHost, cli *client.Client) {
	for {
		c.mu.Lock()
		if c.closed || h.cli != cli {
			c.mu.Unlock()
			return
		}
		req := protocol.ControlWatchRequest{Epoch: h.epoch, After: h.seq}
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(c.stopped, controlWatchTimeout)
		var res protocol.ControlWatchResponse
		err := cli.Call(ctx, protocol.MsgControlWatchReq, req, &res)
		cancel()
		if err == nil {
			if !c.watching(h, cli, res) {
				return
			}
			continue
		}
		old := protocol.IsUnsupportedRPCError(err)
		c.mu.Lock()
		if h.cli == cli {
			h.err = "its events cannot be read: " + err.Error()
			if old {
				h.err = "runs an older Kaji that reports no events; update it"
			}
		}
		c.mu.Unlock()
		if old {
			return
		}
		select {
		case <-c.stopped.Done():
			return
		case <-time.After(controlWatchRetry):
		}
	}
}

// watching applies the answer to a watch. A host that says what its sessions ask can still run a Kaji that counts the mark of a request that is gone, or what a session said that it needs, as a wait for an answer. settledState corrects such a session here and in applyLocked, so that everything the center tells of it agrees; a host too old to say it keeps its waits, which are real. It applies the missed events when the daemon still has them all, otherwise what its state differs in. The first contact takes the state over, as nothing is known to have changed, and tells of the sessions that wait already: the control computer before may be gone, and what it told with it. It reports whether events were lost meanwhile, so that the watch has to be asked again.
func (c *controlCenter) watching(h *controlHost, cli *client.Client, res protocol.ControlWatchResponse) bool {
	defer c.takeMerges()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.cli != cli {
		return false
	}
	for i := range res.Sessions {
		if s := &res.Sessions[i]; res.Progress {
			s.State, s.NeedsInputSince = settledState(s.State, s.NeedsInputSince, len(s.Requests) > 0, s.Progress)
		}
	}
	first := h.epoch == ""
	switch {
	case first:
	case res.Resumed && slices.ContainsFunc(res.Missed, func(ce protocol.ControlEvent) bool { return ce.Event.Stale(time.Now()) }):
		c.longAwayLocked(h, res)
	case res.Resumed:
		for _, ce := range res.Missed {
			c.applyLocked(h, ce)
		}
	default:
		c.reconcileLocked(h, res)
	}
	for _, ev := range res.Rollouts {
		c.rollouts.hear(h.serverID, ev)
	}
	h.setSessions(res.Sessions)
	c.resolvedMeanwhileLocked(h)
	h.reportsProgress, h.followedSince = res.Progress, time.Now()
	c.syncTasksLocked(h)
	// A daemon reports its pressure once it has some.
	if res.Load == nil {
		res.Load = &protocol.HookHost{Level: protocol.PressureNone}
	}
	h.load, h.gc, h.epoch, h.seq, h.err, h.ready = res.Load, res.GC, res.Epoch, res.Sequence, "", true
	c.stateRev++
	c.pressureLocked(h, c.config(), time.Now())
	if first {
		c.waitingLocked(h)
	}
	pending := h.pending
	h.pending = nil
	for _, ce := range pending {
		c.applyLocked(h, ce)
	}
	if h.pendingOverflow {
		h.pendingOverflow = false
		h.ready = false
		return true
	}
	return false
}

// settledState corrects needs_input of a host that runs an older Kaji. Without an open request the session is blocked by what it said that it needs, or done when it said nothing.
func settledState(state string, since *time.Time, open bool, p *protocol.SessionProgress) (string, *time.Time) {
	switch {
	case state != protocol.HookStateNeedsInput || open:
		return state, since
	case p.NeedsSince() != nil:
		return protocol.HookStateBlocked, p.NeedsSince()
	}
	return protocol.HookStateDone, nil
}

// longAwayLocked applies the answer of a host whose link was down for longer than an event is worth telling, such as a laptop that slept: what its sessions and its machine are like now is news, and each step on the way there is not. A question that is still open is thus told as a new event, with the time it was asked.
func (c *controlCenter) longAwayLocked(h *controlHost, res protocol.ControlWatchResponse) {
	for _, ce := range res.Missed {
		if !strings.HasPrefix(ce.Event.Type, "session.") && ce.Event.Type != protocol.HookHostPressure {
			c.applyLocked(h, ce)
		}
	}
	c.reconcileLocked(h, res)
}

func (c *controlCenter) reconcileLocked(h *controlHost, res protocol.ControlWatchResponse) {
	gone := maps.Clone(h.sessions)
	for _, s := range res.Sessions {
		last, known := gone[s.ID]
		delete(gone, s.ID)
		if known && s.State == last.State {
			if s.Progress != nil && !s.Progress.Equal(last.Progress) {
				c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionProgress, Session: &s.HookSession, State: s.State, Progress: s.Progress})
			}
			c.requestsLocked(h, s, last)
			h.put(s, last, time.Now())
			c.askedMoreLocked(h, last, protocol.HookEvent{Session: &s.HookSession, State: s.State, Progress: s.Progress})
			c.cutLocked(h, s, last)
			continue
		}
		c.changedLocked(h, s, last, known)
	}
	for _, s := range gone {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: protocol.HookStateArchived, PreviousState: s.State})
	}
}

// changedLocked reports that a session is in another state than the last known one, whose events are lost.
func (c *controlCenter) changedLocked(h *controlHost, s, last protocol.ControlSession, known bool) {
	ev := protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: s.State, PreviousState: last.State, NeedsInputSince: s.NeedsInputSince, Progress: s.Progress, Result: s.Result, Error: s.Error}
	if protocol.StateAsks(s.State) {
		ev.Needs = s.AllNeeds()
	}
	c.emitLocked(h, ev)
	c.requestsLocked(h, s, last)
	if c.cutLocked(h, s, last) {
		// That says why it stopped, so it is not reported as done or as a question as well.
		if _, existed := h.stopped[s.ID]; existed {
			delete(h.stopped, s.ID)
			c.stateRev++
		}
		return
	}
	if s.State == protocol.HookStateFailed {
		ev.Type = protocol.HookSessionFailed
		c.emitLocked(h, ev)
	}
	if known && s.State == protocol.HookStateDone {
		ev.Type = protocol.HookSessionIdle
		c.emitLocked(h, ev)
	}
}

// requestsLocked reports the permissions that a session asked for since last, whose events are lost.
func (c *controlCenter) requestsLocked(h *controlHost, s, last protocol.ControlSession) {
	for _, n := range newRequests(last.Requests, s.Requests) {
		c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionPermission, Session: &s.HookSession, State: s.State, NeedsInputSince: &n.Since, Needs: []protocol.ControlNeed{n}})
	}
}

// cutLocked reports that a restart of the daemon of h cut the prompt of a session off, and whether it did.
func (c *controlCenter) cutLocked(h *controlHost, s, last protocol.ControlSession) bool {
	if s.Cut == nil || last.Cut != nil && last.Cut.At.Equal(s.Cut.At) || !c.wants(protocol.HookSessionPromptCut) {
		return false
	}
	if now, ok := h.sessions[s.ID]; ok {
		now.Cut = s.Cut
		h.sessions[s.ID] = now
		c.stateRev++
	}
	c.sendLocked(h, protocol.HookEvent{ID: uuid.NewString(), Time: time.Now().UTC(), Type: protocol.HookSessionPromptCut, Session: &s.HookSession, State: s.State, Cut: s.Cut})
	return true
}

// linkEvent takes one event a connected host sent over its link.
func (c *controlCenter) linkEvent(hostID string, data json.RawMessage) {
	var ce protocol.ControlEvent
	if unmarshalWireJSON(data, &ce) != nil {
		return
	}
	if ce.Event.Stale(time.Now()) {
		// It just happened, so the clock of the host is behind. By that clock all its events would be old.
		ce.Event.Time = time.Now().UTC()
	}
	defer c.takeMerges()
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.hosts[hostID]
	switch {
	case c.closed || h == nil:
	case h.ready:
		c.applyLocked(h, ce)
	case len(h.pending) < eventLogSize:
		h.pending = append(h.pending, ce)
	default:
		h.pendingOverflow = true
	}
}

func (c *controlCenter) applyLocked(h *controlHost, ce protocol.ControlEvent) {
	if ce.Epoch != h.epoch || ce.Sequence <= h.seq {
		return
	}
	h.seq = ce.Sequence
	c.stateRev++
	ev := ce.Event
	// A host reports on its sessions and its machine only; whether it is online, and what waits for an answer, is for the center to say.
	if ev.Type == protocol.HookSessionQuestion || !slices.Contains(protocol.EventWebhookTypes, ev.Type) {
		return
	}
	switch {
	case ev.Type == protocol.HookHostPressure:
		if ev.Host == nil {
			return
		}
	case ev.Type == protocol.HookHostGC:
		if ev.GC == nil {
			return
		}
	case slices.Contains(protocol.FleetEventTypes, ev.Type):
		if !ev.HasPayload() {
			return
		}
	case ev.Type == protocol.HookSessionCreated, ev.Type == protocol.HookSessionPhase, ev.Type == protocol.HookSessionPromptCut, ev.Type == protocol.HookSessionArchived:
		// The center derives these from the state.
		return
	case slices.Contains(protocol.RolloutEventTypes, ev.Type):
		if ev.Rollout != nil {
			c.rollouts.hear(h.serverID, ev)
		}
		return
	case ev.Type == protocol.HookWorktreeCleanup:
		if ev.Cleanup == nil {
			return
		}
	case ev.Session == nil:
		return
	case slices.Contains(protocol.PullRequestEventTypes, ev.Type):
		// The center watches the repositories itself. A merge may be known to the host first, or be on another forge.
		if ev.Type == protocol.HookPRMerged && ev.PullRequest != nil {
			c.merges = append(c.merges, repowatch.Event{PullRequest: *ev.PullRequest, Owner: &repowatch.Owner{ServerID: h.serverID, Session: *ev.Session}})
		}
		return
	}
	if ev.Type == protocol.HookSessionState && h.reportsProgress {
		ev.State, ev.NeedsInputSince = settledState(ev.State, ev.NeedsInputSince, slices.ContainsFunc(ev.Needs, func(n protocol.ControlNeed) bool { return n.RequestID != "" }), ev.Progress)
	}
	c.emitLocked(h, ev)
	c.stoppedAtOnceLocked(h, ev)
}

// takeMerges hands the merges that hosts reported to the watcher, which takes its lock before c.mu.
func (c *controlCenter) takeMerges() {
	c.mu.Lock()
	merges := c.merges
	c.merges = nil
	c.mu.Unlock()
	for _, m := range merges {
		c.d.pulls.watcher.Merged(m.PullRequest.ChangeRequestRef, *m.Owner)
	}
}

// hostsLocked lists this daemon first, by the name it has now, and then the others by name.
func (c *controlCenter) hostsLocked() []*controlHost {
	c.local.name = c.d.ownName()
	hosts := slices.SortedFunc(maps.Values(c.hosts), func(a, b *controlHost) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
	return append([]*controlHost{c.local}, hosts...)
}

// placements is what each host has room for, by server ID and by the ID of the connected host.
func (c *controlCenter) placements(ctx context.Context) func(*controlHost) *protocol.PlacementHost {
	hosts := c.d.conn.placer.Status(ctx).Hosts
	return func(h *controlHost) *protocol.PlacementHost {
		i := slices.IndexFunc(hosts, func(p protocol.PlacementHost) bool {
			return p.ID == h.id || p.ServerID != "" && p.ServerID == h.serverID
		})
		if i < 0 {
			return nil
		}
		return &hosts[i]
	}
}

// details asks the hosts for what goes on there besides the sessions, by host ID. One that does not answer keeps the last answer.
func (c *controlCenter) details(ctx context.Context) map[string]*protocol.HostDetails {
	ctx, cancel := context.WithTimeout(ctx, controlDetailsTimeout)
	defer cancel()
	c.mu.Lock()
	hosts := c.hostsLocked()
	links := make([]*client.Client, len(hosts))
	for i, h := range hosts {
		if h.online {
			links[i] = h.cli
		}
	}
	c.mu.Unlock()
	answers := make([]*protocol.HostDetails, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() {
			var res protocol.HostDetails
			switch {
			case h == c.local:
				res = c.d.hostEvents.details(ctx)
			case links[i] == nil || links[i].Call(ctx, protocol.MsgControlHostReq, nil, &res) != nil:
				return
			}
			answers[i] = &res
		})
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]*protocol.HostDetails, len(hosts))
	for i, h := range hosts {
		if answers[i] != nil {
			h.details = answers[i]
		}
		out[h.id] = h.details
	}
	return out
}

// askHosts asks the hosts for what every answer about them needs, and runs more, at the same time: a host that is connected but does not answer costs the longest of the waits and not their sum, which is more than a client waits.
func (c *controlCenter) askHosts(ctx context.Context, more ...func()) (placement func(*controlHost) *protocol.PlacementHost) {
	var wg sync.WaitGroup
	wg.Go(func() { c.refreshTasks(ctx) })
	wg.Go(func() { placement = c.placements(ctx) })
	for _, f := range more {
		wg.Go(f)
	}
	wg.Wait()
	return placement
}

// lostHostsLocked takes the hosts for offline whose link has ended. An answer that waited for one goes on at that moment, before hostsChanged hears of it, which then sees to the rest.
func (c *controlCenter) lostHostsLocked() {
	for _, h := range c.hosts {
		if h.cli != nil && !h.cli.Connected() {
			h.cli, h.online, h.err = nil, false, "connection lost"
		}
	}
}

// ledgerHostsLocked makes the ledger tell of the same hosts as the rest of the answer. The ledger follows the links by itself, so a link that comes or goes meanwhile may have reached only one of the two.
func (c *controlCenter) ledgerHostsLocked(l *protocol.ControlLedger) {
	if l == nil {
		return
	}
	known := make(map[string]protocol.TaskHost, len(l.Hosts))
	for _, th := range l.Hosts {
		known[th.HostID] = th
	}
	l.Hosts = make([]protocol.TaskHost, 0, len(c.hosts)+1)
	for _, h := range c.hostsLocked() {
		th := known[h.id]
		if th.Online != h.online {
			// What the ledger says is about the link before.
			th.Error = h.err
		}
		th.HostID, th.ServerID, th.Name, th.Online = h.id, h.serverID, h.name, h.online
		l.Hosts = append(l.Hosts, th)
	}
	for i := range l.Tasks {
		r := &l.Tasks[i]
		h := c.hostOfLocked(cmp.Or(r.ContinuedOn, r.ServerID))
		r.HostOffline = h == nil || !h.online
		if h != nil {
			r.HostName = h.name
		}
	}
}

// status is the state without the task ledger and the details of the hosts, which the control page does not show.
func (c *controlCenter) status(ctx context.Context) protocol.ControlStatus {
	return c.readStatus(ctx, false, c.inboxRecords())
}

// inboxRecords are the ledger records that the control page lists, from which the inbox is made; nil when they could not be read.
func (c *controlCenter) inboxRecords() []protocol.TaskRecord {
	records, err := c.d.tasks.pageTasks()
	if err != nil {
		c.d.logger().Warn("control center: read the task ledger for the inbox", "error", err)
		return nil
	}
	return records
}

// inboxLocked is the inbox of the page, the status and the digest; nil without records.
func (c *controlCenter) inboxLocked(records []protocol.TaskRecord, tasks []protocol.ControlTask, now time.Time) *protocol.ControlInbox {
	if records == nil {
		return nil
	}
	var hosts []protocol.ControlHost
	for _, h := range c.hostsLocked() {
		hosts = append(hosts, protocol.ControlHost{ServerID: h.serverID, Online: h.online, Sessions: sortedSessions(h)})
	}
	return protocol.NewControlInbox(hosts, tasks, records, now)
}

func sortedSessions(h *controlHost) []protocol.ControlSession {
	out := slices.AppendSeq(make([]protocol.ControlSession, 0, len(h.sessions)), maps.Values(h.sessions))
	slices.SortFunc(out, func(a, b protocol.ControlSession) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// readStatus takes the records of the ledger that the inbox is made from.
func (c *controlCenter) readStatus(ctx context.Context, full bool, records []protocol.TaskRecord) protocol.ControlStatus {
	repos, hook := c.d.pulls.watcher.Repositories(), c.d.pulls.hook.status()
	var details map[string]*protocol.HostDetails
	var ledger *protocol.ControlLedger
	var more []func()
	if full {
		more = append(more, func() { details = c.details(ctx) })
	}
	placement := c.askHosts(ctx, more...)
	if full {
		ledger = c.d.tasks.summary(time.Now())
	}
	left := c.brain.persons()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lostHostsLocked()
	c.ledgerHostsLocked(ledger)
	st := protocol.ControlStatus{Sequence: c.sender.Sequence(), Webhook: c.config().Webhook().URL != "", Tasks: c.taskListLocked(), NeedsInput: c.asksLocked(protocol.HookStateNeedsInput, time.Now()), Blocked: c.asksLocked(protocol.HookStateBlocked, time.Now()), Repositories: repos, Rollout: c.rollouts.current(), GitHubHook: hook, TaskLedger: ledger}
	st.Inbox, st.Brain = c.inboxLocked(records, st.Tasks, time.Now()), left
	if st.Webhook {
		st.Delivery = new(c.sender.Delivery())
	}
	if next := c.nextDigest; !next.IsZero() {
		next = next.UTC()
		st.NextDigest = &next
	}
	for _, h := range c.hostsLocked() {
		out := protocol.ControlHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Version: h.version, Error: h.err, Load: h.load, GC: h.gc, Details: details[h.id]}
		out.Sessions = sortedSessions(h)
		out.Placement = placement(h)
		st.Hosts = append(st.Hosts, out)
	}
	return st
}

// asksLocked lists the sessions in state, needs_input or blocked, the longest wait first. No answer reaches one on an offline host, so it is left out until the host is back.
func (c *controlCenter) asksLocked(state string, now time.Time) []protocol.ControlNeedsInput {
	after, _ := c.config().StuckAfter()
	out := []protocol.ControlNeedsInput{}
	for _, h := range c.hostsLocked() {
		if !h.online {
			continue
		}
		for _, s := range h.sessions {
			since := s.NeedsInputSince
			if s.State != state || since == nil {
				continue
			}
			// The clock of a host can be ahead.
			age := max(0, now.Sub(*since))
			out = append(out, protocol.ControlNeedsInput{
				Session: s.HookSession, HostID: h.id, ServerID: h.serverID, HostName: h.name,
				TaskKey: c.taskOfLocked(h.serverID, s.ID), Since: *since, AgeSeconds: int64(age / time.Second), Needs: protocol.WithAges(protocol.BriefNeeds(s.AllNeeds()), now), Stuck: after > 0 && age >= after,
			})
		}
	}
	slices.SortFunc(out, func(a, b protocol.ControlNeedsInput) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.HostID, b.HostID), cmp.Compare(a.Session.ID, b.Session.ID))
	})
	return out
}

func (c *controlCenter) digest(ctx context.Context) protocol.ControlDigest {
	// The watcher takes its lock before c.mu.
	pulls := c.d.pulls.watcher.Recent()
	var reports []protocol.ControlSessionReport
	var details map[string]*protocol.HostDetails
	placement := c.askHosts(ctx, func() { details = c.details(ctx) }, func() { reports = c.sessions(ctx, nil, protocol.ControlSessionsRequest{}, "").Sessions })
	sessions, earlier := digestSessions(reports, time.Now())
	ledger, records, left := c.d.tasks.summary(time.Now()), c.inboxRecords(), c.brain.persons()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lostHostsLocked()
	c.ledgerHostsLocked(ledger)
	for i := range sessions {
		// Its host may have gone, and its task have moved to another session, since it was asked.
		r := &sessions[i]
		h := c.hostOfLocked(r.ServerID)
		r.SetHostOffline(h == nil || !h.online, time.Now())
		r.TaskKey = c.taskOfLocked(r.ServerID, r.SessionID)
	}
	out := protocol.ControlDigest{Tasks: c.taskListLocked(), TaskLedger: ledger, NeedsInput: c.asksLocked(protocol.HookStateNeedsInput, time.Now()), Blocked: c.asksLocked(protocol.HookStateBlocked, time.Now()), Sessions: sessions, FinishedEarlier: earlier, Rollout: c.rollouts.current()}
	out.Inbox, out.Brain = c.inboxLocked(records, out.Tasks, time.Now()), left
	for _, h := range c.hostsLocked() {
		sum := protocol.ControlDigestHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Version: h.version, Error: h.err, Load: h.load, Placement: placement(h), GC: h.gc, Details: details[h.id], Sessions: map[string]int{}}
		for _, s := range h.sessions {
			if !protocol.SessionStateFinished(s.State) {
				sum.Sessions[s.State]++
			}
		}
		out.Hosts = append(out.Hosts, sum)
	}
	for _, ev := range pulls {
		h, s := c.pullOwnerLocked(ev)
		e := protocol.ControlPullRequestEvent{ID: ev.ID, Type: ev.Type, Time: ev.Time, PullRequest: ev.PullRequest, ServerID: h.serverID, HostName: h.name, Session: s}
		if s != nil {
			e.TaskKey = c.taskOfLocked(h.serverID, s.ID)
		}
		out.PullRequests = append(out.PullRequests, e)
	}
	return out
}

// handleControlRPC serves control.*. Every daemon can be watched, has pages and reports on its own sessions; the rest needs the role.
func (d *Daemon) handleControlRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	center := func() error {
		if !d.control.on() {
			return d.errNotControl()
		}
		return nil
	}
	if sm.Type != protocol.MsgControlWatchReq && sm.Type != protocol.MsgControlHostReq {
		// Between two ticks the center would answer for a fleet that it does not follow yet, and call every other host offline.
		d.control.takeUpRole()
	}
	// These are about all hosts.
	if resp := map[string]string{
		protocol.MsgControlStatusReq: protocol.MsgControlStatusResp, protocol.MsgControlTaskRegisterReq: protocol.MsgControlTaskRegisterResp,
		protocol.MsgControlDigestReq: protocol.MsgControlDigestResp, protocol.MsgControlTestReq: protocol.MsgControlTestResp,
		protocol.MsgControlEventsReq: protocol.MsgControlEventsResp, protocol.MsgControlBrainReq: protocol.MsgControlBrainResp,
	}[sm.Type]; resp != "" && d.passToControl(ctx, client, sm, resp) {
		return true
	}
	switch sm.Type {
	case protocol.MsgControlWatchReq:
		var req protocol.ControlWatchRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, nil, err)
			return true
		}
		res := d.eventHooks.watch(client, req)
		// Read after the client is registered, so that nothing falls in between.
		res.Rollouts = d.rolloutEvents()
		d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, res, nil)
	case protocol.MsgControlStatusReq:
		var res protocol.ControlStatus
		err := center()
		if err == nil {
			res = d.control.readStatus(ctx, true, d.control.inboxRecords())
			if !client.permissions().has(protocol.PermWorkspaceRead) {
				scrubControlStatus(&res)
			}
		}
		d.sendSessionReply(client, protocol.MsgControlStatusResp, sm.RequestID, res, err)
	case protocol.MsgControlHostReq:
		d.sendSessionReply(client, protocol.MsgControlHostResp, sm.RequestID, d.hostEvents.details(ctx), nil)
	case protocol.MsgControlSessionsReq:
		var req protocol.ControlSessionsRequest
		var res protocol.ControlSessionsResponse
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			res, err = d.controlSessions(ctx, client, sm, req)
		}
		d.sendSessionReply(client, protocol.MsgControlSessionsResp, sm.RequestID, res, err)
	case protocol.MsgControlTaskRegisterReq:
		var req protocol.ControlTaskRegisterRequest
		var res protocol.ControlTaskRegisterResponse
		err := cmp.Or(center(), unmarshalWireJSON(sm.Data, &req))
		if err == nil {
			res, err = d.control.register(ctx, client, req)
		}
		d.sendSessionReply(client, protocol.MsgControlTaskRegisterResp, sm.RequestID, res, err)
	case protocol.MsgControlDigestReq:
		var req protocol.ControlDigestRequest
		var res protocol.ControlDigest
		err := cmp.Or(center(), unmarshalWireJSON(sm.Data, &req))
		switch {
		case err != nil:
		case !req.Send:
			res = d.control.digest(ctx)
			if !client.permissions().has(protocol.PermWorkspaceRead) {
				scrubControlDigest(&res)
			}
		case !client.permissions().has(protocol.PermDaemonManage):
			err = errors.New("sending the digest needs the daemon.manage permission")
		case d.control.config().Webhook().URL == "":
			err = errNoControlWebhook
		default:
			res = d.control.sendDigest(ctx)
		}
		d.sendSessionReply(client, protocol.MsgControlDigestResp, sm.RequestID, res, err)
	case protocol.MsgControlEventsReq:
		var req protocol.ControlEventsRequest
		var res protocol.ControlEventsResponse
		err := cmp.Or(center(), unmarshalWireJSON(sm.Data, &req))
		if err == nil {
			res, err = d.control.events(ctx, req)
			if err == nil && !client.permissions().has(protocol.PermWorkspaceRead) {
				res.Events = nil
			}
		}
		d.sendSessionReply(client, protocol.MsgControlEventsResp, sm.RequestID, res, err)
	case protocol.MsgControlBrainReq:
		var req protocol.ControlBrainRequest
		var res protocol.ControlBrainStatus
		err := cmp.Or(center(), unmarshalWireJSON(sm.Data, &req))
		if err == nil && (req.Look || req.Retry != "") && !client.permissions().has(protocol.PermDaemonManage) {
			err = errors.New("having the brain look around needs the daemon.manage permission")
		}
		if err == nil {
			res, err = d.control.brain.status(req)
			if !client.permissions().has(protocol.PermWorkspaceRead) {
				res.Persons, res.Workers, res.Log = nil, nil, nil
			}
		}
		d.sendSessionReply(client, protocol.MsgControlBrainResp, sm.RequestID, res, err)
	case protocol.MsgControlTestReq:
		var req protocol.ControlTestRequest
		var res protocol.ControlTestResponse
		err := cmp.Or(center(), unmarshalWireJSON(sm.Data, &req))
		if err == nil {
			res, err = d.control.test(ctx, req.Type)
		}
		d.sendSessionReply(client, protocol.MsgControlTestResp, sm.RequestID, res, err)
	case protocol.MsgControlPromoteReq:
		var before protocol.PlacementControl
		if !d.isControl() {
			_, h, err := d.controlLink()
			before = protocol.PlacementControl{ServerID: d.conn.fleet.Control(), Name: h.Name, Online: err == nil}
		}
		d.sendSessionReply(client, protocol.MsgControlPromoteResp, sm.RequestID, before, d.promote())
	case protocol.MsgControlSeenReq:
		_, _, err := d.controlLink()
		d.sendSessionReply(client, protocol.MsgControlSeenResp, sm.RequestID, protocol.PlacementControl{ServerID: d.conn.fleet.Control(), Online: err == nil || d.isControl()}, nil)
	case protocol.MsgControlPagesReq:
		d.sendSessionReply(client, protocol.MsgControlPagesResp, sm.RequestID, d.controlPages(ctx), nil)
	case protocol.MsgControlLinkCreateReq:
		var req protocol.CreateControlLinkRequest
		var res protocol.CreateControlLinkResponse
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			client.mu.Lock()
			issuer := client.principalID
			client.mu.Unlock()
			res, err = d.createControlLink(ctx, client.permissions(), issuer, req)
			d.recordAccess(client.actor(), deviceEntry(protocol.AccessPaired, res.Principal))(err)
		}
		d.sendSessionReply(client, protocol.MsgControlLinkCreateResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}

// scrubControlStatus strips session/request/task details for callers that hold daemon.read without workspace.read.
func scrubControlStatus(st *protocol.ControlStatus) {
	for i := range st.Hosts {
		for n := range st.Hosts[i].Sessions {
			st.Hosts[i].Sessions[n].Requests, st.Hosts[i].Sessions[n].Result = nil, nil
		}
	}
	for i := range st.NeedsInput {
		st.NeedsInput[i].Needs = nil
	}
	for i := range st.Blocked {
		st.Blocked[i].Needs = nil
	}
	st.Inbox, st.Brain = nil, nil
}

// scrubControlDigest strips session reports, prompt/request details and inbox items for callers without workspace.read.
func scrubControlDigest(d *protocol.ControlDigest) {
	d.Sessions = nil
	for i := range d.NeedsInput {
		d.NeedsInput[i].Needs = nil
	}
	for i := range d.Blocked {
		d.Blocked[i].Needs = nil
	}
	d.Inbox, d.Brain = nil, nil
}
