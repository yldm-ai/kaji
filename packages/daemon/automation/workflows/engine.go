//go:build !js

package workflows

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Engine compiles and executes Paseo/Kaji YAML workflows (session, shell, condition, parallel, delay, gate steps)
// with {{var}} / ${{steps.<id>.output}} template interpolation, cron triggers, and SQLite run persistence.
type Engine struct {
	projectBot func(string, string) (protocol.SessionConfig, error)
	// defaultAgent is the agent of a session step that names none, for the folder it works in.
	defaultAgent func(cwd string) protocol.ProjectAgent
	store        *store.Store
	sessions     *session.Manager
	onUpdate     func(protocol.WorkflowRun)
	// unreadRuns is for tellUnreadRuns.
	unreadRuns sync.Once

	// saveMu orders the changes of the saved workflows, each with the trigger that follows from it. It is taken before mu.
	saveMu          sync.Mutex
	mu              sync.Mutex
	active          map[string]context.CancelFunc
	gates           map[string]*pendingGate
	subjects        map[string]string // workflow ID + subject key -> run ID holding it
	worktrees       WorktreeFunc
	cron            *cron.Cron
	cronJobs        map[string]cron.EntryID
	hookIndex       map[string][]protocol.WorkflowSpec // lower(hook event) -> matching workflows
	hookIndexLoaded bool
	// stopWake ends the cronwake watch that catches cron triggers up after the host slept.
	stopWake context.CancelFunc
	// missedStarts queues the cron starts that came while no daemon ran, oldest first. Only the watch of the clock takes from it.
	missedStarts []missedStart
	closing      atomic.Bool
	// waits holds what ends each wait for a time, for reconcileCron.
	waits map[chan struct{}]time.Time
	// startedAt tells the runs of an earlier daemon from this engine's own.
	startedAt time.Time
	// holdOver is closed when the restart hold ends; nil while there is none. parked holds the runs waiting for it, and onParked hears each of them.
	holdActive  atomic.Bool
	parkedCount atomic.Int32
	holdOver    chan struct{}
	parked      map[string]bool
	onParked    func()
}

func NewEngine(st *store.Store, am *session.Manager, onUpdate func(protocol.WorkflowRun)) *Engine {
	e := &Engine{
		store:     st,
		sessions:  am,
		onUpdate:  onUpdate,
		active:    make(map[string]context.CancelFunc),
		gates:     make(map[string]*pendingGate),
		subjects:  make(map[string]string),
		parked:    make(map[string]bool),
		waits:     make(map[chan struct{}]time.Time),
		startedAt: time.Now(),
		cron:      cron.New(),
		cronJobs:  make(map[string]cron.EntryID),
		hookIndex: make(map[string][]protocol.WorkflowSpec),
	}
	e.cron.Start()
	wakeCtx, stopWake := context.WithCancel(context.Background())
	e.stopWake = stopWake
	e.ReloadCronTriggers()
	e.findMissedStarts()
	go cronwake.Watch(wakeCtx, e.reconcileCron)
	e.RecoverWaitingGates()
	return e
}

// Close stops workflow cron triggers and cancels active runs while preserving
// any waiting_gate checkpoints in SQLite so they resume seamlessly on restart.
func (e *Engine) Close() {
	e.closing.Store(true)
	if e.stopWake != nil {
		e.stopWake()
	}
	e.mu.Lock()
	if e.cron != nil {
		e.cron.Stop()
	}
	cancels := make([]context.CancelFunc, 0, len(e.active))
	for _, fn := range e.active {
		cancels = append(cancels, fn)
	}
	e.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// tellUnreadRuns logs that a start cannot take up the runs of the last daemon. Each of the three that do reads the list, and one line is enough.
func (e *Engine) tellUnreadRuns(err error) {
	e.unreadRuns.Do(func() {
		log.Printf("workflows: the unfinished runs cannot be read, so they are not taken up: %v", err)
	})
}

// RecoverWaitingGates rehydrates any workflow runs that were paused at a human-approval
// gate when the daemon stopped, re-registering their gate channels so ResolveGate resumes them.
func (e *Engine) RecoverWaitingGates() {
	if e.store == nil {
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		e.tellUnreadRuns(err)
		return
	}
	workflows, err := e.store.ListWorkflows()
	if err != nil {
		return
	}
	byID := make(map[string]protocol.WorkflowSpec, len(workflows))
	for _, wf := range workflows {
		byID[wf.ID] = wf
	}
	for _, run := range runs {
		if run.CurrentState != "" || run.Status != "waiting_gate" || run.PendingGate == nil {
			continue
		}
		wf, ok := byID[run.WorkflowID]
		startIdx := slices.IndexFunc(wf.Steps, func(st protocol.WorkflowStep) bool { return st.ID == run.PendingGate.StepID })
		if !ok || startIdx < 0 || !sameSteps(wf, run) {
			e.failRun(run, errWorkflowChanged)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		e.mu.Lock()
		if _, already := e.active[run.ID]; already {
			e.mu.Unlock()
			cancel()
			continue
		}
		e.active[run.ID] = cancel
		e.mu.Unlock()
		go e.executeRunFrom(ctx, wf, run, startIdx)
	}
}

// waitUntil waits for a time by the wall clock, or returns the error of ctx. A Go timer stands still while the host sleeps, so reconcileCron ends a wait whose time passed meanwhile.
func (e *Engine) waitUntil(ctx context.Context, at time.Time) error {
	over := make(chan struct{})
	e.mu.Lock()
	e.waits[over] = at
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.waits, over)
		e.mu.Unlock()
	}()
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	case <-over:
	}
	return nil
}

// reconcileCron runs each cron trigger missed while the host slept once, re-arms the triggers after a sleep, and ends the waits that are over.
func (e *Engine) reconcileCron(now time.Time, slept bool) {
	e.mu.Lock()
	if e.closing.Load() {
		e.mu.Unlock()
		return
	}
	missed := cronwake.Reconcile(e.cron, e.cronJobs, now, slept)
	for over, at := range e.waits {
		if !at.After(now) {
			delete(e.waits, over)
			close(over)
		}
	}
	e.mu.Unlock()
	for _, job := range missed {
		go job.Run()
	}
	e.makeUpStart()
}

