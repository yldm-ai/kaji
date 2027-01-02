//go:build !js

package schedule

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceOps lets the runner create and archive the per-run workspaces used by isolated schedules, finds the workspace of a folder, and gives pre-run gates their workspace environment.
type WorkspaceOps interface {
	CreateRunWorkspace(ctx context.Context, sc protocol.Schedule) (protocol.Workspace, error)
	// FolderWorkspace returns the ID of the workspace of a folder, which it makes when the folder never had one. It is empty when the user archived it.
	FolderWorkspace(ctx context.Context, dir string) (string, error)
	ArchiveWorkspace(ctx context.Context, workspaceID string) error
	ProcessEnv(workspaceID, cwd string) map[string]string
	// RedactOutput masks the workspace's secrets, which ProcessEnv injects, in a pre-run gate's output before it is stored or shown. cut says that text lost its beginning (Mask).
	RedactOutput(workspaceID, text string, cut bool) string
}

// ErrScheduleCompleted is returned when pausing, resuming or running a schedule that reached its end.
var ErrScheduleCompleted = errors.New("schedule is already completed")

// errTargetGone marks a run that can never succeed again (target session deleted/archived or cwd removed); the schedule is completed instead of retried.
type errTargetGone struct{ msg string }

func (e errTargetGone) Error() string { return e.msg }

// PRTriggers watches the pull or merge request of each schedule with a PR trigger and calls Runner.Trigger when it changes in the chosen way (prwatch.Triggers). Set is idempotent for an unchanged trigger.
type PRTriggers interface {
	Set(scheduleID, url, change string)
	Remove(scheduleID string)
}

// ErrTriggerQueueFull is returned when a schedule already holds the most events that may wait for its run.
var ErrTriggerQueueFull = errors.New("too many events are waiting for this schedule")

// Runner executes cron or interval scheduled sessions (new sessions or heartbeats into an existing session) and records run history.
type Runner struct {
	mu           sync.Mutex
	store        *store.Store
	sessions     *session.Manager
	cron         *cron.Cron
	entries      map[string]cron.EntryID
	nextByID     map[cron.EntryID]time.Time
	nextBySched  map[string]time.Time
	nextEarliest time.Time
	nextSnapWall time.Time
	nextValid    bool
	expiry       map[string]*time.Timer
	// inflight holds the run of each schedule that has one; every in-flight run holds one of the run slots (see runner_slots.go).
	inflight map[string]*inflightRun
	// unsaved holds, by schedule, how to save the end of a run that the database did not take.
	unsaved map[string]func()
	// waiting lists the schedules whose due run waits for a free slot, in the order they came due.
	waiting []string
	// userInput records when someone last sent each session a message, so a heartbeat does not cut into a conversation.
	userInput          map[string]time.Time
	lastUserInputPrune time.Time
	// deferred tracks active schedules with a non-nil Deferred state so Runtime() avoids scanning SQLite.
	deferred       map[string]struct{}
	deferredSorted []string
	deferredDirty  bool
	// limits reads the daemon's schedules settings; nil uses the defaults.
	limits func() protocol.SchedulesConfig
	// onRuntime hears every change of the run slots, waiting runs and deferrals.
	onRuntime func(protocol.ScheduleRuntimeSnapshot)
	onUpdate  func(protocol.Schedule)
	onTrouble func(protocol.Schedule)
	ws        WorkspaceOps
	// notifiable reports whether a session of providerID (sessionID "" for one about to be created) can call schedule_notify; nil assumes it can.
	notifiable func(providerID, sessionID string) bool
	// onRunActivity hears a run start (true) and settle (false), so the daemon can keep its host awake meanwhile.
	onRunActivity func(runID string, active bool)
	// prTriggers polls the change requests of schedules with a PR trigger; nil until SetPRTriggers.
	prTriggers PRTriggers
	// botChat routes bot-owned schedules (sc.BotID != "") through the bot service so SOUL.md, MEMORY.md, and bot MCP tools apply.
	botChat func(ctx context.Context, botID, prompt, source, sentFor, automation string) (string, error)
	// chats takes the answers of schedules with DeliverTo.
	chats atomic.Pointer[Chats]
	// restartHold defers due runs and refuses manual ones while the daemon settles for a restart.
	restartHold bool
	// resumed holds the runs of the previous daemon whose session's turn goes on, until ResumeRuns waits for them.
	resumed []resumedRun
	// missed queues the fires that came while no daemon ran, oldest first, and madeUp is the schedule whose missed run started last (see missed.go).
	missed []missedFire
	madeUp string
	seenAt time.Time
	// runSessions maps the session of each run in flight to its schedule.
	runSessions sync.Map
	unsubscribe func()
	// ended counts, by status, the runs that ended since the daemon started.
	ended map[string]int

	ctx    context.Context
	cancel context.CancelFunc
	now    func() time.Time
	// nextKajiEvent is eventhooks.Next, which this package cannot import.
	nextKajiEvent func(bodies [][]byte, now time.Time) (body []byte, taken []int, err error)
}

type resumedRun struct {
	sc  protocol.Schedule
	run protocol.ScheduleRun
}

func NewRunner(st *store.Store, am *session.Manager, onUpdate func(protocol.Schedule)) (*Runner, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		store:       st,
		sessions:    am,
		cron:        cron.New(),
		entries:     make(map[string]cron.EntryID),
		nextByID:    make(map[cron.EntryID]time.Time),
		nextBySched: make(map[string]time.Time),
		expiry:      make(map[string]*time.Timer),
		inflight:    make(map[string]*inflightRun),
		unsaved:     make(map[string]func()),
		userInput:   make(map[string]time.Time),
		deferred:    make(map[string]struct{}),
		ended:       make(map[string]int),
		onUpdate:    onUpdate,
		ctx:         ctx,
		cancel:      cancel,
		now:         func() time.Time { return time.Now().UTC() },
	}
	list, err := st.ListSchedules()
	if err != nil {
		cancel()
		return nil, err
	}
	seen, err := st.SchedulesSeen()
	if err != nil {
		log.Printf("schedules: read the time of the last daemon: %v", err)
	}
	r.mu.Lock()
	for _, stored := range list {
		sc := r.recoverLocked(stored)
		r.noteMissedLocked(sc, stored, seen)
		if sc.Paused || sc.Completed {
			continue
		}
		if sc.Deferred != nil {
			r.deferred[sc.ID] = struct{}{}
			r.deferredDirty = true
		}
		_ = r.registerLocked(sc)
	}
	r.sortMissedLocked()
	r.mu.Unlock()
	r.unsubscribe = am.Subscribe("schedules", session.Listener{OnSessionUpdate: r.sessionChanged})
	am.SetResumeGate(r.mayResume)
	r.cron.Start()
	go cronwake.Watch(ctx, r.reconcile)
	return r, nil
}

// EndedRuns counts, by status, the runs that ended since the daemon started. Those that the previous daemon left running count as interrupted.
func (r *Runner) EndedRuns() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.ended)
}

// ResumeRuns waits again for the turns that outlived the previous daemon. Call it once, when the runner's callbacks are set.
func (r *Runner) ResumeRuns() {
	r.mu.Lock()
	resumed := r.resumed
	r.resumed = nil
	ops := r.ws
	r.mu.Unlock()
	for _, s := range resumed {
		r.reportRunActivity(s.run.ID, true)
		r.lookAtSession(s.sc.ID, s.run.SessionID)
		go r.await(s.sc, s.run, ops)
	}
}

// SetRunActivity sets the callback that hears each run start and settle.
func (r *Runner) SetRunActivity(fn func(runID string, active bool)) {
	r.mu.Lock()
	r.onRunActivity = fn
	r.mu.Unlock()
}

func (r *Runner) reportRunActivity(runID string, active bool) {
	r.mu.Lock()
	fn := r.onRunActivity
	r.mu.Unlock()
	if fn != nil {
		fn(runID, active)
	}
}

// SetRestartHold switches the restart hold: while it holds, due runs are deferred (and retried with the deferral backoff, by this daemon or the next) and manual runs are refused. Runs in flight are not touched.
func (r *Runner) SetRestartHold(hold bool) {
	r.mu.Lock()
	r.restartHold = hold
	r.mu.Unlock()
}

// SetWorkspaceOps wires workspace creation/archival for schedules with Isolation set.
func (r *Runner) SetWorkspaceOps(ops WorkspaceOps) {
	r.mu.Lock()
	r.ws = ops
	r.mu.Unlock()
}

// SetNotifyAvailable wires the check that a run's session receives the schedule_notify tool. A silent schedule whose session cannot call it runs as a normal, notifying round, because a silent run with no way to alert would hide every result from the user.
func (r *Runner) SetNotifyAvailable(fn func(providerID, sessionID string) bool) {
	r.mu.Lock()
	r.notifiable = fn
	r.mu.Unlock()
}