// missedStart is a workflow that should have started while no daemon ran, and since when it did not.
type missedStart struct {
	workflowID string
	from       time.Time
	at         time.Time
}

// findMissedStarts looks for the cron starts that came while no daemon ran. The schedule runner writes down until when one did; what an older daemon left is not made up for.
func (e *Engine) findMissedStarts() {
	if e.store == nil {
		return
	}
	seen, err := e.store.SchedulesSeen()
	if err != nil || seen.IsZero() {
		return
	}
	list, err := e.store.ListWorkflows()
	if err != nil {
		return
	}
	for _, wf := range list {
		from := seen
		if wf.UpdatedAt.After(from) {
			from = wf.UpdatedAt
		}
		if at, ok := e.missed(wf, from); ok {
			e.missedStarts = append(e.missedStarts, missedStart{workflowID: wf.ID, from: from, at: at})
		}
	}
	slices.SortStableFunc(e.missedStarts, func(a, b missedStart) int { return a.at.Compare(b.at) })
}

// missed returns the cron start of wf that nobody was there for after from, when it did not run since.
func (e *Engine) missed(wf protocol.WorkflowSpec, from time.Time) (time.Time, bool) {
	expr, ok := cutPrefixFold(strings.TrimSpace(wf.Trigger), "cron:")
	if !ok || wf.Paused {
		return time.Time{}, false
	}
	spec, err := cronwake.Parse(strings.TrimSpace(expr), "")
	if err != nil {
		return time.Time{}, false
	}
	if runs, err := e.store.ListWorkflowRuns(wf.ID, 1); err != nil {
		return time.Time{}, false
	} else if len(runs) == 1 {
		last := runs[0].StartedAt
		if fin := runs[0].FinishedAt; fin != nil {
			last = *fin
		}
		if last.After(from) {
			from = last
		}
	}
	return cronwake.Missed(spec, from, time.Now())
}

// makeUpStart starts one workflow that was missed; the next one follows at the next look at the clock.
func (e *Engine) makeUpStart() {
	for len(e.missedStarts) > 0 {
		next := e.missedStarts[0]
		e.missedStarts = e.missedStarts[1:]
		wf, ok, err := e.store.GetWorkflow(next.workflowID)
		if err != nil || !ok {
			continue
		}
		if _, still := e.missed(wf, next.from); still {
			e.cronStart(wf.ID, wf.Cwd)
			return
		}
	}
}

// ReloadCronTriggers synchronizes all workflows with trigger: "cron:<expr>" into the cron scheduler and refreshes the in-memory hook trigger index.
func (e *Engine) ReloadCronTriggers() {
	if e.store == nil || e.cron == nil {
		return
	}
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	e.mu.Lock()
	for wfID, entryID := range e.cronJobs {
		e.cron.Remove(entryID)
		delete(e.cronJobs, wfID)
	}
	e.mu.Unlock()

	list, err := e.store.ListWorkflows()
	if err != nil {
		return
	}
	hooks := make(map[string][]protocol.WorkflowSpec)
	for _, wf := range list {
		if wf.Paused {
			continue
		}
		trig := strings.TrimSpace(wf.Trigger)
		if name, ok := cutPrefixFold(trig, "hook:"); ok {
			if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
				hooks[key] = append(hooks[key], wf)
			}
			continue
		}
		if !strings.HasPrefix(strings.ToLower(trig), "cron:") {
			continue
		}
		expr := strings.TrimSpace(trig[5:])
		if expr == "" {
			continue
		}
		id := wf.ID
		cwd := wf.Cwd
		if spec, err := cronwake.Parse(expr, ""); err == nil {
			entryID := e.cron.Schedule(spec, cron.FuncJob(func() { e.cronStart(id, cwd) }))
			e.mu.Lock()
			e.cronJobs[id] = entryID
			e.mu.Unlock()
		}
	}
	e.mu.Lock()
	e.hookIndex = hooks
	e.hookIndexLoaded = true
	e.mu.Unlock()
}

// syncWorkflowTriggers replaces what starts wf. The caller holds saveMu since before it saved wf.
func (e *Engine) syncWorkflowTriggers(wf protocol.WorkflowSpec) {
	e.mu.Lock()
	if e.cron != nil {
		if oldID, ok := e.cronJobs[wf.ID]; ok {
			e.cron.Remove(oldID)
			delete(e.cronJobs, wf.ID)
		}
	}
	if e.hookIndexLoaded {
		e.removeHookIndexLocked(wf.ID)
	}
	e.mu.Unlock()
	if wf.Paused {
		return
	}

	trig := strings.TrimSpace(wf.Trigger)
	if name, ok := cutPrefixFold(trig, "hook:"); ok {
		if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
			e.mu.Lock()
			if e.hookIndexLoaded {
				if e.hookIndex == nil {
					e.hookIndex = make(map[string][]protocol.WorkflowSpec)
				}
				e.hookIndex[key] = append(e.hookIndex[key], wf)
			}
			e.mu.Unlock()
		}
		return
	}
	if e.cron != nil && strings.HasPrefix(strings.ToLower(trig), "cron:") {
		if expr := strings.TrimSpace(trig[5:]); expr != "" {
			id, cwd := wf.ID, wf.Cwd
			if spec, err := cronwake.Parse(expr, ""); err == nil {
				entryID := e.cron.Schedule(spec, cron.FuncJob(func() { e.cronStart(id, cwd) }))
				e.mu.Lock()
				e.cronJobs[id] = entryID
				e.mu.Unlock()
			}
		}
	}
}

func (e *Engine) removeHookIndexLocked(workflowID string) {
	for key, list := range e.hookIndex {
		filtered := list[:0]
		for _, wf := range list {
			if wf.ID != workflowID {
				filtered = append(filtered, wf)
			}
		}
		if len(filtered) == 0 {
			delete(e.hookIndex, key)
		} else {
			e.hookIndex[key] = filtered
		}
	}
}

// ParseYAML compiles a YAML document into a validated WorkflowSpec: either a linear `steps` list or a state machine with `initial` and `states` (a `steps` mapping is accepted as `states`, as in Paseo).
func ParseYAML(src string) (protocol.WorkflowSpec, error) {
	var wf protocol.WorkflowSpec
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return wf, fmt.Errorf("parse workflow yaml: %w", err)
	}
	if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		root := doc.Content[0]
		hasStates := false
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "states" {
				hasStates = true
			}
		}
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "steps" && root.Content[i+1].Kind == yaml.MappingNode && !hasStates {
				root.Content[i].Value = "states"
			}
		}
	}
	if err := doc.Decode(&wf); err != nil {
		return wf, fmt.Errorf("parse workflow yaml: %w", err)
	}
	if err := unknownField(src); err != nil {
		return wf, err
	}
	if err := normalizeSpec(&wf); err != nil {
		return wf, err
	}
	wf.YAMLSource = src
	return wf, nil
}

// normalizeSpec fills IDs, names, and step kinds and validates the workflow.
func normalizeSpec(wf *protocol.WorkflowSpec) error {
	if strings.TrimSpace(wf.Name) == "" && strings.TrimSpace(wf.ID) != "" {
		wf.Name = wf.ID
	}
	if strings.TrimSpace(wf.ID) == "" {
		wf.ID = "wf-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(wf.Name) == "" {
		wf.Name = wf.ID
	}
	if isMachine(*wf) {
		return normalizeMachine(wf)
	}
	if len(wf.Steps) == 0 {
		return errors.New("workflow must define at least one step")
	}
	return normalizeSteps(wf.Steps)
}

func (e *Engine) List() ([]protocol.WorkflowSpec, error) {
	return e.store.ListWorkflows()
}

func (e *Engine) Save(wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	if strings.TrimSpace(wf.YAMLSource) != "" && len(wf.Steps) == 0 && len(wf.States) == 0 {
		parsed, err := ParseYAML(wf.YAMLSource)
		if err != nil {
			return protocol.WorkflowSpec{}, err
		}
		if wf.ID != "" {
			parsed.ID = wf.ID
		}
		// The folder that the file names is the one its author meant. The one of the caller, such as the directory of a terminal, is for a file without.
		if parsed.Cwd, err = workflowDir(cmp.Or(parsed.Cwd, wf.Cwd)); err != nil {
			return protocol.WorkflowSpec{}, err
		}
		parsed.Paused = wf.Paused
		wf = parsed
	} else if err := normalizeSpec(&wf); err != nil {
		return protocol.WorkflowSpec{}, err
	}
	trig := strings.TrimSpace(wf.Trigger)
	if expr, ok := cutPrefixFold(trig, "cron:"); ok {
		if _, err := cronwake.Parse(strings.TrimSpace(expr), ""); err != nil {
			return protocol.WorkflowSpec{}, fmt.Errorf("invalid workflow trigger: %w", err)
		}
	}
	preset, _, isWebhook := protocol.ParseWorkflowWebhookTrigger(trig)
	if !isWebhook && strings.HasPrefix(strings.ToLower(trig), protocol.WorkflowWebhookTriggerPrefix) {
		return protocol.WorkflowSpec{}, fmt.Errorf("invalid webhook trigger %q (expected webhook:<%s>[:<event>,...])", trig, strings.Join(protocol.WebhookPresets, "|"))
	}
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	saved, err := e.store.SaveWorkflow(wf)
	if err != nil {
		return saved, err
	}
	e.syncWorkflowTriggers(saved)
	// A webhook trigger gets an inbound endpoint (its id and secret survive edits); any other trigger drops it.
	if isWebhook {
		_, err = e.store.EnsureWebhookEndpoint(protocol.WebhookTargetWorkflow, saved.ID, preset)
	} else {
		err = e.store.DeleteWebhookEndpoint(protocol.WebhookTargetWorkflow, saved.ID)
	}
	return saved, err
}

// Pause keeps the trigger of a workflow from starting it until it is saved without Paused.
func (e *Engine) Pause(id string) error {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	wf, ok, err := e.store.GetWorkflow(id)
	if err != nil || !ok || wf.Paused {
		return err
	}
	wf.Paused = true
	saved, err := e.store.SaveWorkflow(wf)
	if err != nil {
		return err
	}
	e.syncWorkflowTriggers(saved)
	return nil
}

// Delete deletes a workflow with its history. A run that goes on may finish; one that was queued never starts, which clients learn as its cancellation.
func (e *Engine) Delete(id string) error {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	// Under the lock that startNextQueued claims under, so no run both starts and counts as canceled.
	e.mu.Lock()
	runs, err := e.store.ListUnfinishedWorkflowRuns(id)
	if err == nil {
		err = e.store.DeleteWorkflow(id)
	}
	var queued []protocol.WorkflowRun
	for _, run := range runs {
		if _, claimed := e.active[run.ID]; run.Status == "queued" && !claimed {
			queued = append(queued, run)
		}
	}
	e.mu.Unlock()
	if err == nil {
		now := time.Now().UTC()
		for _, run := range queued {
			run.Status, run.FinishedAt = "canceled", &now
			e.notify(run)
		}
		e.mu.Lock()
		if e.cron != nil {
			if entryID, ok := e.cronJobs[id]; ok {
				e.cron.Remove(entryID)
				delete(e.cronJobs, id)
			}
		}
		if e.hookIndexLoaded {
			e.removeHookIndexLocked(id)
		}
		e.mu.Unlock()
		err = e.store.DeleteWebhookEndpoint(protocol.WebhookTargetWorkflow, id)
	}
	return err
}

func (e *Engine) ListRuns(workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	runs, err := e.store.ListWorkflowRuns(workflowID, limit)
	if err != nil || workflowID != "" {
		return runs, err
	}
	// A run that needs the user is in the list of all runs however many of other workflows came after it.
	open, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	unseen, err := e.store.ListUnseenWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	if len(open) == 0 && len(unseen) == 0 {
		return runs, nil
	}
	seen := make(map[string]struct{}, len(runs)+len(open)+len(unseen))
	for i := range runs {
		seen[runs[i].ID] = struct{}{}
	}
	added := false
	for _, list := range [2][]protocol.WorkflowRun{open, unseen} {
		for _, run := range list {
			if _, ok := seen[run.ID]; !ok {
				seen[run.ID] = struct{}{}
				runs = append(runs, run)
				added = true
			}
		}
	}
	if added {
		slices.SortStableFunc(runs, func(a, b protocol.WorkflowRun) int { return b.StartedAt.Compare(a.StartedAt) })
	}
	return runs, nil
}