// SetKajiEvents wires how the next of the waiting events of a Kaji is chosen (eventhooks.Next).
func (r *Runner) SetKajiEvents(next func(bodies [][]byte, now time.Time) (body []byte, taken []int, err error)) {
	r.mu.Lock()
	r.nextKajiEvent = next
	r.mu.Unlock()
}

// SetBotChat installs the callback that dispatches bot-owned schedules (sc.BotID != "")
// through the bot's home session so its SOUL.md, MEMORY.md, and bot MCP tools apply.
func (r *Runner) SetBotChat(fn func(ctx context.Context, botID, prompt, source, sentFor, automation string) (string, error)) {
	r.mu.Lock()
	r.botChat = fn
	r.mu.Unlock()
}

// Chats are the chats that the bots may write to.
type Chats interface {
	// CheckChat reports whether a chat can get answers.
	CheckChat(address string) error
	// DeliverRun sends the answer of a finished run to a chat.
	DeliverRun(ctx context.Context, address string, run protocol.SessionSnapshot, answer string) error
}

// SetChats connects the chats that Schedule.DeliverTo names.
func (r *Runner) SetChats(c Chats) {
	r.chats.Store(&c)
}

// deliver sends the answer of a finished run to the chat of its schedule, and returns why it did not arrive. The owner sees failed runs in Kaji, and a silent run writes when it has something to tell.
func (r *Runner) deliver(sc protocol.Schedule, run protocol.ScheduleRun, session protocol.SessionSnapshot, answer string) string {
	chats := r.chats.Load()
	if sc.DeliverTo == "" || chats == nil || sc.Silent && !r.runNotified(run.ID) {
		return ""
	}
	if err := (*chats).DeliverRun(r.ctx, sc.DeliverTo, session, answer); err != nil {
		return err.Error()
	}
	return ""
}

// silentIfNotifiable clears sc.Silent for this run when its session cannot call schedule_notify, so the run neither carries the silent instruction nor suppresses its finish notification.
func silentIfNotifiable(sc protocol.Schedule, notifiable func(providerID, sessionID string) bool, sessions *session.Manager) protocol.Schedule {
	if !sc.Silent || notifiable == nil {
		return sc
	}
	providerID, sessionID := sc.Provider, ""
	if providerID == "" && sc.ProfileID != "" {
		if p, err := sessions.Profile(sc.ProfileID); err == nil {
			providerID = p.Provider
		}
	}
	if sc.TargetsSession() {
		snap, ok := sessions.Get(sc.TargetSessionID)
		if !ok {
			// Dispatch fails the run as target-gone; nothing is suppressed.
			return sc
		}
		providerID, sessionID = snap.Provider, snap.ID
	}
	if !notifiable(providerID, sessionID) {
		sc.Silent = false
	}
	return sc
}

func (r *Runner) Close() {
	r.cancel()
	r.mu.Lock()
	ctx := r.cron.Stop()
	for id, t := range r.expiry {
		t.Stop()
		delete(r.expiry, id)
	}
	r.mu.Unlock()
	<-ctx.Done()
	if r.unsubscribe != nil {
		r.unsubscribe()
	}
	r.keepWaiting()
	r.markSeen(r.now(), true)
}

// recoverLocked keeps the runs whose session goes on with its work (see ResumeRuns): its turn outlived the previous daemon or is continued by this one, or it waits for its usage limit to reset. It marks the other runs that were left running as interrupted and completes schedules whose target or limits are gone.
func (r *Runner) recoverLocked(sc protocol.Schedule) protocol.Schedule {
	// A run that may have done its work is not started a second time.
	interruptedOnce, changed := false, false
	if runs, err := r.store.ListScheduleRuns(sc.ID, 20); err == nil {
		for _, run := range runs {
			if run.Status != protocol.ScheduleRunRunning {
				continue
			}
			if r.inflight[sc.ID] == nil && r.sessions.GoesOn(run.SessionID) {
				r.inflight[sc.ID] = &inflightRun{runID: run.ID, sessionID: run.SessionID, phase: protocol.ScheduleRunPhaseRunning, startedAt: run.StartedAt}
				r.runSessions.Store(run.SessionID, sc.ID)
				resumed := sc
				resumed.Silent = run.Silent
				r.resumed = append(r.resumed, resumedRun{sc: resumed, run: run})
				continue
			}
			fin := r.now()
			run.Status = protocol.ScheduleRunInterrupted
			run.Error = "The daemon stopped before the scheduled run finished"
			run.FinishedAt = &fin
			_ = r.store.SaveScheduleRun(run)
			r.ended[run.Status]++
			interruptedOnce = interruptedOnce || r.ranOnce(sc, run)
			if started := run.StartedAt; sc.LastRunAt == nil || !started.Before(*sc.LastRunAt) {
				sc.LastRunAt, sc.LastStatus, changed = &started, run.Status, true
				if t := troubleOf(sc, run, r.sessionShowsError(run)); t != nil {
					sc.Trouble = t
				}
			}
			if run.Silent && run.SessionID != "" {
				_, _ = r.sessions.EndSilentRun(run.SessionID, run.ID, false)
			}
		}
	}
	complete := !sc.Completed && (interruptedOnce || r.shouldComplete(sc))
	if !sc.Completed && sc.TargetsSession() {
		if snap, ok := r.sessions.Get(sc.TargetSessionID); ok && snap.Archived || r.sessions.Gone(sc.TargetSessionID) {
			complete = true
		}
	}
	if !complete && !changed {
		return sc
	}
	sc.Completed = sc.Completed || complete
	if saved, err := r.store.SaveSchedule(sc); err == nil {
		return saved
	}
	return sc
}

func (r *Runner) ensureNextRunsLocked() {
	if len(r.entries) == 0 {
		return
	}
	if r.nextValid && !r.nextEarliest.IsZero() {
		now := time.Now()
		if now.Before(r.nextEarliest) && !now.Round(0).Before(r.nextSnapWall) {
			return
		}
	}
	all := r.cron.Entries()
	if r.nextByID == nil {
		r.nextByID = make(map[cron.EntryID]time.Time, len(all))
	} else {
		clear(r.nextByID)
	}
	var earliest time.Time
	hasZero := false
	for i := range all {
		next := all[i].Next
		if next.IsZero() {
			hasZero = true
			continue
		}
		r.nextByID[all[i].ID] = next
		if earliest.IsZero() || next.Before(earliest) {
			earliest = next
		}
	}
	if r.nextBySched == nil {
		r.nextBySched = make(map[string]time.Time, len(r.entries))
	} else {
		clear(r.nextBySched)
	}
	for id, eid := range r.entries {
		if next, ok := r.nextByID[eid]; ok {
			r.nextBySched[id] = next
		}
	}
	r.nextEarliest = earliest
	r.nextSnapWall = time.Now().Round(0)
	r.nextValid = !hasZero && !earliest.IsZero()
}

func (r *Runner) List() ([]protocol.Schedule, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) == 0 {
		for i := range list {
			list[i].NextRunAt = nil
		}
		return list, nil
	}
	r.ensureNextRunsLocked()
	var nextTimes []time.Time
	for i := range list {
		list[i].NextRunAt = nil
		if next, hasNext := r.nextBySched[list[i].ID]; hasNext {
			if nextTimes == nil {
				nextTimes = make([]time.Time, len(list))
			}
			nextTimes[i] = next
			list[i].NextRunAt = &nextTimes[i]
		}
	}
	return list, nil
}

// Get returns a schedule by ID with its next run time.
func (r *Runner) Get(id string) (protocol.Schedule, error) {
	sc, ok, err := r.load(id)
	if err != nil {
		return sc, err
	}
	if !ok {
		return sc, fmt.Errorf("schedule %q not found", id)
	}
	r.mu.Lock()
	r.fillNextRunLocked(&sc)
	r.mu.Unlock()
	return sc, nil
}

func (r *Runner) fillNextRunLocked(sc *protocol.Schedule) {
	sc.NextRunAt = nil
	if eid, ok := r.entries[sc.ID]; ok {
		r.ensureNextRunsLocked()
		if next, hasNext := r.nextByID[eid]; hasNext {
			t := next
			sc.NextRunAt = &t
		}
	}
}

func (r *Runner) load(id string) (protocol.Schedule, bool, error) {
	return r.store.GetSchedule(id)
}

// validateDelivery keeps the saved chat for an app that does not know Schedule.DeliverTo, and checks another one.
func (r *Runner) validateDelivery(sc *protocol.Schedule, kept protocol.Schedule) error {
	switch sc.DeliverTo = strings.TrimSpace(sc.DeliverTo); sc.DeliverTo {
	case "", kept.DeliverTo:
		sc.DeliverTo = kept.DeliverTo
		return nil
	case protocol.ScheduleDeliverNone:
		sc.DeliverTo = ""
		return nil
	}
	chats := r.chats.Load()
	if chats == nil {
		return errors.New("no bot is connected to a chat service")
	}
	return (*chats).CheckChat(sc.DeliverTo)
}