// settleUnseen notes, once a run succeeded, that the earlier failures of its workflow need nobody any more.
func (e *Engine) settleUnseen(run protocol.WorkflowRun) {
	if run.Status != "completed" {
		return
	}
	if err := e.MarkSeen(run.WorkflowID); err != nil {
		log.Printf("workflow %s: mark its failures seen: %v", run.WorkflowID, err)
	}
}

// MarkSeen notes that the user has seen how the runs of the workflow ended.
func (e *Engine) MarkSeen(workflowID string) error {
	runs, err := e.store.ListUnseenWorkflowRuns(workflowID)
	if err != nil {
		return err
	}
	for _, run := range runs {
		run.Unseen = false
		if err := e.store.SaveWorkflowRun(run); err != nil {
			return err
		}
		e.notify(run)
	}
	return nil
}

// cronStart starts the run of a cron trigger. While an earlier run of the workflow is not over it starts none, unless the workflow says itself what happens to several runs about one subject: approvals that nobody gives at night would pile up. The history says what was skipped, and why a start failed.
func (e *Engine) cronStart(workflowID, cwd string) {
	wf, ok, err := e.store.GetWorkflow(workflowID)
	if err != nil || !ok || wf.Paused {
		return
	}
	if wf.Subject == nil {
		if open, err := e.store.ListUnfinishedWorkflowRuns(workflowID); err == nil && len(open) > 0 {
			e.skipCronStart(wf, open[0])
			return
		}
	}
	if _, err := e.RunTriggered(workflowID, cwd, nil); err != nil {
		now := time.Now().UTC()
		e.record(protocol.WorkflowRun{ID: "wfrun-" + uuid.NewString()[:8], WorkflowID: wf.ID, Name: wf.Name, Status: "failed", Cwd: cwd, Steps: []protocol.WorkflowStepRun{}, Error: err.Error(), StartedAt: now, FinishedAt: &now, Unseen: true})
	}
}

// skipCronStart notes in the history that a start was skipped because of open. The skips in a row are one entry, so that they do not push the run that waits out of the list.
func (e *Engine) skipCronStart(wf protocol.WorkflowSpec, open protocol.WorkflowRun) {
	now := time.Now().UTC()
	run := protocol.WorkflowRun{ID: "wfrun-" + uuid.NewString()[:8], WorkflowID: wf.ID, Name: wf.Name, Cwd: open.Cwd, Steps: []protocol.WorkflowStepRun{}, StartedAt: now}
	if last, err := e.store.ListWorkflowRuns(wf.ID, 1); err == nil && len(last) == 1 && last[0].Status == "skipped" {
		run = last[0]
	}
	run.Status, run.FinishedAt = "skipped", &now
	run.Skips++
	zone := cronwake.Zone()
	what := "still runs"
	if open.Status == "waiting_gate" {
		what = "still waits for an approval"
	}
	run.Error = fmt.Sprintf("Skipped, because the run of %s %s.", open.StartedAt.In(zone).Format("Jan 2 15:04"), what)
	if run.Skips > 1 {
		run.Error = fmt.Sprintf("Skipped %d times, last at %s, because the run of %s %s.", run.Skips, now.In(zone).Format("Jan 2 15:04"), open.StartedAt.In(zone).Format("Jan 2 15:04"), what)
	}
	e.record(run)
}

// record saves a run that was over at once.
func (e *Engine) record(run protocol.WorkflowRun) {
	if err := e.store.SaveWorkflowRun(run); err != nil {
		log.Printf("workflow %s: record %s run: %v", run.WorkflowID, run.Status, err)
		return
	}
	e.notify(run)
}

// Run starts asynchronous execution of a saved workflow and immediately returns the initial WorkflowRun.
func (e *Engine) Run(workflowID, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	return e.RunFor("", workflowID, cwd, vars)
}

// RunFor is Run for the automation that starts it, see protocol.LabelAutomation; empty for the user. It refuses vars that the workflow does not know.
func (e *Engine) RunFor(automation, workflowID, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	wf, err := e.workflow(workflowID)
	if err != nil {
		return protocol.WorkflowRun{}, err
	}
	if err := checkInputNames(wf, vars); err != nil {
		return protocol.WorkflowRun{}, err
	}
	return e.start(automation, wf, cwd, vars)
}

// RunTriggered is Run for a trigger of the workflow. Its vars describe the event, of which a workflow reads what it needs.
func (e *Engine) RunTriggered(workflowID, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	wf, err := e.workflow(workflowID)
	if err != nil {
		return protocol.WorkflowRun{}, err
	}
	return e.start(protocol.AutomationByWorkflow, wf, cwd, vars)
}

func (e *Engine) workflow(id string) (protocol.WorkflowSpec, error) {
	wf, ok, err := e.store.GetWorkflow(id)
	if err == nil && !ok {
		err = fmt.Errorf("workflow %q not found", id)
	}
	return wf, err
}

func (e *Engine) start(automation string, wf protocol.WorkflowSpec, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	if cwd == "" {
		cwd = wf.Cwd
	}
	mergedVars := make(map[string]string, len(wf.Variables)+len(vars))
	for k, v := range wf.Variables {
		mergedVars[k] = v
	}
	for k, v := range vars {
		mergedVars[k] = v
	}
	if err := resolveInputs(wf, mergedVars); err != nil {
		return protocol.WorkflowRun{}, err
	}
	if isMachine(wf) {
		return e.startMachineRun(wf, cwd, mergedVars, automation)
	}

	steps := make([]protocol.WorkflowStepRun, len(wf.Steps))
	for i, st := range wf.Steps {
		steps[i] = protocol.WorkflowStepRun{
			StepID: st.ID,
			Name:   st.Name,
			Kind:   st.Kind,
			Status: "pending",
		}
	}
	run := protocol.WorkflowRun{
		ID:         "wfrun-" + uuid.NewString()[:8],
		WorkflowID: wf.ID,
		Name:       wf.Name,
		Status:     "running",
		Cwd:        cwd,
		Variables:  mergedVars,
		Steps:      steps,
		Automation: automation,
		StartedAt:  time.Now().UTC(),
	}
	if err := e.store.SaveWorkflowRun(run); err != nil {
		return protocol.WorkflowRun{}, err
	}
	if e.onUpdate != nil {
		e.onUpdate(run)
	}

	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.active[run.ID] = cancel
	e.mu.Unlock()

	go e.executeRun(ctx, wf, run)
	return run, nil
}

func (e *Engine) Cancel(runID string) error {
	e.mu.Lock()
	cancel, ok := e.active[runID]
	if ok {
		e.mu.Unlock()
		cancel()
		return nil
	}
	// A queued run is not executing yet; cancel it in place. This holds the lock startNextQueued claims under, so the run cannot start between the status check and the save.
	run, found, err := e.store.GetWorkflowRun(runID)
	if err != nil || !found || run.Status != "queued" {
		e.mu.Unlock()
		return fmt.Errorf("workflow run %q is not active", runID)
	}
	now := time.Now().UTC()
	run.Status = "canceled"
	run.FinishedAt = &now
	err = e.store.SaveWorkflowRun(run)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	e.notify(run)
	return nil
}

// ResolveGate resolves a waiting human-approval gate step on a running workflow.
func (e *Engine) ResolveGate(runID, choice string) error {
	return e.ResolveGateWithNote(runID, choice, "", "")
}

// ResolveGateWithNote resolves a pending gate with a choice plus an optional note and actor. A gate accepts only its declared choices, by ID, or case-insensitively by ID or label.
func (e *Engine) ResolveGateWithNote(runID, choice, note, actor string) error {
	e.mu.Lock()
	pg, ok := e.gates[runID]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("workflow run %q has no pending gate", runID)
	}
	choice = strings.TrimSpace(choice)
	id, valid := matchGateChoice(pg.choices, choice)
	if !valid {
		ids := make([]string, len(pg.choices))
		for i, c := range pg.choices {
			ids[i] = c.ID
		}
		return fmt.Errorf("choice %q is not one of %s", choice, strings.Join(ids, ", "))
	}
	choice = id
	select {
	case pg.ch <- gateResolution{choice: choice, note: strings.TrimSpace(note), actor: strings.TrimSpace(actor)}:
		return nil
	default:
		return fmt.Errorf("workflow run %q gate already resolved", runID)
	}
}

// WaitingSession returns the session whose turn run waits for, when that is all it does: the run then goes on after a daemon restart if the turn does. A session inside a condition or parallel step does not count, since such a step starts over.
func WaitingSession(run protocol.WorkflowRun) string {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		st := run.Steps[i]
		if st.Status == "running" && sessionStep(st.Kind) && st.FinishedAt == nil {
			return st.SessionID
		}
	}
	return ""
}

// SetRestartHold switches the restart hold: while it holds, a run stops before its next step (see Parked) instead of starting work the restart would cut short. Steps already running are not touched.
func (e *Engine) SetRestartHold(hold bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case hold && e.holdOver == nil:
		e.holdOver = make(chan struct{})
		e.holdActive.Store(true)
	case !hold && e.holdOver != nil:
		close(e.holdOver)
		e.holdOver = nil
		e.holdActive.Store(false)
	}
}

// OnParked sets the callback that hears each run the restart hold stops, once Parked reports it.
func (e *Engine) OnParked(fn func()) {
	e.mu.Lock()
	e.onParked = fn
	e.mu.Unlock()
}

// Parked reports whether the run waits for the end of the restart hold before its next step.
func (e *Engine) Parked(runID string) bool {
	if e.parkedCount.Load() == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.parked[runID]
}

// waitRestartHold parks the run while a restart hold is in effect; it returns false when ctx ends first.
func (e *Engine) waitRestartHold(ctx context.Context, runID string) bool {
	if !e.holdActive.Load() && e.parkedCount.Load() == 0 {
		return ctx.Err() == nil
	}
	for {
		e.mu.Lock()
		over := e.holdOver
		if over == nil {
			if _, ok := e.parked[runID]; ok {
				delete(e.parked, runID)
				e.parkedCount.Store(int32(len(e.parked)))
			}
			e.mu.Unlock()
			return ctx.Err() == nil
		}
		parked := e.parked[runID]
		if !parked {
			e.parked[runID] = true
			e.parkedCount.Store(int32(len(e.parked)))
		}
		onParked := e.onParked
		e.mu.Unlock()
		if !parked && onParked != nil {
			onParked()
		}
		select {
		case <-over:
		case <-ctx.Done():
			e.mu.Lock()
			if _, ok := e.parked[runID]; ok {
				delete(e.parked, runID)
				e.parkedCount.Store(int32(len(e.parked)))
			}
			e.mu.Unlock()
			return false
		}
	}
}

// automationKey is the context key of the automation that a run of steps works for.
type automationKey struct{}

// waitDayBudget holds a run that nobody started by hand before a step that starts a session, while the budget of the day for automations is used up. It returns false when ctx ends first.
func (e *Engine) waitDayBudget(ctx context.Context, run protocol.WorkflowRun, step protocol.WorkflowStep) bool {
	if run.Automation == "" || !startsSession(step) || e.sessions.AutomationsStoppedUntil().IsZero() {
		return ctx.Err() == nil
	}
	e.mu.Lock()
	e.parked[run.ID] = true
	e.parkedCount.Store(int32(len(e.parked)))
	onParked := e.onParked
	e.mu.Unlock()
	if onParked != nil {
		// A restart cuts nothing short here.
		onParked()
	}
	err := e.sessions.AwaitAutomations(ctx, nil)
	e.mu.Lock()
	delete(e.parked, run.ID)
	e.parkedCount.Store(int32(len(e.parked)))
	e.mu.Unlock()
	return err == nil
}

// SetProjectBot installs the daemon’s team resolver. Resolve for every run, never cache a bot's permissions in a workflow.
func (e *Engine) SetProjectBot(resolve func(string, string) (protocol.SessionConfig, error)) {
	e.mu.Lock()
	e.projectBot = resolve
	e.mu.Unlock()
}