// validate normalizes user-editable fields and rejects invalid cadence, timezone, limits or targets. kept is the stored schedule, or the zero one for a new schedule: its target session and directory are not re-checked, so a schedule whose session was archived or whose directory is gone can still be paused, renamed or deleted.
func (r *Runner) validate(sc *protocol.Schedule, kept protocol.Schedule) error {
	sc.Prompt = strings.TrimSpace(sc.Prompt)
	sc.Name = strings.TrimSpace(sc.Name)
	sc.Cron = strings.TrimSpace(sc.Cron)
	sc.Timezone = strings.TrimSpace(sc.Timezone)
	sc.TargetSessionID = strings.TrimSpace(sc.TargetSessionID)
	sc.Until = strings.TrimSpace(sc.Until)
	sc.ProfileID = strings.TrimSpace(sc.ProfileID)
	if err := r.validateDelivery(sc, kept); err != nil {
		return err
	}
	if sc.Prompt == "" {
		return errors.New("schedule prompt is required")
	}
	if err := normalizeTriggers(sc); err != nil {
		return err
	}
	if sc.TimeLimitMinutes < 0 || sc.TimeLimitMinutes > protocol.MaxScheduleTimeLimitMinutes {
		return fmt.Errorf("the time limit of a run must be between 0 and %d minutes", protocol.MaxScheduleTimeLimitMinutes)
	}
	if sc.At != nil {
		if err := r.validateAt(sc, kept); err != nil {
			return err
		}
	} else if sc.EventOnly() {
		if !sc.HasTrigger() {
			return errors.New("schedule requires a time, a cron expression or an interval, or a webhook or pull request trigger")
		}
		sc.Cron, sc.EveryMs, sc.Timezone = "", 0, ""
	} else if _, err := scheduleSpec(*sc); err != nil {
		return err
	}
	if sc.MaxRuns < 0 {
		return errors.New("maxRuns must be a positive integer")
	}
	if sc.PreRun != nil {
		sc.PreRun.Command = strings.TrimSpace(sc.PreRun.Command)
		if sc.PreRun.TimeoutMs < 0 {
			return errors.New("pre-run timeout must not be negative")
		}
		if sc.PreRun.Command == "" {
			sc.PreRun = nil
		}
	}
	switch sc.Isolation {
	case protocol.ScheduleIsolationNone, protocol.ScheduleIsolationLocal, protocol.ScheduleIsolationWorktree:
	default:
		return fmt.Errorf("invalid isolation %q (expected local or worktree)", sc.Isolation)
	}
	// An existing session has its own setup. A profile that was deleted later does not keep the schedule from being edited; its runs say what is missing.
	if sc.TargetsSession() {
		sc.ProfileID = ""
	} else if sc.ProfileID == "" && sc.Provider == "" {
		// Whoever clears the profile gives a provider; an edit with neither comes from an app that does not know profiles.
		sc.ProfileID = kept.ProfileID
	} else if sc.ProfileID != "" && sc.ProfileID != kept.ProfileID {
		p, err := r.sessions.Profile(sc.ProfileID)
		if err != nil {
			return err
		}
		sc.ProfileID = p.ID
	}
	if sc.BotID != "" && sc.BotID != kept.BotID {
		bot, ok, err := r.store.GetBot(sc.BotID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("bot %q not found", sc.BotID)
		}
		sc.BotID = bot.ID
	}
	r.validateKeptSession(sc, kept)
	if sc.TargetsSession() {
		snap, ok := r.sessions.Get(sc.TargetSessionID)
		if sc.TargetSessionID != kept.TargetSessionID {
			if !ok {
				return fmt.Errorf("session %q not found", sc.TargetSessionID)
			}
			if snap.Archived {
				return fmt.Errorf("session %q is archived", sc.TargetSessionID)
			}
		}
		sc.IsHeartbeat = true
		if ok && sc.WorkspaceID == "" {
			sc.WorkspaceID = snap.WorkspaceID
		}
		if ok && sc.Cwd == "" {
			sc.Cwd = snap.Cwd
		}
	} else if sc.Cwd != kept.Cwd || kept.TargetsSession() {
		if err := checkRunCwd(sc.Cwd); err != nil {
			return fmt.Errorf("%s does not exist or is not a directory", sc.Cwd)
		}
	}
	return nil
}

// validateAt checks the time of a one-time schedule: a new time must be ahead, and one that passed while the schedule was paused does not run when it is resumed.
func (r *Runner) validateAt(sc *protocol.Schedule, kept protocol.Schedule) error {
	if sc.Cron != "" || sc.EveryMs > 0 || sc.HasTrigger() {
		return errors.New("a schedule that runs once at a time takes no cron expression, interval or trigger")
	}
	at := sc.At.UTC().Truncate(time.Second)
	sc.At, sc.Timezone = &at, ""
	if at.After(r.now()) || movedAt(*sc, kept) == nil && (sc.Paused || !kept.Paused) {
		return nil
	}
	return errors.New("the time of the run has passed; choose a later one")
}

// movedAt is the time sc runs at once when that is another one than kept's.
func movedAt(sc, kept protocol.Schedule) *time.Time {
	if sc.At == nil || kept.At != nil && kept.At.Equal(*sc.At) {
		return nil
	}
	return sc.At
}

// onceAt fires at one time. The runner's reconcile starts a run whose time passed while the daemon was off.
type onceAt time.Time

func (o onceAt) Next(t time.Time) time.Time {
	if at := time.Time(o); at.After(t) {
		return at
	}
	return time.Time{}
}

// ranOnce reports whether run was the one of a one-time schedule, which it completes whatever its outcome. The user may have chosen another time meanwhile.
func (r *Runner) ranOnce(sc protocol.Schedule, run protocol.ScheduleRun) bool {
	return sc.At != nil && !run.Manual && !sc.At.After(r.now())
}

// anchoredEvery fires every interval on a grid anchored at a fixed time, so the phase survives daemon restarts (robfig's cron.Every restarts the interval from the moment it is registered, which starves long intervals on a daemon that restarts more often than the interval).
type anchoredEvery struct {
	anchor time.Time
	every  time.Duration
}

// anchoredTo is the grid of a schedule created at created, or now when it is new.
func anchoredTo(created time.Time, every time.Duration) anchoredEvery {
	if created.IsZero() {
		created = time.Now()
	}
	return anchoredEvery{anchor: created, every: every}
}

// Next returns the first grid point strictly after t; the first run is one interval after the anchor.
func (s anchoredEvery) Next(t time.Time) time.Time {
	if t.Before(s.anchor) {
		return s.anchor.Add(s.every)
	}
	n := t.Sub(s.anchor)/s.every + 1
	return s.anchor.Add(n * s.every)
}

type cronSpecKey struct {
	expr string
	tz   string
}

var (
	cronCacheMu   sync.RWMutex
	cronSpecCache = make(map[cronSpecKey]cron.Schedule)
)

const maxCronSpecCacheEntries = 2048

// scheduleSpec resolves the cadence into a robfig schedule: a fixed interval for EveryMs, else Cron evaluated in Timezone (see cronwake.Parse).
func scheduleSpec(sc protocol.Schedule) (cron.Schedule, error) {
	if sc.At != nil {
		return onceAt(*sc.At), nil
	}
	if sc.EveryMs > 0 {
		if sc.Every() < time.Second {
			return nil, errors.New("interval must be at least 1s")
		}
		return anchoredTo(sc.CreatedAt, sc.Every().Truncate(time.Second)), nil
	}
	cronExpr := strings.TrimSpace(sc.Cron)
	if cronExpr == "" {
		return nil, errors.New("schedule requires a cron expression or an interval")
	}
	if strings.Contains(sc.Cron, "TZ=") {
		return nil, errors.New("set the timezone field instead of a CRON_TZ prefix")
	}
	tz := strings.TrimSpace(sc.Timezone)
	key := cronSpecKey{expr: sc.Cron, tz: tz}
	cronCacheMu.RLock()
	if cached, ok := cronSpecCache[key]; ok {
		cronCacheMu.RUnlock()
		return cached, nil
	}
	cronCacheMu.RUnlock()

	result, err := cronwake.Parse(sc.Cron, tz)
	if err != nil {
		return nil, err
	}
	if every, ok := result.(cron.ConstantDelaySchedule); ok {
		return anchoredTo(sc.CreatedAt, every.Delay), nil
	}
	cronCacheMu.Lock()
	if len(cronSpecCache) >= maxCronSpecCacheEntries {
		clear(cronSpecCache)
	}
	cronSpecCache[key] = result
	cronCacheMu.Unlock()
	return result, nil
}

func (r *Runner) Create(sc protocol.Schedule) (protocol.Schedule, error) {
	if sc.ID == "" {
		sc.ID = "sched-" + uuid.NewString()[:8]
	}
	if err := r.validate(&sc, protocol.Schedule{}); err != nil {
		return sc, err
	}
	if sc.ExpiresAt != nil && !sc.ExpiresAt.After(r.now()) {
		return sc, errors.New("expiresAt must be in the future")
	}
	sc.RunCount = 0
	sc.Completed = false
	sc.Deferred = nil
	sc.LastRunAt = nil
	sc.LastStatus = ""
	sc.Trouble = nil
	sc.NextRunAt = nil
	r.mu.Lock()
	if err := r.syncEndpointLocked(&sc, nil); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return sc, err
	}
	if !saved.Paused {
		_ = r.registerLocked(saved)
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	return saved, nil
}