func (e *Engine) botSession(step protocol.WorkflowStep, cwd string) (protocol.SessionConfig, error) {
	e.mu.Lock()
	resolve := e.projectBot
	e.mu.Unlock()
	if resolve == nil || step.BotID == "" || step.WorkspaceID == "" || strings.TrimSpace(step.Prompt) == "" {
		return protocol.SessionConfig{}, errors.New("bot step requires a bot, workspace and prompt")
	}
	ws, ok, err := e.store.GetWorkspace(step.WorkspaceID)
	if err != nil {
		return protocol.SessionConfig{}, err
	}
	if !ok || ws.Archived || ws.ProjectID == "" || ws.Cwd != cwd || cwd == "" {
		return protocol.SessionConfig{}, errors.New("bot step must run in its project workspace")
	}
	return resolve(step.BotID, ws.ProjectID)
}

func sessionStep(kind string) bool { return kind == "session" || kind == "bot" }

// startsSession reports whether a step, or one inside it, starts a session.
func startsSession(step protocol.WorkflowStep) bool {
	return sessionStep(step.Kind) || slices.ContainsFunc(slices.Concat(step.Then, step.Else, step.Branches), startsSession)
}

// RecoverStepRuns takes up the linear runs the previous daemon left running: a run waiting for a session that goes on (see session.Manager.GoesOn) waits on, a run between two steps continues with the next one, and any other fails, since repeating a step that was cut short may not be safe. The owner calls it once, together with RecoverMachineRuns.
func (e *Engine) RecoverStepRuns() {
	if e.store == nil {
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		e.tellUnreadRuns(err)
		return
	}
	for _, run := range runs {
		if run.CurrentState != "" || run.Status != "running" || run.StartedAt.After(e.startedAt) {
			continue
		}
		e.mu.Lock()
		_, already := e.active[run.ID]
		e.mu.Unlock()
		if already {
			continue
		}
		wf, ok, err := e.store.GetWorkflow(run.WorkflowID)
		if idx, resumable := e.resumableStep(run); err == nil && ok && resumable && sameSteps(wf, run) {
			ctx, cancel := context.WithCancel(context.Background())
			e.mu.Lock()
			e.active[run.ID] = cancel
			e.mu.Unlock()
			if e.onUpdate != nil {
				e.onUpdate(run)
			}
			go e.executeRunFrom(ctx, wf, run, idx)
			continue
		}
		e.failRun(run, errRunInterrupted)
	}
}

var (
	errRunInterrupted  = errors.New("the daemon stopped before the workflow run finished")
	errWorkflowChanged = errors.New("the steps of the workflow changed while the run waited, so it cannot go on after the daemon restarted")
)

// failRun ends a linear run of the previous daemon that this one cannot continue.
func (e *Engine) failRun(run protocol.WorkflowRun, reason error) {
	now := time.Now().UTC()
	for i := range run.Steps {
		if st := &run.Steps[i]; st.Status == "running" || st.Status == "waiting" {
			st.Status, st.Error, st.FinishedAt = "failed", reason.Error(), &now
		}
	}
	run.Status, run.Error, run.FinishedAt, run.PendingGate, run.Unseen = "failed", reason.Error(), &now, nil, true
	_ = e.store.SaveWorkflowRun(run)
	e.notify(run)
}

// resumableStep returns the step a linear run left running continues with.
func (e *Engine) resumableStep(run protocol.WorkflowRun) (int, bool) {
	for i, st := range run.Steps {
		switch {
		case st.Status == "running" && sessionStep(st.Kind) && st.SessionID != "":
			return i, e.sessions.GoesOn(st.SessionID)
		case st.Status == "pending":
			// Every step before it is settled and it has not started.
			return i, true
		case st.Status == "running", st.Status == "failed":
			return 0, false
		}
	}
	return 0, false
}

// sameSteps reports whether wf still has the steps run was started with.
func sameSteps(wf protocol.WorkflowSpec, run protocol.WorkflowRun) bool {
	return slices.EqualFunc(wf.Steps, run.Steps, func(a protocol.WorkflowStep, b protocol.WorkflowStepRun) bool {
		return a.ID == b.StepID && a.Kind == b.Kind
	})
}

func (e *Engine) executeRun(ctx context.Context, wf protocol.WorkflowSpec, run protocol.WorkflowRun) {
	e.executeRunFrom(ctx, wf, run, 0)
}

func (e *Engine) executeRunFrom(ctx context.Context, wf protocol.WorkflowSpec, run protocol.WorkflowRun, startIdx int) {
	// The caller of Run still reads the run it got.
	run.Steps = slices.Clone(run.Steps)
	defer func() {
		e.mu.Lock()
		delete(e.active, run.ID)
		delete(e.gates, run.ID)
		e.mu.Unlock()
	}()

	ctx = context.WithValue(ctx, automationKey{}, run.Automation)
	outputs := make(map[string]string)
	exitCodes := make(map[string]int)
	// Hydrate completed predecessor step outputs for checkpoint resumption.
	for i := 0; i < startIdx && i < len(run.Steps); i++ {
		outputs[run.Steps[i].StepID] = run.Steps[i].Output
		exitCodes[run.Steps[i].StepID] = run.Steps[i].ExitCode
	}

	persist := func() {
		_ = e.store.SaveWorkflowRun(run)
		if e.onUpdate != nil {
			e.onUpdate(run)
		}
	}

	var runErr error
	for i := startIdx; i < len(wf.Steps); i++ {
		step := wf.Steps[i]
		// A session the previous daemon started for this step goes on.
		sessionID := run.Steps[i].SessionID
		if sessionID == "" && !(e.waitDayBudget(ctx, run, step) && e.waitRestartHold(ctx, run.ID)) && e.closing.Load() {
			// The next daemon continues with this step.
			return
		}
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		if step.Kind == "gate" {
			stepRes, err := e.runGateStep(ctx, &run, i, step, outputs, exitCodes, persist)
			if err != nil && errors.Is(err, context.Canceled) && e.closing.Load() {
				// Graceful daemon shutdown: keep waiting_gate persisted for recovery on next boot.
				return
			}
			run.Steps[i] = stepRes
			run.PendingGate = nil
			run.Status = "running"
			outputs[step.ID] = stepRes.Output
			exitCodes[step.ID] = stepRes.ExitCode
			persist()
			if err != nil {
				runErr = err
				break
			}
			continue
		}
		if sessionID == "" {
			run.Steps[i].Status, run.Steps[i].StartedAt = "running", time.Now().UTC()
			persist()
		}
		stepRes, err := e.runStep(ctx, run.Cwd, step, run.Variables, outputs, exitCodes, run.Steps[i].StartedAt, sessionID, func(id string) {
			run.Steps[i].SessionID = id
			persist()
		})
		if ctx.Err() != nil && e.closing.Load() && (err != nil || run.Steps[i].SessionID != "") {
			// The next daemon settles the step: a session's turn may outlive this one, and any other step was cut short.
			return
		}
		stepRes.StartedAt = run.Steps[i].StartedAt
		run.Steps[i] = stepRes
		outputs[step.ID] = stepRes.Output
		exitCodes[step.ID] = stepRes.ExitCode
		persist()
		if err != nil {
			runErr = err
			break
		}
	}

	now := time.Now().UTC()
	run.FinishedAt = &now
	run.PendingGate = nil
	switch {
	case errors.Is(runErr, context.Canceled):
		run.Status = "canceled"
	case runErr != nil:
		run.Status = "failed"
		run.Error = runErr.Error()
		run.Unseen = true
	default:
		run.Status = "completed"
	}
	persist()
	e.settleUnseen(run)
}