// Update replaces the user-editable fields of a schedule; run bookkeeping (RunCount, LastRun*, Completed, Deferred) stays daemon-owned. A schedule that ended because its session or directory was gone starts again when it gets another one, or once the directory is back, unless it also reached its limits. Pausing drops a deferred or waiting run.
func (r *Runner) Update(sc protocol.Schedule) (protocol.Schedule, error) {
	r.mu.Lock()
	cur, ok, err := r.load(sc.ID)
	if err != nil || !ok {
		r.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("schedule %q not found", sc.ID)
		}
		return sc, err
	}
	if err := r.validate(&sc, cur); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	sc.CreatedAt = cur.CreatedAt
	if sc.Prompt == cur.Prompt && sc.Until == cur.Until {
		sc.PromptBy = cur.PromptBy
	}
	sc.RunCount = cur.RunCount
	sc.LastRunAt = cur.LastRunAt
	sc.LastStatus = cur.LastStatus
	retargeted := sc.TargetSessionID != cur.TargetSessionID || !sc.TargetsSession() && sc.Cwd != cur.Cwd
	// A one-time schedule that ran is armed again by another time or a cadence.
	rearmed := movedAt(sc, cur) != nil || cur.At != nil && sc.At == nil
	sc.Completed = cur.Completed && (!retargeted && !rearmed && !r.directoryBack(cur) || r.shouldComplete(sc))
	if sc.Completed && cur.Paused != sc.Paused {
		r.mu.Unlock()
		return cur, ErrScheduleCompleted
	}
	sc.Deferred = cur.Deferred
	idle := sc.Paused || sc.Completed
	if idle {
		sc.Deferred = nil
	}
	sc.NextRunAt = nil
	// Whoever changes the schedule has seen how it is.
	sc.Trouble = nil
	if err := r.syncEndpointLocked(&sc, &cur); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return sc, err
	}
	r.unregisterCadenceLocked(saved.ID)
	if !idle {
		if saved.Deferred != nil {
			r.deferred[saved.ID] = struct{}{}
			r.deferredDirty = true
		} else {
			if _, had := r.deferred[saved.ID]; had {
				delete(r.deferred, saved.ID)
				r.deferredDirty = true
			}
		}
		_ = r.registerLocked(saved)
	} else {
		if _, had := r.deferred[saved.ID]; had {
			delete(r.deferred, saved.ID)
			r.deferredDirty = true
		}
		r.removePRTriggerLocked(saved.ID)
		r.dropWaitingLocked(saved.ID)
		// A paused schedule takes no events, and the ones that waited for it are dropped rather than run on resume.
		r.dropTriggersLocked(saved, idleReason(saved))
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	if idle && cur.Deferred != nil {
		r.pushRuntime()
	}
	if !idle {
		go r.drain(saved.ID)
	}
	return saved, nil
}

// syncEndpointLocked keeps the schedule's webhook endpoint in step with its trigger: a new trigger gets an endpoint with a generated id and secret, an edited one keeps its endpoint and dispatch count (reset when the schedule is resumed), and a removed one loses it. cur is the stored schedule, nil on create.
func (r *Runner) syncEndpointLocked(sc *protocol.Schedule, cur *protocol.Schedule) error {
	if sc.Webhook == nil {
		if cur != nil && cur.Webhook != nil {
			return r.store.DeleteWebhookEndpoint(protocol.WebhookTargetSchedule, sc.ID)
		}
		return nil
	}
	ep, err := r.store.EnsureWebhookEndpoint(protocol.WebhookTargetSchedule, sc.ID, sc.Webhook.Preset)
	if err != nil {
		return err
	}
	sc.Webhook.EndpointID = ep.ID
	sc.Webhook.Dispatched = 0
	if cur != nil && cur.Webhook != nil && !(cur.Paused && !sc.Paused) {
		sc.Webhook.Dispatched = cur.Webhook.Dispatched
	}
	return nil
}

// SetPaused pauses or resumes a schedule; completed schedules cannot change state.
func (r *Runner) SetPaused(id string, paused bool) (protocol.Schedule, error) {
	sc, err := r.Get(id)
	if err != nil {
		return sc, err
	}
	if sc.Completed {
		return sc, ErrScheduleCompleted
	}
	if sc.Paused == paused {
		return sc, nil
	}
	sc.Paused = paused
	return r.Update(sc)
}

func (r *Runner) Delete(id string) error {
	r.mu.Lock()
	r.unregisterLocked(id)
	r.dropWaitingLocked(id)
	if _, had := r.deferred[id]; had {
		delete(r.deferred, id)
		r.deferredDirty = true
	}
	_ = r.store.ClearScheduleTriggers(id)
	_ = r.store.DeleteWebhookEndpoint(protocol.WebhookTargetSchedule, id)
	r.mu.Unlock()
	err := r.store.DeleteSchedule(id)
	r.pushRuntime()
	return err
}

func (r *Runner) Logs(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	if _, ok, err := r.load(scheduleID); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("schedule %q not found", scheduleID)
	}
	return r.store.ListScheduleRuns(scheduleID, limit)
}

// Results returns the latest runs of all schedules that have something to tell.
func (r *Runner) Results() (protocol.ScheduleResults, error) {
	runs, quiet, err := r.store.ListScheduleResults(r.now().Add(-protocol.ScheduleResultsPeriod), protocol.MaxScheduleResults)
	if err != nil {
		return protocol.ScheduleResults{}, err
	}
	for i := range runs {
		runs[i].Summary = protocol.NotificationPreview(runs[i].Summary)
		if snap, ok := r.sessions.Get(runs[i].SessionID); ok {
			runs[i].WorkspaceID = snap.WorkspaceID
		}
	}
	return protocol.ScheduleResults{Runs: append([]protocol.ScheduleRun{}, runs...), Quiet: quiet}, nil
}

// RunOnce triggers an immediate manual run; it does not move the cadence, count toward MaxRuns or complete the schedule. A manual run is not deferred or queued: it fails at once when its session is busy or every run slot is taken.
func (r *Runner) RunOnce(scheduleID string) (protocol.ScheduleRun, error) {
	sc, ok, err := r.load(scheduleID)
	if err != nil {
		return protocol.ScheduleRun{}, err
	}
	if !ok {
		return protocol.ScheduleRun{}, fmt.Errorf("schedule %q not found", scheduleID)
	}
	if sc.Completed {
		return protocol.ScheduleRun{}, ErrScheduleCompleted
	}
	return r.start(sc, true, false)
}

// TriggerWebhook offers a verified webhook delivery, with the request body for the placeholders of the prompt, to the schedule its endpoint dispatches to and returns the protocol.WebhookResult* outcome: deliveries for a schedule without a webhook trigger, or one that is paused or completed, are ignored, and events outside its filters are filtered. Only a delivery that is queued is in the delivery log then.
func (r *Runner) TriggerWebhook(scheduleID string, ev protocol.ScheduleRunTrigger, body []byte) (string, error) {
	sc, ok, err := r.load(scheduleID)
	if err != nil {
		return "", err
	}
	if !ok || sc.Webhook == nil {
		return protocol.WebhookResultIgnored, nil
	}
	if !protocol.WebhookEventMatches(sc.Webhook.Events, ev.Event, ev.Action) {
		return protocol.WebhookResultFiltered, nil
	}
	ev.Payload = webhookBodyValues(sc.Prompt, body)
	if isKajiEvent(ev.Event, body) {
		ev.KajiEvent = body
	}
	queued, err := r.trigger(scheduleID, sc.Webhook.EndpointID, ev)
	if err != nil {
		return "", err
	}
	if !queued {
		return protocol.WebhookResultIgnored, nil
	}
	return protocol.WebhookResultQueued, nil
}

// WebhookLogLine is the line of the delivery log for an event of a verified sender.
func WebhookLogLine(ev protocol.ScheduleRunTrigger, result string, status int) protocol.HookDelivery {
	return protocol.HookDelivery{ReceivedAt: ev.ReceivedAt, Result: result, Status: status, Event: ev.Event, Action: ev.Action, Repository: ev.Repository, Number: ev.Number, DeliveryID: ev.DeliveryID}
}

// PreviewWebhook returns what TriggerWebhook would do with a delivery, without doing it.
func (r *Runner) PreviewWebhook(scheduleID string, ev protocol.ScheduleRunTrigger) (string, error) {
	sc, ok, err := r.load(scheduleID)
	switch {
	case err != nil:
		return "", err
	case !ok || sc.Webhook == nil:
		return protocol.WebhookResultIgnored, nil
	case !protocol.WebhookEventMatches(sc.Webhook.Events, ev.Event, ev.Action):
		return protocol.WebhookResultFiltered, nil
	case sc.Paused || sc.Completed:
		return protocol.WebhookResultIgnored, nil
	}
	return protocol.WebhookResultQueued, nil
}