func (e *Engine) runGateStep(
	ctx context.Context,
	run *protocol.WorkflowRun,
	stepIdx int,
	step protocol.WorkflowStep,
	outputs map[string]string,
	exitCodes map[string]int,
	persist func(),
) (protocol.WorkflowStepRun, error) {
	options := step.Choices
	if len(options) == 0 {
		options = protocol.GateChoices{{ID: "Approve", Label: "Approve"}, {ID: "Reject", Label: "Reject"}}
	}
	choices := make([]string, len(options))
	for i, c := range options {
		choices[i] = c.ID
	}
	prompt := interpolate(cmp.Or(step.Title, step.Prompt), run.Variables, outputs, exitCodes)
	if prompt == "" {
		prompt = "Approve step: " + step.Name
	}
	sr := protocol.WorkflowStepRun{
		StepID:    step.ID,
		Name:      step.Name,
		Kind:      "gate",
		Status:    "waiting",
		StartedAt: time.Now().UTC(),
	}
	if before := run.Steps[stepIdx]; before.Status == "waiting" {
		// The previous daemon opened the gate already.
		sr.StartedAt = before.StartedAt
	}
	run.Steps[stepIdx] = sr
	run.Status = "waiting_gate"
	run.PendingGate = &protocol.WorkflowGateState{
		StepID:      step.ID,
		Prompt:      prompt,
		Choices:     choices,
		Options:     options,
		Summary:     interpolate(step.Summary, run.Variables, outputs, exitCodes),
		Recommended: step.Recommended,
	}

	pg := &pendingGate{ch: make(chan gateResolution, 1), choices: options}
	e.mu.Lock()
	e.gates[run.ID] = pg
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.gates, run.ID)
		e.mu.Unlock()
	}()
	persist()

	stepCtx := ctx
	var cancel context.CancelFunc
	if step.TimeoutS > 0 {
		stepCtx, cancel = context.WithDeadline(ctx, sr.StartedAt.Add(time.Duration(step.TimeoutS)*time.Second))
		defer cancel()
	}

	select {
	case res := <-pg.ch:
		choice := res.choice
		now := time.Now().UTC()
		sr.FinishedAt = &now
		sr.Output = choice
		if slices.ContainsFunc(options, func(c protocol.WorkflowGateChoice) bool { return c.ID == choice && (endsRun(c.ID) || endsRun(c.Label)) }) {
			sr.Status = "failed"
			sr.Error = "rejected at gate: " + choice
			sr.ExitCode = 1
			return sr, errors.New(sr.Error)
		}
		sr.Status = "completed"
		sr.ExitCode = 0
		return sr, nil
	case <-stepCtx.Done():
		now := time.Now().UTC()
		sr.FinishedAt = &now
		err := timedOut(stepCtx.Err())
		sr.Status = "failed"
		sr.Error = err.Error()
		sr.ExitCode = 1
		return sr, err
	}
}