// Trigger queues an event-started run. Events wait in a durable per-schedule queue while a run is in flight, while every run slot is taken or while a heartbeat target is busy, and start one run each, in order, except for those of a Kaji (see kaji_events.go); a queued event survives a daemon restart until its run starts, and a started run is never replayed, because the daemon cannot prove it had no side effects. It reports false for a schedule that is gone, paused or completed.
func (r *Runner) Trigger(scheduleID string, ev protocol.ScheduleRunTrigger) (bool, error) {
	return r.trigger(scheduleID, "", ev)
}

// trigger is Trigger, and adds an event that came through a webhook endpoint to the delivery log. Nothing can take the event from the queue before that, so whatever drops it finds its line.
func (r *Runner) trigger(scheduleID, endpointID string, ev protocol.ScheduleRunTrigger) (bool, error) {
	r.mu.Lock()
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok || sc.Paused || sc.Completed {
		r.mu.Unlock()
		return false, err
	}
	queued, err := r.store.EnqueueScheduleTrigger(scheduleID, ev, queueLimit(ev))
	if queued && endpointID != "" {
		if err := r.store.AddWebhookLog(endpointID, WebhookLogLine(ev, protocol.WebhookResultQueued, http.StatusAccepted)); err != nil {
			log.Printf("schedule %s: a delivery to its webhook is not logged: %v", scheduleID, err)
		}
	}
	r.mu.Unlock()
	if err != nil {
		return false, err
	}
	if !queued {
		return false, ErrTriggerQueueFull
	}
	// Starting the session (a worktree, setup scripts) can outlast a sender's delivery timeout, so the run starts in the background and the caller answers at once.
	go r.drain(scheduleID)
	return true, nil
}

// ResumeQueuedTriggers starts the runs of events that were queued when the daemon stopped; call it once the runner's dependencies are wired.
func (r *Runner) ResumeQueuedTriggers() {
	ids, err := r.store.QueuedTriggerSchedules()
	if err != nil {
		return
	}
	for _, id := range ids {
		go r.drain(id)
	}
}

// drain starts the run of the schedule's oldest queued event unless a run is in flight; finish calls it again for the next one. The run goes through fire, so it takes a run slot (waiting for one past the concurrency cap) and is deferred while its heartbeat session is busy; the event stays queued until its run holds a slot.
func (r *Runner) drain(scheduleID string) {
	if r.ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	busy := r.inflight[scheduleID] != nil
	r.mu.Unlock()
	if busy {
		return
	}
	if has, err := r.store.HasScheduleTriggers(scheduleID); err != nil || !has {
		return
	}
	r.fire(scheduleID)
}

// takeTrigger takes the schedule's next queued event (nextEvent) for a run that holds its slot. A webhook run that reaches the trigger's MaxRuns pauses the schedule (the circuit breaker) and drops what is still queued.
func (r *Runner) takeTrigger(scheduleID string) (*protocol.ScheduleRunTrigger, bool) {
	r.mu.Lock()
	ev, ok, err := r.store.TakeScheduleTrigger(scheduleID, r.nextEventLocked)
	if err != nil || !ok {
		r.mu.Unlock()
		return nil, false
	}
	var changed *protocol.Schedule
	sc, found, err := r.load(scheduleID)
	if err == nil && found && ev.KajiEvent != nil {
		// It may be another event than the one that came, or have other ages by now.
		ev.Payload = webhookBodyValues(sc.Prompt, ev.KajiEvent)
	}
	if err == nil && found && ev.Source == protocol.ScheduleTriggerWebhook && sc.Webhook != nil {
		sc.Webhook.Dispatched++
		tripped := sc.Webhook.MaxRuns > 0 && sc.Webhook.Dispatched >= sc.Webhook.MaxRuns
		if tripped {
			sc.Paused = true
			sc.Deferred = nil
			if _, had := r.deferred[sc.ID]; had {
				delete(r.deferred, sc.ID)
				r.deferredDirty = true
			}
			r.unregisterLocked(sc.ID)
			r.dropWaitingLocked(sc.ID)
			r.dropTriggersLocked(sc, protocol.WebhookDroppedRunLimit)
		}
		if saved, err := r.store.SaveSchedule(sc); err == nil {
			if f := r.inflight[scheduleID]; f != nil {
				f.counted, f.tripped = true, tripped
			}
			r.fillNextRunLocked(&saved)
			changed = &saved
		}
	}
	r.mu.Unlock()
	if changed != nil {
		r.notify(*changed)
	}
	return &ev, true
}

// idleReason says why a paused or completed schedule drops its events.
func idleReason(sc protocol.Schedule) string {
	if sc.Completed {
		return protocol.WebhookDroppedCompleted
	}
	return protocol.WebhookDroppedPaused
}

// dropTriggersLocked drops the events that wait for a schedule that takes none any more.
func (r *Runner) dropTriggersLocked(sc protocol.Schedule, reason string) {
	endpointID := ""
	if sc.Webhook != nil {
		endpointID = sc.Webhook.EndpointID
	}
	if err := r.store.DropScheduleTriggers(sc.ID, endpointID, reason); err != nil {
		log.Printf("schedule %s: drop its waiting events: %v", sc.ID, err)
	}
}

// giveBack is for a run in flight that reached no session: its event goes back to the queue, behind those that arrived meanwhile, and what takeTrigger did for it is undone. A schedule that takes no events any more drops it.
func (r *Runner) giveBack(scheduleID string, ev protocol.ScheduleRunTrigger) {
	r.mu.Lock()
	sc, ok, err := r.load(scheduleID)
	var changed *protocol.Schedule
	if f := r.inflight[scheduleID]; err == nil && ok && f != nil && f.counted && sc.Webhook != nil && sc.Webhook.Dispatched > 0 {
		sc.Webhook.Dispatched--
		resume := f.tripped && sc.Paused && !sc.Completed
		if resume {
			sc.Paused = false
		}
		f.counted, f.tripped = false, false
		if saved, err := r.store.SaveSchedule(sc); err == nil {
			if resume {
				_ = r.registerLocked(saved)
			}
			r.fillNextRunLocked(&saved)
			changed = &saved
		}
	}
	if err != nil || ok {
		_, _ = r.store.EnqueueScheduleTrigger(scheduleID, ev, queueLimit(ev)+1)
	}
	if err == nil && ok && (sc.Paused || sc.Completed) {
		r.dropTriggersLocked(sc, idleReason(sc))
		changed = &sc
	}
	r.mu.Unlock()
	if changed != nil {
		r.notify(*changed)
	}
}

// fire is the cadence callback, also used for deferral retries, runs that waited for a slot and queued events: it skips paused/completed schedules and overlapping runs, completes schedules past their limits, defers runs whose session is busy and queues runs past the concurrency cap. A schedule with queued events runs the oldest one, whatever brought it due.
func (r *Runner) fire(id string) {
	r.mu.Lock()
	r.nextValid = false
	r.mu.Unlock()
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Paused || sc.Completed {
		return
	}
	if r.shouldComplete(sc) {
		r.complete(id)
		return
	}
	_, _ = r.start(sc, false, true)
}

func (r *Runner) shouldComplete(sc protocol.Schedule) bool {
	if sc.ExpiresAt != nil && !r.now().Before(*sc.ExpiresAt) {
		return true
	}
	return sc.MaxRuns > 0 && sc.RunCount >= sc.MaxRuns
}

// directoryBack reports whether a completed schedule ended because its directory was gone, which exists again.
func (r *Runner) directoryBack(sc protocol.Schedule) bool {
	runs, err := r.store.ListScheduleRuns(sc.ID, 1)
	return err == nil && len(runs) == 1 && !sc.TargetsSession() && runs[0].Error == errCwdGone(sc.Cwd).Error() && checkRunCwd(sc.Cwd) == nil
}

// complete marks a schedule terminal and removes it from the cadence.
func (r *Runner) complete(id string) {
	r.mu.Lock()
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Completed {
		r.mu.Unlock()
		return
	}
	sc.Completed = true
	sc.Deferred = nil
	if _, had := r.deferred[id]; had {
		delete(r.deferred, id)
		r.deferredDirty = true
	}
	r.unregisterLocked(id)
	r.dropWaitingLocked(id)
	r.dropTriggersLocked(sc, protocol.WebhookDroppedCompleted)
	saved, err := r.store.SaveSchedule(sc)
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
	r.pushRuntime()
}

// registerLocked arms an active schedule: its cadence (none for an event-only schedule), its expiry, and its PR trigger.
func (r *Runner) registerLocked(sc protocol.Schedule) error {
	id := sc.ID
	if sc.PRTrigger != nil && r.prTriggers != nil {
		r.prTriggers.Set(id, sc.PRTrigger.URL, sc.PRTrigger.Change)
	} else {
		r.removePRTriggerLocked(id)
	}
	if !sc.EventOnly() {
		spec, err := scheduleSpec(sc)
		if err != nil {
			return err
		}
		r.entries[id] = r.cron.Schedule(spec, cron.FuncJob(func() { r.fire(id) }))
		r.nextValid = false
	}
	if sc.ExpiresAt != nil {
		r.expiry[id] = time.AfterFunc(time.Until(*sc.ExpiresAt), func() {
			if cur, ok, err := r.load(id); err == nil && ok && r.shouldComplete(cur) {
				r.complete(id)
			}
		})
	}
	return nil
}

// unregisterLocked disarms a schedule that is paused, completed or deleted.
func (r *Runner) unregisterLocked(id string) {
	r.unregisterCadenceLocked(id)
	r.removePRTriggerLocked(id)
}

func (r *Runner) removePRTriggerLocked(id string) {
	if r.prTriggers != nil {
		r.prTriggers.Remove(id)
	}
}

// unregisterCadenceLocked removes the schedule's cron entry and expiry timer.
func (r *Runner) unregisterCadenceLocked(id string) {
	if eid, ok := r.entries[id]; ok {
		r.cron.Remove(eid)
		delete(r.entries, id)
		r.nextValid = false
	}
	if t, ok := r.expiry[id]; ok {
		t.Stop()
		delete(r.expiry, id)
	}
}

// buildFireBody mirrors Paseo's heartbeat prompt: a heading identifying the schedule run followed by the prompt.
func buildFireBody(sc protocol.Schedule, run protocol.ScheduleRun) string {
	heading := fmt.Sprintf("Schedule fired (id=%s, run=%s).", sc.ID, run.ID)
	if sc.Name != "" {
		heading = fmt.Sprintf("Schedule %q fired (id=%s, run=%s).", sc.Name, sc.ID, run.ID)
	}
	return heading + "\n" + runPrompt(sc, run)
}

// runPrompt is the prompt a run's session receives: the schedule's prompt, the framed event that started the run (if a trigger did), and the silent-run instruction.
func runPrompt(sc protocol.Schedule, run protocol.ScheduleRun) string {
	prompt := sc.Prompt
	tag := eventTag()
	if sc.Webhook != nil {
		prompt = fillPayload(prompt, run.Trigger, tag)
	}
	if run.Trigger != nil {
		prompt += "\n\n" + frameTrigger(*run.Trigger, tag)
	}
	if sc.DeliverTo != "" {
		prompt += deliveryInstruction
	}
	return withSilentInstruction(sc, prompt+untilInstruction(sc))
}

// deliveryInstruction tells a run that people outside Kaji read its answer.
const deliveryInstruction = "\n\n---\n[Delivery]\nYour final answer is also sent to a chat outside Kaji, as plain text. Write it so that it can be read there on its own. To send a file with it, save the file in outbox/ in your working directory and put a Markdown link to outbox/ and its name into the answer."

// silentRunInstruction is the per-run suffix of a silent schedule's prompt (Cindy's buildSilentRunInstruction): the session learns that a successful run stays quiet and how to ask for the user.
const silentRunInstruction = "\n\n---\n[Silent scheduled run]\nSuccessful runs do not notify the user. Your progress and results stay visible in this chat. If this run needs the user's attention, call the Kaji `schedule_notify` tool with a short message saying what they should look at."

func withSilentInstruction(sc protocol.Schedule, prompt string) string {
	if !sc.Silent {
		return prompt
	}
	return prompt + silentRunInstruction
}

// checkRunCwd fails a run whose working directory was removed; such a schedule can never succeed again.
func checkRunCwd(cwd string) error {
	if cwd == "" {
		return nil
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return errCwdGone(cwd)
	}
	return nil
}

func errCwdGone(cwd string) errTargetGone {
	return errTargetGone{fmt.Sprintf("working directory %s no longer exists", cwd)}
}

// start takes a run slot, records a running run and launches it; the turn is awaited in the background and finish() settles the schedule. A scheduled run whose heartbeat session is busy is deferred, and one past the concurrency cap waits for a slot; both return a zero run and no error. With takeEvent the run takes the schedule's oldest queued event once it holds its slot, so a deferred or waiting run leaves the event queued; an event-only schedule with no queued event starts nothing.
func (r *Runner) start(sc protocol.Schedule, manual, takeEvent bool) (protocol.ScheduleRun, error) {
	sc = r.inKeptSession(sc)
	// A schedule whose own run is in flight skips the overlapping fire: its session is busy with that run, which is no reason to defer another one.
	r.mu.Lock()
	overlapping := r.inflight[sc.ID] != nil
	_, unsaved := r.unsaved[sc.ID]
	r.mu.Unlock()
	if overlapping {
		return protocol.ScheduleRun{}, fmt.Errorf("schedule %q already has a running run", sc.ID)
	}
	if unsaved {
		return protocol.ScheduleRun{}, fmt.Errorf("the end of the last run of schedule %q could not be saved yet", sc.ID)
	}
	if takeEvent && sc.EventOnly() {
		if has, err := r.store.HasScheduleTriggers(sc.ID); err != nil || !has {
			// Nothing to run: a deferral left behind would be retried on every reconcile tick.
			r.clearDeferral(sc.ID)
			return protocol.ScheduleRun{}, err
		}
	}
	r.mu.Lock()
	held := r.restartHold
	r.mu.Unlock()
	if held {
		if manual {
			return protocol.ScheduleRun{}, errors.New("the daemon is preparing to restart; run the schedule again once it is back")
		}
		r.deferRun(sc.ID, protocol.ScheduleDeferDaemonRestart)
		return protocol.ScheduleRun{}, nil
	}
	if !manual && !r.sessions.AutomationsStoppedUntil().IsZero() {
		r.deferRun(sc.ID, protocol.ScheduleDeferDayBudget)
		return protocol.ScheduleRun{}, nil
	}
	if reason := r.busyReason(sc, manual); reason != "" {
		if manual {
			return protocol.ScheduleRun{}, errBusy{sessionID: sc.TargetSessionID, reason: reason}
		}
		r.deferRun(sc.ID, reason)
		return protocol.ScheduleRun{}, nil
	}
	run := protocol.ScheduleRun{
		ID:         "run-" + uuid.NewString()[:8],
		ScheduleID: sc.ID,
		Status:     protocol.ScheduleRunRunning,
		StartedAt:  r.now(),
		Manual:     manual,
	}
	if taken, err := r.takeSlot(sc, run, manual); !taken {
		return protocol.ScheduleRun{}, err
	}
	if takeEvent {
		if ev, ok := r.takeTrigger(sc.ID); ok {
			run.Trigger = ev
		} else if sc.EventOnly() {
			r.mu.Lock()
			delete(r.inflight, sc.ID)
			r.mu.Unlock()
			r.releaseSlot()
			return protocol.ScheduleRun{}, nil
		}
	}
	r.mu.Lock()
	ops := r.ws
	notifiable := r.notifiable
	r.mu.Unlock()
	sc.Provider = runProvider(sc)
	sc = silentIfNotifiable(sc, notifiable, r.sessions)
	run.Silent = sc.Silent
	if err := r.store.SaveScheduleRun(run); err != nil {
		return protocol.ScheduleRun{}, r.unrecorded(sc.ID, run, err)
	}
	r.reportRunActivity(run.ID, true)

	if sc.PreRun != nil {
		// The gate may take a while, so a gated run continues in the background and RunOnce returns it still running.
		go r.gate(sc, run, ops)
		return run, nil
	}
	return r.dispatch(sc, run, ops), nil
}

// unrecorded gives up a run that the database, on a full disk for example, does not take: nobody would know later that it ran, and it would run again. A scheduled one waits for the next look at the clock.
func (r *Runner) unrecorded(scheduleID string, run protocol.ScheduleRun, err error) error {
	if run.Trigger != nil {
		r.giveBack(scheduleID, *run.Trigger)
	}
	log.Printf("schedule %s: the run is not started, since it cannot be saved: %v", scheduleID, err)
	r.mu.Lock()
	delete(r.inflight, scheduleID)
	if !run.Manual && !slices.Contains(r.waiting, scheduleID) {
		r.waiting = append(r.waiting, scheduleID)
	}
	r.mu.Unlock()
	r.pushRuntime()
	return fmt.Errorf("the run cannot be saved: %w", err)
}