// runStep runs one step, whose time limit counts from startedAt. sessionID is the session that already works on a session step; started hears the session a step creates, and is nil for a step inside another one.
func (e *Engine) runStep(
	ctx context.Context,
	defaultCwd string,
	step protocol.WorkflowStep,
	vars map[string]string,
	outputs map[string]string,
	exitCodes map[string]int,
	startedAt time.Time,
	sessionID string,
	started func(sessionID string),
) (protocol.WorkflowStepRun, error) {
	sr := protocol.WorkflowStepRun{
		StepID:    step.ID,
		Name:      step.Name,
		Kind:      step.Kind,
		Status:    "running",
		StartedAt: startedAt,
	}
	cwd := inDir(defaultCwd, step.Cwd)
	if sessionID != "" {
		// The time limit stops a turn, so it waits for the one that a restart holds up.
		_ = e.sessions.WaitForRestart(ctx, sessionID)
	}
	stepCtx := ctx
	var cancel context.CancelFunc
	// The time of a delay is how long it waits, not a limit on it.
	if step.TimeoutS > 0 && step.Kind != "delay" {
		stepCtx, cancel = context.WithDeadline(ctx, startedAt.Add(time.Duration(step.TimeoutS)*time.Second))
		defer cancel()
	}

	finish := func(status string, err error) (protocol.WorkflowStepRun, error) {
		now := time.Now().UTC()
		sr.FinishedAt = &now
		sr.Status = status
		if err != nil {
			sr.Error = err.Error()
		}
		return sr, err
	}

	switch step.Kind {
	case "shell":
		cmdStr, env, err := renderShell(step.Command, &evalContext{vars: vars, outputs: outputs, exitCodes: exitCodes})
		if err != nil {
			sr.ExitCode = 1
			return finish("failed", err)
		}
		for k, v := range step.Env {
			env = append(env, k+"="+interpolate(v, vars, outputs, exitCodes))
		}
		out, err := runShell(stepCtx, shellCommand(stepCtx, cmdStr, cwd, env))
		sr.Output = out
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				sr.ExitCode = ee.ExitCode()
			} else {
				sr.ExitCode = 1
			}
			if stepCtx.Err() != nil {
				err = timedOut(stepCtx.Err())
			}
			return finish("failed", err)
		}
		sr.ExitCode = 0
		return finish("completed", nil)

	case "session", "bot":
		if sessionID == "" {
			prompt := interpolate(step.Prompt, vars, outputs, exitCodes)
			cfg := protocol.SessionConfig{Provider: step.Provider, Model: step.Model, Mode: step.Mode}
			workspaceID := ""
			if step.Kind == "bot" {
				resolved, err := e.botSession(step, cwd)
				if err != nil {
					return finish("failed", err)
				}
				cfg = resolved
				workspaceID = step.WorkspaceID
			} else {
				cfg.Provider, cfg.Model = e.agentFor(step, cwd)
			}
			automation, _ := ctx.Value(automationKey{}).(string)
			cfg.Title = "Workflow · " + step.Name
			if cfg.Labels == nil {
				cfg.Labels = make(map[string]string)
			}
			cfg.Labels[LabelWorkflowState] = step.ID
			cfg.Labels[protocol.LabelAutomation] = automation
			ag, err := e.sessions.Create(protocol.CreateSessionRequest{Cwd: cwd, WorkspaceID: workspaceID, Config: cfg, Prompt: prompt})
			if err != nil {
				return finish("failed", err)
			}
			sessionID = ag.ID
			if started != nil {
				started(sessionID)
			}
		}
		sr.SessionID = sessionID
		res, err := e.sessions.WaitForWork(stepCtx, sessionID)
		if err != nil {
			return finish("failed", err)
		}
		if res.TimedOut {
			if !e.closing.Load() {
				e.sessions.StopWork(sessionID)
			}
			return finish("failed", timedOut(stepCtx.Err()))
		}
		sr.Output = strings.TrimSpace(res.LastMessage)
		if res.Session.Status == protocol.SessionStatusError {
			return finish("failed", errors.New(res.Session.LastError))
		}
		if res.Canceled {
			return finish("failed", errSessionStopped)
		}
		return finish("completed", nil)

	case "condition":
		cond := interpolate(step.Condition, vars, outputs, exitCodes)
		branch := step.Else
		if evalSimpleCondition(cond) {
			branch = step.Then
		}
		if len(branch) == 0 {
			return finish("skipped", nil)
		}
		var lastOut string
		for _, sub := range branch {
			subRes, err := e.runStep(stepCtx, cwd, sub, vars, outputs, exitCodes, time.Now().UTC(), "", nil)
			outputs[sub.ID] = subRes.Output
			exitCodes[sub.ID] = subRes.ExitCode
			lastOut = subRes.Output
			if err != nil {
				sr.Output = lastOut
				return finish("failed", err)
			}
		}
		sr.Output = lastOut
		return finish("completed", nil)

	case "parallel":
		type branch struct {
			outputs   map[string]string
			exitCodes map[string]int
			err       error
		}
		// Every branch reads the results from before this step and adds its own to its copy.
		branches := make([]branch, len(step.Branches))
		var wg sync.WaitGroup
		for i, sub := range step.Branches {
			b := &branches[i]
			b.outputs, b.exitCodes = maps.Clone(outputs), maps.Clone(exitCodes)
			wg.Go(func() {
				res, err := e.runStep(stepCtx, cwd, sub, vars, b.outputs, b.exitCodes, time.Now().UTC(), "", nil)
				b.outputs[sub.ID], b.exitCodes[sub.ID], b.err = res.Output, res.ExitCode, err
			})
		}
		wg.Wait()
		var firstErr error
		var parts []string
		for i, b := range branches {
			maps.Copy(outputs, b.outputs)
			maps.Copy(exitCodes, b.exitCodes)
			id := step.Branches[i].ID
			if out := b.outputs[id]; out != "" {
				parts = append(parts, id+": "+out)
			}
			if firstErr == nil {
				firstErr = b.err
			}
		}
		sr.Output = strings.Join(parts, "\n")
		if firstErr != nil {
			return finish("failed", firstErr)
		}
		return finish("completed", nil)

	case "delay":
		wait := delayOf(step)
		if err := e.waitUntil(stepCtx, time.Now().Add(wait)); err != nil {
			return finish("failed", err)
		}
		sr.Output = fmt.Sprintf("waited %ds", int(wait.Seconds()))
		return finish("completed", nil)

	default:
		return finish("failed", fmt.Errorf("unsupported workflow step kind %q", step.Kind))
	}
}

// shellCommand prepares a shell step in its own process group, so that the end of ctx stops everything the command started. env comes on top of the daemon's own.
func shellCommand(ctx context.Context, command, cwd string, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = cwd
	cmd.Env = append(childenv.Environ(), env...)
	procgroup.KillOnCancel(cmd)
	// A process the command left running may hold its output open.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// runShell runs a command of shellCommand and returns its output. A process it left in the background does not make it fail.
func runShell(ctx context.Context, cmd *exec.Cmd) (string, error) {
	out := worktree.Accumulator{Limit: stepOutputLimit}
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		err = nil
	}
	return strings.TrimSpace(out.String()), err
}

// interpolate renders a linear workflow template against its variables and earlier step results.
func interpolate(s string, vars, outputs map[string]string, exitCodes map[string]int) string {
	return renderTemplate(s, &evalContext{vars: vars, outputs: outputs, exitCodes: exitCodes})
}

func evalSimpleCondition(expr string) bool {
	e := strings.TrimSpace(expr)
	if e == "" || strings.EqualFold(e, "false") || e == "0" {
		return false
	}
	if strings.Contains(e, "==") {
		p := strings.SplitN(e, "==", 2)
		return strings.TrimSpace(p[0]) == strings.TrimSpace(p[1])
	}
	if strings.Contains(e, "!=") {
		p := strings.SplitN(e, "!=", 2)
		return strings.TrimSpace(p[0]) != strings.TrimSpace(p[1])
	}
	for _, op := range []string{">=", "<=", ">", "<"} {
		l, r, ok := strings.Cut(e, op)
		if !ok {
			continue
		}
		a, errA := strconv.ParseFloat(strings.TrimSpace(l), 64)
		b, errB := strconv.ParseFloat(strings.TrimSpace(r), 64)
		if errA != nil || errB != nil {
			// Text with such a sign in it, such as the output of a step.
			break
		}
		switch op {
		case ">=":
			return a >= b
		case "<=":
			return a <= b
		case ">":
			return a > b
		default:
			return a < b
		}
	}
	return true
}