// dispatch starts the run's session (or prompts the heartbeat target) and awaits its turn in the background.
func (r *Runner) dispatch(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) protocol.ScheduleRun {
	r.mu.Lock()
	botChat := r.botChat
	r.mu.Unlock()
	// The pre-run command took its time, and the session may be gone since.
	sc = r.inKeptSession(sc)
	var sessionID string
	var err error
	if sc.BotID != "" && botChat != nil {
		bot, ok, lookup := r.store.GetBot(sc.BotID)
		if lookup == nil && !ok {
			return r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", "the bot of this schedule was deleted", true)
		}
		if run.Manual {
			r.sessions.LiftStop(bot.HomeSessionID)
		}
		sessionID, err = botChat(r.ctx, sc.BotID, runPrompt(sc, run), "schedule:"+sc.ID, protocol.ScheduleRunSource(run.ID), automationOf(run))
		if errors.Is(err, session.ErrStopped) {
			err = errBusy{sessionID: bot.HomeSessionID, reason: protocol.ScheduleDeferStopped}
		}
	} else if sc.TargetsSession() {
		sessionID, err = r.promptTargetSession(sc, run)
	} else {
		sessionID, err = r.launchNewSession(sc, &run, ops)
		if err == nil && sc.KeepSession {
			r.keepSession(sc, sessionID)
		}
	}
	if err != nil {
		if busy, ok := err.(errBusy); ok && !run.Manual {
			r.deferStarted(sc.ID, run, busy.reason)
			return run
		}
		_, gone := err.(errTargetGone)
		// Without its kept session the schedule goes on in a new one.
		gone = gone && !(sc.KeepSession && sc.TargetsSession())
		return r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", err.Error(), gone)
	}
	run.SessionID = sessionID
	_ = r.store.SaveScheduleRun(run)
	r.setWorking(sc.ID, sessionID)
	r.clearDeferral(sc.ID)

	go r.await(sc, run, ops)
	return run
}

// gate runs the schedule's pre-run command before any session starts, then dispatches, skips or fails the run on its decision. A skipped run starts nothing and notifies nobody. A failed gate alerts the user unless it looks transient, in which case it stays quiet until the outage has lasted a day, then alerts at most once a day.
func (r *Runner) gate(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) {
	if !sc.TargetsSession() {
		if err := checkRunCwd(sc.Cwd); err != nil {
			r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", err.Error(), true)
			return
		}
	}
	var env map[string]string
	var mask Mask
	if ops != nil {
		env = ops.ProcessEnv(sc.WorkspaceID, sc.Cwd)
		mask = func(text string, cut bool) string { return ops.RedactOutput(sc.WorkspaceID, text, cut) }
	}
	res, reason := runPreRun(r.ctx, *sc.PreRun, protocol.ScheduleHookInput{
		ScheduleID: sc.ID,
		Name:       sc.Name,
		RunID:      run.ID,
		FiredAt:    run.StartedAt.Format(time.RFC3339Nano),
		WorkingDir: sc.Cwd,
		Trigger:    run.Trigger,
	}, sc.Cwd, env, mask)
	if r.ctx.Err() != nil {
		// Daemon shutdown: the run stays "running" and is marked interrupted on the next start.
		return
	}
	run.Hook = &res
	if _, ok, err := r.load(sc.ID); err == nil && !ok {
		// Deleted while the gate ran; finish only gives the slot back.
		r.finish(sc.ID, run, protocol.ScheduleRunSkipped, "", "", false)
		return
	}
	switch res.Decision {
	case protocol.ScheduleHookRun:
		_ = r.store.ClearScheduleHookOutage(sc.ID)
		_ = r.store.SaveScheduleRun(run)
		r.dispatch(sc, run, ops)
	case protocol.ScheduleHookSkip:
		_ = r.store.ClearScheduleHookOutage(sc.ID)
		r.finish(sc.ID, run, protocol.ScheduleRunSkipped, firstLine(res.StdoutTail), "", false)
	default:
		run.Notified = r.gateFailureAlerts(sc.ID, res.Transient)
		r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", reason, false)
		if run.Notified && sc.TargetsSession() && !sc.KeepSession {
			// A run without a session has nothing to raise attention on; a heartbeat's session carries the alert. A schedule that creates its session tells it itself (see troubleOf).
			_, _ = r.sessions.RaiseAttention(sc.TargetSessionID, protocol.AttentionError, reason)
		}
	}
}

// gateFailureAlerts tracks the schedule's transient gate outage and reports whether this failure alerts the user. A non-transient failure always alerts and ends the outage.
func (r *Runner) gateFailureAlerts(scheduleID string, transient bool) bool {
	if !transient {
		_ = r.store.ClearScheduleHookOutage(scheduleID)
		return true
	}
	now := r.now()
	outage, ok, err := r.store.ScheduleHookOutage(scheduleID)
	if err != nil {
		return true
	}
	if !ok {
		_ = r.store.SaveScheduleHookOutage(scheduleID, store.ScheduleHookOutage{FirstFailedAt: now})
		return false
	}
	if !shouldEscalateTransient(outage, now) {
		return false
	}
	outage.LastEscalatedAt = now
	_ = r.store.SaveScheduleHookOutage(scheduleID, outage)
	return true
}

// Notify is the schedule_notify tool: it flags the session's running scheduled run as alerted and raises attention on the session with message, so a silent round reaches the user.
func (r *Runner) Notify(sessionID, message string) (protocol.ScheduleRun, error) {
	snap, ok := r.sessions.Get(sessionID)
	if !ok {
		return protocol.ScheduleRun{}, fmt.Errorf("session %q not found", sessionID)
	}
	runID := snap.Labels[protocol.LabelScheduleRun]
	if runID == "" {
		return protocol.ScheduleRun{}, errors.New("this session was not started by a schedule")
	}
	r.mu.Lock()
	run, ok, err := r.store.GetScheduleRun(runID)
	if err == nil && (!ok || run.Status != protocol.ScheduleRunRunning) {
		err = fmt.Errorf("scheduled run %s is no longer running", runID)
	}
	if err == nil {
		run.Notified = true
		err = r.store.SaveScheduleRun(run)
	}
	r.mu.Unlock()
	if err != nil {
		return protocol.ScheduleRun{}, err
	}
	if _, err := r.sessions.RaiseAttention(sessionID, protocol.AttentionFinished, strings.TrimSpace(message)); err != nil {
		return run, err
	}
	return run, nil
}

// runLabels link a session to the run it serves; the silent label is set only while a silent round is in flight.
func runLabels(sc protocol.Schedule, runID string) map[string]string {
	labels := map[string]string{protocol.LabelScheduleID: sc.ID, protocol.LabelScheduleRun: runID}
	if sc.Silent {
		labels[protocol.LabelScheduleSilent] = runID
	}
	return labels
}

// newRunLabels are the labels of the session that a run gets of its own.
func newRunLabels(sc protocol.Schedule, run protocol.ScheduleRun) map[string]string {
	labels := runLabels(sc, run.ID)
	if !run.Manual {
		labels[protocol.LabelAutomation] = protocol.AutomationBySchedule
	}
	return labels
}

// automationOf says whether a run started by itself or because the user asked for it.
func automationOf(run protocol.ScheduleRun) string {
	if run.Manual {
		return protocol.AutomationByHand
	}
	return protocol.AutomationBySchedule
}

func (r *Runner) promptTargetSession(sc protocol.Schedule, run protocol.ScheduleRun) (string, error) {
	runID := run.ID
	snap, ok := r.sessions.Get(sc.TargetSessionID)
	if !ok && !r.sessions.Gone(sc.TargetSessionID) {
		return "", fmt.Errorf("the record of session %s cannot be read", sc.TargetSessionID)
	}
	if !ok {
		return "", errTargetGone{fmt.Sprintf("session %s no longer exists", sc.TargetSessionID)}
	}
	if snap.Archived || snap.Status == protocol.SessionStatusClosed {
		return "", errTargetGone{fmt.Sprintf("session %s is archived", sc.TargetSessionID)}
	}
	if reason := r.sessionBusy(snap); reason != "" {
		return "", errBusy{sessionID: snap.ID, reason: reason}
	}
	if run.Manual {
		// The user asks for it now.
		r.sessions.LiftStop(snap.ID)
	} else if r.sessions.Stopped(snap.ID) {
		return "", errBusy{sessionID: snap.ID, reason: protocol.ScheduleDeferStopped}
	}
	labels := runLabels(sc, runID)
	if !sc.Silent {
		// An empty value removes a silent label an earlier round of this session may have left.
		labels[protocol.LabelScheduleSilent] = ""
	}
	if _, err := r.sessions.Update(protocol.UpdateSessionRequest{SessionID: snap.ID, Labels: labels}); err != nil {
		return "", err
	}
	body := buildFireBody(sc, run)
	ag, err := r.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: body, TurnStallMinutes: r.stallOverride(), SentFor: protocol.ScheduleRunSource(runID), Automation: automationOf(run)})
	if err == nil {
		if queuedID := queuedPrompt(ag, body); queuedID != "" {
			// The session started a turn between the busy check and the send. A run never waits in a session's queue, where it would hold its slot doing nothing, so the prompt is withdrawn and the run deferred.
			// When the removal fails the session already took the prompt off its queue, so the run went through.
			if _, rmErr := r.sessions.RemoveQueuedMessage(snap.ID, queuedID); rmErr == nil {
				err = errBusy{sessionID: snap.ID, reason: protocol.ScheduleDeferSessionRunning}
			}
		}
	}
	if err != nil {
		if sc.Silent {
			_, _ = r.sessions.EndSilentRun(snap.ID, runID, false)
		}
		return "", err
	}
	return snap.ID, nil
}

func (r *Runner) launchNewSession(sc protocol.Schedule, run *protocol.ScheduleRun, ops WorkspaceOps) (string, error) {
	cwd, wsID := sc.Cwd, sc.WorkspaceID
	if err := checkRunCwd(cwd); err != nil {
		return "", err
	}
	switch {
	case sc.Isolation != protocol.ScheduleIsolationNone:
		if ops == nil {
			return "", errors.New("per-run workspaces are unavailable")
		}
		ws, err := ops.CreateRunWorkspace(r.ctx, sc)
		if err != nil {
			return "", err
		}
		cwd, wsID = ws.Cwd, ws.ID
		run.WorkspaceID = ws.ID
		_ = r.store.SaveScheduleRun(*run)
	case wsID == "" && cwd != "" && ops != nil:
		// The app shows a conversation in its workspace. It is not the run's own, so it is not archived with it.
		var err error
		if wsID, err = ops.FolderWorkspace(r.ctx, cwd); err != nil {
			return "", err
		}
	}
	title := "[Schedule] " + sc.Name
	if sc.Name == "" {
		title = "[Schedule] " + sc.ID
	}
	ag, err := r.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: wsID,
		Cwd:         cwd,
		Config: protocol.SessionConfig{
			Provider:       sc.Provider,
			Model:          sc.Model,
			Mode:           sc.Mode,
			ThinkingOption: sc.ThinkingOption,
			ProfileID:      sc.ProfileID,
			Title:          title,
			Labels:         newRunLabels(sc, *run),
			StartedBy:      protocol.ScheduleRunSource(run.ID),
		},
		Prompt:           runPrompt(sc, *run),
		TurnStallMinutes: r.stallOverride(),
	})
	if err != nil {
		// Without a session the per-run workspace is empty, so it is always archived.
		if run.WorkspaceID != "" {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
		return "", err
	}
	return ag.ID, nil
}

// await waits for the run's turn; on daemon shutdown the run is left "running", and the next daemon waits on if the session goes on (see recoverLocked). A turn stopped by its account usage limit is waiting, not failed: the run follows the continuation at reset, and fails only if the continuation is canceled. A turn the stall watchdog stopped (after the schedules stall limit without progress) fails the run, which releases its slot. So does a turn someone stopped or interrupted, whose session is kept because its work is not done.
func (r *Runner) await(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) {
	// The time limit stops a turn, so it waits for the one that a restart holds up.
	_ = r.sessions.WaitForRestart(r.ctx, run.SessionID)
	overdue := func() bool { return false }
	if limit := sc.TimeLimit(); limit > 0 {
		var stopped atomic.Bool
		overdue = stopped.Load
		// A run of the previous daemon keeps the time it used already.
		t := time.AfterFunc(max(0, limit-r.now().Sub(run.StartedAt)), func() {
			if r.ctx.Err() == nil {
				stopped.Store(true)
				// The user's own turns in the session, and what they started, go on.
				r.sessions.StopOperation(run.SessionID, protocol.ScheduleRunSource(run.ID))
			}
		})
		defer t.Stop()
	}
	wait := r.sessions.WaitForWork
	if sc.TargetsSession() || sc.BotID != "" {
		// The session has other work too. Its subagents may be about that, and the next round may be there to ask how far they are.
		wait = r.sessions.WaitForTurn
	}
	waitRes, err := wait(r.ctx, run.SessionID)
	if r.ctx.Err() != nil {
		return
	}
	status, summary, errText := protocol.ScheduleRunCompleted, waitRes.LastMessage, ""
	switch {
	case err != nil:
		status, summary, errText = protocol.ScheduleRunFailed, "", err.Error()
	case overdue() && (waitRes.Canceled || waitRes.Session.Status == protocol.SessionStatusError):
		status, summary, errText = protocol.ScheduleRunFailed, "", fmt.Sprintf("the run was stopped at its time limit of %s", protocol.FormatEveryDuration(sc.TimeLimit()))
	case waitRes.Session.Status == protocol.SessionStatusError:
		status, summary, errText = protocol.ScheduleRunFailed, "", waitRes.Session.LastError
	case waitRes.Canceled:
		status, summary, errText = protocol.ScheduleRunFailed, "", runStopped
	}
	run.Met = status == protocol.ScheduleRunCompleted && conditionMet(sc.Until, summary)
	if status == protocol.ScheduleRunCompleted {
		// Before the session and its workspace are archived, because the answer may link files there.
		run.DeliveryError = r.deliver(sc, run, waitRes.Session, summary)
	}
	switch {
	case sc.Silent:
		// A quiet round of a new-session schedule is archived with its workspace unless someone engaged with it meanwhile; an alerted or failed round stays visible whatever ArchiveOnFinish says.
		quiet := status == protocol.ScheduleRunCompleted && !r.runNotified(run.ID)
		archived, _ := r.sessions.EndSilentRun(run.SessionID, run.ID, quiet && !sc.TargetsSession() && !sc.KeepSession)
		if archived && run.WorkspaceID != "" && ops != nil {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
	case sc.ArchiveOnFinish && !sc.TargetsSession() && sc.BotID == "" && !waitRes.Canceled:
		archived, _ := r.sessions.ArchiveRun(run.SessionID, protocol.ScheduleRunSource(run.ID))
		if archived && run.WorkspaceID != "" && ops != nil {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
	}
	r.finish(sc.ID, run, status, summary, errText, false)
}

// runNotified reports whether schedule_notify flagged the run while it was in flight.
func (r *Runner) runNotified(runID string) bool {
	run, ok, err := r.store.GetScheduleRun(runID)
	return err == nil && ok && run.Notified
}

// finish persists the run outcome, which it returns, and advances schedule bookkeeping; scheduled runs may complete the schedule. A skipped run and one the user started by hand do not count toward MaxRuns.
func (r *Runner) finish(scheduleID string, run protocol.ScheduleRun, status, summary, errText string, targetGone bool) protocol.ScheduleRun {
	fin := r.now()
	run.Status = status
	run.Summary = summary
	run.Error = errText
	// It comes here again when the database did not take the end of the run.
	first := run.FinishedAt == nil
	if first {
		run.FinishedAt = &fin
	}

	r.reportRunActivity(run.ID, false)
	r.runSessions.CompareAndDelete(run.SessionID, scheduleID)

	shown, troubled := r.sessionShowsError(run), false
	r.mu.Lock()
	// Notify may have flagged the run while it was in flight; the lock keeps that flag from being overwritten.
	if cur, ok, err := r.store.GetScheduleRun(run.ID); err == nil && ok && cur.Notified {
		run.Notified = true
	}
	saveErr := r.store.SaveScheduleRun(run)
	if first {
		r.ended[status]++
	}
	delete(r.inflight, scheduleID)
	delete(r.unsaved, scheduleID)
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok {
		// Deleted while the run was in flight.
		r.mu.Unlock()
		r.releaseSlot()
		return run
	}
	started := run.StartedAt
	sc.LastRunAt = &started
	sc.LastStatus = status
	if t := troubleOf(sc, run, shown); t != nil {
		// One notice is enough until the user has seen it, however often the schedule fails.
		troubled = sc.Trouble == nil
		sc.Trouble = t
	} else if status == protocol.ScheduleRunCompleted {
		sc.Trouble = nil
	}
	// Whatever its outcome, a settled run ends the deferral; a deferral left behind would be retried on every reconcile tick.
	sc.Deferred = nil
	if _, had := r.deferred[scheduleID]; had {
		delete(r.deferred, scheduleID)
		r.deferredDirty = true
	}
	if status != protocol.ScheduleRunSkipped && !run.Manual {
		sc.RunCount++
	}
	if !sc.Completed && (targetGone || run.Met || r.ranOnce(sc, run) || (!run.Manual && r.shouldComplete(sc))) {
		sc.Completed = true
		sc.Deferred = nil
		r.unregisterLocked(sc.ID)
		r.dropWaitingLocked(sc.ID)
		r.dropTriggersLocked(sc, protocol.WebhookDroppedCompleted)
	}
	saved, err := sc, saveErr
	if err == nil {
		saved, err = r.store.SaveSchedule(sc)
	}
	if err != nil {
		// Without the end of the run the schedule would seem to have it still ahead. It is saved again with the next look at the clock, and nothing of this schedule starts until then.
		r.unsaved[scheduleID] = func() { r.finish(scheduleID, run, status, summary, errText, targetGone) }
		r.mu.Unlock()
		log.Printf("schedule %s: save the end of its run: %v", scheduleID, err)
		r.releaseSlot()
		return run
	}
	r.fillNextRunLocked(&saved)
	onTrouble := r.onTrouble
	r.mu.Unlock()
	r.notify(saved)
	if troubled && onTrouble != nil {
		onTrouble(saved)
	}
	r.releaseSlot()
	// The next queued event, if any, starts now that the run's slot is free.
	go r.drain(scheduleID)
	return run
}

func (r *Runner) notify(sc protocol.Schedule) {
	if r.onUpdate != nil {
		r.onUpdate(sc)
	}
}
