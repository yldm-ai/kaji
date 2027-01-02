//go:build !js

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var taskRecordEqualFast = reflect.TypeOf(protocol.TaskRecord{}).NumField() == 32 &&
	reflect.TypeOf(protocol.TaskDispatcher{}).NumField() == 3 &&
	reflect.TypeOf(protocol.TaskProgress{}).NumField() == 3 &&
	reflect.TypeOf(protocol.TaskNeed{}).NumField() == 4 &&
	reflect.TypeOf(protocol.TaskPullRequest{}).NumField() == 8 &&
	reflect.TypeOf(protocol.TaskRollout{}).NumField() == 2 &&
	reflect.TypeOf(protocol.TaskAcceptance{}).NumField() == 5 &&
	reflect.TypeOf(protocol.TaskEvent{}).NumField() == 4

const (
	// taskEventDelay gathers the events of one change, such as a failed turn and the state after it, into one write.
	taskEventDelay = 200 * time.Millisecond
	// taskDetailDelay gathers what changes all the time while a session works, such as its phase.
	taskDetailDelay = 3 * time.Second
	// taskRolloutInterval is how often merged pull requests that this build did not carry yet are looked at again, besides the start of the daemon and each merge.
	taskRolloutInterval = 30 * time.Minute
)

// taskLedger keeps the records of the tasks of this daemon's sessions, and copies those of its connected hosts (task_ledger_sync.go). The events of eventHooks write into it, and the session they are about supplies the rest. Its queue takes changes under any lock of the daemon; a goroutine of its own writes them.
//
// Note: why each daemon records its own tasks, see .agents/notes/implemented/architecture/2026-12-26-task-ledger.md.
type taskLedger struct {
	d        *Daemon
	serverID string
	started  time.Time
	stopped  context.Context
	stop     context.CancelFunc

	// mu serializes the changes of this daemon's own records.
	mu sync.Mutex
	// rolloutMu lets one search for carried merges run at a time.
	rolloutMu sync.Mutex
	// lostMu keeps ending the tasks of a lost host apart from its return (task_ledger_lost.go). It comes before mu and syncMu.
	lostMu sync.Mutex

	// createMu keeps two tasks from being written under one key. It comes before mu.
	createMu sync.Mutex

	// flushMu has close wait for a flush that is under way.
	flushMu sync.Mutex
	queueMu sync.Mutex
	queue   map[string]*taskChange
	timer   *time.Timer
	due     time.Time
	closed  bool

	syncMu   sync.Mutex
	watchers map[*wsClient]struct{}
	// boardWatchers are the clients that show the task board (task_board.go).
	boardWatchers map[*wsClient]struct{}
	hosts         map[string]*taskLedgerHost // by connected host ID

	links taskLinks
}

// taskChange is what the queue holds for one session.
type taskChange struct {
	events []protocol.HookEvent
	todos  []protocol.TodoItem
	by     *protocol.TaskDispatcher
}

func newTaskLedger(d *Daemon) *taskLedger {
	l := &taskLedger{
		d: d, serverID: d.cfgMgr.ServerID(), started: time.Now(),
		queue: map[string]*taskChange{}, watchers: map[*wsClient]struct{}{}, boardWatchers: map[*wsClient]struct{}{}, hosts: map[string]*taskLedgerHost{},
	}
	l.stopped, l.stop = context.WithCancel(context.Background())
	return l
}

// start takes up what changed while the daemon was off, records the sessions that are older than the ledger, and looks for merges that this build carries.
func (l *taskLedger) start() {
	// Read before placement takes the work up again.
	waiting := l.d.placements.taskIDs()
	go func() {
		l.reconcile(waiting)
		l.settleLost(time.Now())
		t := time.NewTicker(taskRolloutInterval)
		defer t.Stop()
		for {
			l.findRollouts()
			select {
			case <-l.stopped.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() {
		t := time.NewTicker(taskLostInterval)
		defer t.Stop()
		for {
			select {
			case <-l.stopped.Done():
				return
			case <-t.C:
				l.settleLost(time.Now())
			}
		}
	}()
	l.loadLinks()
	go l.followLinks()
}

// close writes what is queued. The store has to be open still.
func (l *taskLedger) close() {
	l.stop()
	l.queueMu.Lock()
	l.closed = true
	if l.timer != nil {
		l.timer.Stop()
	}
	l.queueMu.Unlock()
	l.flush()
	l.closeSync()
}

// change queues a change of a session's record; fn may be nil when only the session has to be read again.
func (l *taskLedger) change(sessionID string, delay time.Duration, fn func(*taskChange)) {
	if l == nil || sessionID == "" {
		return
	}
	l.queueMu.Lock()
	defer l.queueMu.Unlock()
	if l.closed {
		return
	}
	c := l.queue[sessionID]
	if c == nil {
		c = &taskChange{}
		l.queue[sessionID] = c
	}
	if fn != nil {
		fn(c)
	}
	due := time.Now().Add(delay)
	switch {
	case l.timer == nil:
		l.timer, l.due = time.AfterFunc(delay, l.flush), due
	case due.Before(l.due):
		l.timer.Reset(delay)
		l.due = due
	}
}

// event takes an event of eventHooks.
func (l *taskLedger) event(ev protocol.HookEvent) {
	if ev.Session != nil {
		l.change(ev.Session.ID, taskEventDelay, func(c *taskChange) { c.events = append(c.events, ev) })
	}
}

// touch has the record of a session follow a detail of it.
func (l *taskLedger) touch(sessionID string) { l.change(sessionID, taskDetailDelay, nil) }

func (l *taskLedger) streamed(ev protocol.SessionStreamEvent) {
	if ev.Type == protocol.StreamTimeline && ev.Row != nil && ev.Row.Item.Type == protocol.TimelineTodo {
		todos := ev.Row.Item.Todos
		l.change(ev.SessionID, taskDetailDelay, func(c *taskChange) { c.todos = todos })
	}
}

// createdBy notes who created a session, which the session itself does not say.
func (l *taskLedger) createdBy(sessionID string, by protocol.TaskDispatcher) {
	l.change(sessionID, taskEventDelay, func(c *taskChange) { c.by = &by })
}

// flush writes the queued changes.
func (l *taskLedger) flush() {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.queueMu.Lock()
	queue := l.queue
	l.queue, l.timer = map[string]*taskChange{}, nil
	l.queueMu.Unlock()
	merged := false
	for sessionID, c := range queue {
		l.record(sessionID, *c, false)
		merged = merged || slices.ContainsFunc(c.events, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookPRMerged })
	}
	if merged && l.stopped.Err() == nil {
		go l.findRollouts()
	}
}

// reconcile compares the records with the sessions as they are after a start. waiting are the tasks that still look for a host.
func (l *taskLedger) reconcile(waiting map[string]bool) {
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		l.d.logger().Error("task ledger: read records", "error", err)
		return
	}
	known := make(map[string]protocol.TaskRecord, len(records))
	for _, r := range records {
		if r.LeaveDoing(time.Now().UTC()) {
			moved, err := l.update(r.ID, func(r *protocol.TaskRecord, now time.Time) error { r.LeaveDoing(now); return nil })
			if err != nil {
				l.d.logger().Warn("task ledger: move an ended task into review", "task", r.ID, "error", err)
			} else {
				r = moved
			}
		}
		known[r.SessionID] = r
	}
	for _, snap := range l.d.sessions.List("", true) {
		if l.stopped.Err() != nil {
			return
		}
		r, ok := known[snap.ID]
		delete(known, snap.ID)
		if !ok || !snap.Archived || r.Status != protocol.TaskArchived {
			l.record(snap.ID, taskChange{}, !ok && snap.CreatedAt.Before(l.started))
		}
	}
	// Those that got their session shortly before the daemon stopped have it by now.
	for _, r := range records {
		if r.Status == protocol.TaskQueued && r.SessionID == "" && !waiting[r.ID] && r.UpdatedAt.Before(l.started) {
			l.settle(r.ID, protocol.CreateWorkspaceResponse{}, errors.New("the daemon stopped before the task had a session"))
		}
	}
	// What is left had its session deleted, or runs on another host.
	for id, r := range known {
		if id != "" && r.ContinuedOn == "" && r.Status != protocol.TaskArchived {
			l.record(id, taskChange{events: []protocol.HookEvent{{Type: protocol.HookSessionState, State: protocol.HookStateArchived, Time: time.Now().UTC()}}}, false)
		}
	}
}

// record brings the record of a session up to date. A session without a message is no task yet, unless it was dispatched as one.
func (l *taskLedger) record(sessionID string, c taskChange, backfill bool) {
	// These take locks under which the queue is written, so they come before mu, which the queue does not need.
	key := l.d.control.taskKeyOf(l.serverID, sessionID)
	state := l.d.eventHooks.stateOf(sessionID)
	snap, live := l.d.sessions.Get(sessionID)

	l.mu.Lock()
	defer l.mu.Unlock()
	r, known, err := l.d.store.TaskRecordOfSession(l.serverID, sessionID)
	if err != nil {
		l.d.logger().Warn("task ledger: read record", "session", sessionID, "error", err)
		return
	}
	switch {
	case !known && (!live || !isTask(snap, key)):
		return
	case !known:
		if r, err = l.recordFor(snap); err != nil {
			// A new one would take its place.
			l.d.logger().Warn("task ledger: read record", "session", sessionID, "error", err)
			return
		}
	}
	var (
		beforeRec  protocol.TaskRecord
		beforeJSON []byte
	)
	if known {
		if taskRecordEqualFast {
			beforeRec = r
			if len(r.PullRequests) > 0 {
				beforeRec.PullRequests = slices.Clone(r.PullRequests)
			}
		} else {
			beforeJSON, _ = json.Marshal(r)
		}
	}
	now := time.Now().UTC()
	if backfill {
		now = snap.UpdatedAt.UTC()
		r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventBackfilled})
	}
	if live {
		l.describe(&r, snap, key, c, now, backfill)
	}
	for _, ev := range c.events {
		l.apply(&r, ev)
	}
	if live {
		l.follow(&r, snap, cmp.Or(state, protocol.SessionHookState(snap)), now)
	}
	// A task enters the board with its first record. One from before there was a board does while it has not ended: what ended long ago would only bury the rest.
	if boardable(&r) && (!known && !backfill || !protocol.TaskStatusEnded(r.Status)) {
		r.PutOnBoard(now)
	}
	r.FollowMerge(now)
	if known {
		if taskRecordEqualFast {
			if taskRecordEqual(&beforeRec, &r) {
				return
			}
		} else if afterJSON, _ := json.Marshal(r); bytes.Equal(beforeJSON, afterJSON) {
			return
		}
	}
	r.UpdatedAt = now
	l.save(r)
}

func taskRecordEqual(a, b *protocol.TaskRecord) bool {
	if a.ID != b.ID ||
		a.Key != b.Key ||
		a.Title != b.Title ||
		a.Prompt != b.Prompt ||
		a.DispatchedBy != b.DispatchedBy ||
		a.ServerID != b.ServerID ||
		a.HostName != b.HostName ||
		a.HostOffline != b.HostOffline ||
		a.Provider != b.Provider ||
		a.Model != b.Model ||
		a.SessionID != b.SessionID ||
		a.WorkspaceID != b.WorkspaceID ||
		a.Branch != b.Branch ||
		a.Worktree != b.Worktree ||
		a.Status != b.Status ||
		!sameJSONTime(a.StatusAt, b.StatusAt) ||
		a.Outcome != b.Outcome ||
		a.Phase != b.Phase ||
		a.Checkpoint != b.Checkpoint ||
		a.Failure != b.Failure ||
		a.Blocked != b.Blocked ||
		a.MergedInto != b.MergedInto ||
		// A card is replaced, never changed in place.
		a.Card != b.Card && !reflect.DeepEqual(a.Card, b.Card) ||
		a.ContinuedOn != b.ContinuedOn ||
		!sameJSONTime(a.CreatedAt, b.CreatedAt) ||
		!sameJSONTime(a.UpdatedAt, b.UpdatedAt) ||
		!sameJSONTimePtr(a.FinishedAt, b.FinishedAt) {
		return false
	}
	if (a.Progress == nil) != (b.Progress == nil) || (a.Progress != nil && *a.Progress != *b.Progress) {
		return false
	}
	if (a.Acceptance == nil) != (b.Acceptance == nil) {
		return false
	}
	if a.Acceptance != nil {
		if a.Acceptance.Status != b.Acceptance.Status ||
			a.Acceptance.By != b.Acceptance.By ||
			a.Acceptance.Note != b.Acceptance.Note ||
			!sameJSONTime(a.Acceptance.At, b.Acceptance.At) ||
			!sameJSONTime(a.Acceptance.RejectedAt, b.Acceptance.RejectedAt) {
			return false
		}
	}
	if len(a.Needs) != len(b.Needs) {
		return false
	}
	for i := range a.Needs {
		if a.Needs[i].Kind != b.Needs[i].Kind ||
			a.Needs[i].Text != b.Needs[i].Text ||
			a.Needs[i].AgeSeconds != b.Needs[i].AgeSeconds ||
			!sameJSONTime(a.Needs[i].Since, b.Needs[i].Since) {
			return false
		}
	}
	if len(a.PullRequests) != len(b.PullRequests) {
		return false
	}
	for i := range a.PullRequests {
		ap, bp := &a.PullRequests[i], &b.PullRequests[i]
		if ap.URL != bp.URL ||
			ap.Number != bp.Number ||
			ap.Title != bp.Title ||
			ap.State != bp.State ||
			ap.Checks != bp.Checks ||
			ap.MergeCommit != bp.MergeCommit ||
			ap.Failure != bp.Failure ||
			(ap.Rollout == nil) != (bp.Rollout == nil) {
			return false
		}
		if ap.Rollout != nil && (ap.Rollout.Version != bp.Rollout.Version || !sameJSONTime(ap.Rollout.SeenAt, bp.Rollout.SeenAt)) {
			return false
		}
	}
	if len(a.History) != len(b.History) {
		return false
	}
	for i := range a.History {
		if a.History[i].Type != b.History[i].Type ||
			a.History[i].Status != b.History[i].Status ||
			a.History[i].Detail != b.History[i].Detail ||
			!sameJSONTime(a.History[i].At, b.History[i].At) {
			return false
		}
	}
	return true
}

func sameJSONTime(a, b time.Time) bool {
	if !a.Equal(b) {
		return false
	}
	_, ao := a.Zone()
	_, bo := b.Zone()
	return ao == bo
}

func sameJSONTimePtr(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return sameJSONTime(*a, *b)
}

// save logs an error as well as returning it: most records are written in the background, where nobody waits for the answer.
func (l *taskLedger) save(r protocol.TaskRecord) error {
	r.ServerID, r.HostName = l.serverID, l.d.ownName()
	if err := l.d.store.SaveTaskRecord(r); err != nil {
		l.d.logger().Warn("task ledger: save record", "task", r.ID, "error", err)
		return err
	}
	l.announce()
	return nil
}

func isTask(snap protocol.SessionSnapshot, key string) bool {
	return snap.SideChatOf == "" && (snap.LastSequence > 0 || len(snap.QueuedMessages) > 0 || key != "" || snap.Labels[protocol.LabelTaskID] != "")
}

// recordFor is the record a session starts with: that of its dispatch when it came through this daemon, else a new one.
func (l *taskLedger) recordFor(snap protocol.SessionSnapshot) (protocol.TaskRecord, error) {
	id := protocol.TaskIDOf(snap)
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err != nil {
		return r, err
	}
	if ok {
		if r.SessionID == "" {
			return r, nil
		}
		// The label was copied from another session, or the task went on with one.
		id = protocol.TaskIDOf(protocol.SessionSnapshot{ID: snap.ID})
		if r, ok, err = l.d.store.TaskRecord(l.serverID, id); err != nil {
			return r, err
		}
		if ok && r.SessionID != "" {
			id = ownTaskID(snap.ID)
		}
	}
	return protocol.TaskRecord{ID: id, ServerID: l.serverID, CreatedAt: snap.CreatedAt.UTC()}, nil
}

// describe takes over what the session, its workspace and its pull requests say now, and notes what is new about the latter.
func (l *taskLedger) describe(r *protocol.TaskRecord, snap protocol.SessionSnapshot, key string, c taskChange, now time.Time, backfill bool) {
	r.SessionID, r.WorkspaceID = snap.ID, snap.WorkspaceID
	r.Provider, r.Model = snap.Provider, snap.Model
	r.Key = cmp.Or(key, snap.Labels[protocol.LabelTaskKey], r.Key)
	r.Title = cmp.Or(snap.Title, r.Title)
	if r.Card != nil {
		r.Title = cmp.Or(r.Card.Title, r.Title)
	}
	r.Blocked = ""
	// An archived session was stopped by what stopped it before.
	was := snap
	was.Archived = false
	if p := snap.Progress; p != nil && (p.Phase == protocol.PhaseBlocked || protocol.SessionHookState(was) == protocol.HookStateBlocked) {
		r.Blocked = protocol.TaskSummary(cmp.Or(firstNeed(p), p.Activity, "it says that it cannot go on"))
	}
	if r.Prompt == "" {
		if rows, err := l.d.store.ListTimelinePrompts(snap.ID); err == nil && len(rows) > 0 {
			r.Prompt = protocol.TaskSummary(rows[0].Item.Text)
		}
		r.Prompt = cmp.Or(r.Prompt, protocol.TaskSummary(snap.LastUserText))
	}
	r.Worktree = snap.Cwd
	ws, ok, err := l.d.store.GetWorkspace(snap.WorkspaceID)
	if ok = ok && err == nil; ok {
		r.Worktree = cmp.Or(ws.Cwd, r.Worktree)
		branch := ws.Branch
		if st := ws.CheckoutStatus; st != nil {
			branch = cmp.Or(st.Branch, branch)
		}
		// "(detached)" is no branch.
		if !strings.HasPrefix(branch, "(") {
			r.Branch = cmp.Or(branch, r.Branch)
		}
		r.Checkpoint = ws.Comment
	}
	if r.DispatchedBy.Kind == "" || c.by != nil {
		r.DispatchedBy = l.dispatcher(snap, ws, c.by)
	}
	if n := len(c.todos); n > 0 {
		p := &protocol.TaskProgress{Total: n}
		for _, t := range c.todos {
			switch t.Status {
			case "completed":
				p.Done++
			case "in_progress":
				p.Step = protocol.TaskSummary(t.Content)
			}
		}
		r.Progress = p
	} else if g := snap.Goal; g != nil && (r.Progress == nil || r.Progress.Step == taskGoalStep) {
		r.Progress = &protocol.TaskProgress{Done: g.Turns, Total: g.MaxTurns, Step: taskGoalStep}
	}
	// A deleted session has no links any more, so the record keeps those it had.
	refs, err := l.d.store.ListSessionPRRefs(snap.ID)
	if err != nil {
		return
	}
	for _, ref := range refs {
		if ref.Origin != protocol.SessionPRRefCreated {
			continue
		}
		i := slices.IndexFunc(r.PullRequests, func(p protocol.TaskPullRequest) bool { return p.URL == ref.URL })
		if i < 0 {
			i = len(r.PullRequests)
			r.PullRequests = append(r.PullRequests, protocol.TaskPullRequest{URL: ref.URL, Number: ref.Number})
			if !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPROpened, Detail: ref.Label()})
			}
		}
		if st := ref.Status; st != nil {
			p := &r.PullRequests[i]
			if st.State == "closed" && p.State != st.State && !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPRClosed, Detail: ref.Label()})
			}
			if st.ChecksState == "failed" && p.Checks != st.ChecksState && !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPRChecksFailed, Detail: ref.Label()})
			}
			p.Checks = cmp.Or(st.ChecksState, p.Checks)
			p.State = cmp.Or(st.State, p.State)
			p.Title = cmp.Or(st.Title, p.Title)
			p.MergeCommit = cmp.Or(st.MergeCommit, p.MergeCommit)
		}
	}
}

func firstNeed(p *protocol.SessionProgress) string {
	if len(p.Needs) == 0 {
		return ""
	}
	return p.Needs[0].Text
}

// taskGoalStep is TaskProgress.Step of a goal.
const taskGoalStep = "goal turn"

// botConversation reports whether snap is a chat with a bot, not the work on one of its items.
func botConversation(snap protocol.SessionSnapshot) bool {
	if snap.Labels["kaji.bot_item_id"] != "" {
		return false
	}
	switch snap.Labels["kaji.bot_role"] {
	case "home", "group", "incoming", "look_around":
		return true
	}
	return false
}

func (l *taskLedger) bySession(id string) protocol.TaskDispatcher {
	caller, _ := l.d.sessions.Get(id)
	caller.ID = id
	return protocol.TaskBySessionOf(caller)
}

// dispatcher works out who gave the task out: what the dispatching daemon wrote on the session, the session above it, or what created its workspace. created says who created the session itself.
func (l *taskLedger) dispatcher(snap protocol.SessionSnapshot, ws protocol.Workspace, created *protocol.TaskDispatcher) protocol.TaskDispatcher {
	switch {
	case snap.Labels[protocol.LabelDispatchedBy] != "":
		by := protocol.ParseTaskDispatcher(snap.Labels[protocol.LabelDispatchedBy])
		// A record from before the fleet named this computer has the name of its system.
		if host, _ := os.Hostname(); by.HostName == host || by.HostName == l.d.ownName() {
			by.HostName = ""
		}
		return by
	case snap.ParentSessionID != "":
		return l.bySession(snap.ParentSessionID)
	case snap.Labels[protocol.LabelScheduleID] != "" || snap.Labels[protocol.LabelScheduleRun] != "":
		return protocol.TaskDispatcher{Kind: string(protocol.ProvenanceSchedule)}
	case botConversation(snap):
		return protocol.TaskDispatcher{Kind: protocol.TaskByBot}
	case ws.BoardCardID != "":
		return protocol.TaskDispatcher{Kind: protocol.TaskByBoard}
	case ws.CreatorSessionID != "":
		return l.bySession(ws.CreatorSessionID)
	case created != nil:
		return *created
	case ws.ArenaGroupID != "" || ws.CreatedBy != "":
		return protocol.TaskDispatcher{Kind: string(ws.Provenance(nil))}
	}
	return protocol.TaskDispatcher{}
}

// apply writes an event into the history. The states of a session that has not begun are left to follow: until its first turn it reads as waiting for input.
func (l *taskLedger) apply(r *protocol.TaskRecord, ev protocol.HookEvent) {
	switch ev.Type {
	case protocol.HookSessionState:
		status := protocol.TaskStatusOf(ev.State)
		if (status == protocol.TaskDone || ev.State == protocol.HookStateWaitingInput) && (r.Status == "" || r.Status == protocol.TaskPlanned || r.Status == protocol.TaskQueued) {
			return
		}
		r.SetStatus(status, ev.Type, "", ev.Time)
	case protocol.HookSessionFailed:
		if ev.Turn != nil && ev.Turn.Continues {
			return
		}
		why := ""
		if ev.Turn != nil {
			why = protocol.TaskFailure(ev.Turn.Error)
		}
		if why != "" {
			r.Failure = why
		}
		r.AddEvent(protocol.TaskEvent{At: ev.Time, Type: ev.Type, Detail: why})
	case protocol.HookSessionAnswered:
		asked := ""
		if len(ev.Needs) > 0 {
			asked = protocol.TaskSummary(ev.Needs[0].Text)
		}
		r.AddEvent(protocol.TaskEvent{At: ev.Time, Type: ev.Type, Detail: asked})
	case protocol.HookPRMerged, protocol.HookPRReviewRequested:
		if ev.PullRequest != nil {
			r.AddEvent(protocol.TaskEvent{At: ev.Time, Type: ev.Type, Detail: strings.TrimSpace(ev.PullRequest.Label() + " " + strings.Join(ev.PullRequest.Reviewers, ", "))})
		}
	}
}

// follow settles the status by the state that eventHooks reported last, which does not flicker between two turns as the session itself does.
func (l *taskLedger) follow(r *protocol.TaskRecord, snap protocol.SessionSnapshot, state string, now time.Time) {
	if snap.Archived {
		if r.Outcome == "" && r.Status != protocol.TaskArchived {
			// How it ended shows in what the session was before.
			was := snap
			was.Archived = false
			if s := protocol.TaskStatusOf(protocol.SessionHookState(was)); s == protocol.TaskFailed || (s == protocol.TaskDone && snap.LastSequence > 0) {
				r.SetStatus(s, protocol.HookSessionState, "", now)
				l.fail(r, snap)
			}
		}
		r.SetStatus(protocol.TaskArchived, protocol.HookSessionState, "", now)
	} else {
		status := protocol.TaskStatusOf(state)
		if (status == protocol.TaskDone || state == protocol.HookStateWaitingInput) && snap.LastSequence == 0 {
			status = protocol.TaskQueued
		}
		r.SetStatus(status, protocol.HookSessionState, "", now)
		l.fail(r, snap)
	}
	if r.Status == protocol.TaskRunning {
		r.Phase = taskPhase(snap, state)
	}
	if r.Status == protocol.TaskNeedsInput {
		r.Needs = l.needs(snap)
	}
	if serverID, _, host, moved := protocol.SessionMovedTo(snap); moved && r.ContinuedOn == "" {
		r.ContinuedOn = serverID
		r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventForwarded, Detail: host})
	}
}

func (l *taskLedger) fail(r *protocol.TaskRecord, snap protocol.SessionSnapshot) {
	if r.Status == protocol.TaskFailed {
		r.Failure = cmp.Or(protocol.TaskFailure(snap.LastError), r.Failure, protocol.TaskFailedSilently)
	} else if r.Status != protocol.TaskArchived {
		r.Failure = ""
	}
}

// taskPhase is what a running task does at the moment, or what it waits for.
func taskPhase(snap protocol.SessionSnapshot, state string) string {
	switch state {
	case protocol.HookStateWaitingReset:
		return "waiting for the usage limit to reset"
	case protocol.HookStateWaiting:
		w := snap.WaitingOn
		switch {
		case w == nil:
		case w.Lock != "":
			return "waiting for the lock " + w.Lock
		case len(w.SessionIDs) > 0:
			return "waiting for " + strings.Join(w.SessionIDs, ", ")
		case w.Subagents > 0:
			return "waiting for its subagents"
		}
		return string(protocol.ActivityWaiting)
	}
	return string(protocol.SessionActivity(snap))
}

func (l *taskLedger) needs(snap protocol.SessionSnapshot) []protocol.TaskNeed {
	if len(snap.PendingPermissions) == 0 && len(snap.PendingQuestions) == 0 {
		return nil
	}
	var out []protocol.TaskNeed
	// Masked before it is shortened: half a secret would not be recognized.
	red := l.d.sessionRedactor(snap)
	summary := func(text string) string { return protocol.TaskSummary(red.Redact(text)) }
	for _, p := range snap.PendingPermissions {
		out = append(out, protocol.TaskNeed{Kind: protocol.TaskNeedPermission, Text: summary(cmp.Or(protocol.ToolLabel(p.Title), p.Command, p.Description, protocol.ToolLabel(p.ToolName))), Since: p.CreatedAt.UTC()})
	}
	for _, q := range snap.PendingQuestions {
		text := q.Title
		if len(q.Questions) > 0 {
			text = cmp.Or(q.Questions[0].Question, text)
		}
		out = append(out, protocol.TaskNeed{Kind: cmp.Or(q.Kind, "question"), Text: summary(text), Since: q.CreatedAt.UTC()})
	}
	slices.SortStableFunc(out, func(a, b protocol.TaskNeed) int { return a.Since.Compare(b.Since) })
	return out
}

// taskLabels are the labels that tie a session to the record of its dispatch, on whatever host it starts. A request with a key gets the same ID each time, so that one sent again after a restart of the daemon goes on with its record.
func (l *taskLedger) taskLabels(req protocol.CreateWorkspaceRequest) map[string]string {
	by := protocol.TaskDispatcher{Kind: string(req.CreatedBy), HostName: l.d.ownName()}
	if req.CallerSessionID != "" {
		host := by.HostName
		by = l.bySession(req.CallerSessionID)
		by.HostName = host
	}
	if s := req.InitialSession; s != nil && s.Labels[protocol.LabelDispatchedBy] != "" {
		by = protocol.ParseTaskDispatcher(s.Labels[protocol.LabelDispatchedBy])
	}
	id := uuid.New()
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(l.serverID+"\x00"+key))
	}
	return map[string]string{protocol.LabelTaskID: "tk-" + strings.ReplaceAll(id.String(), "-", "")[:16], protocol.LabelDispatchedBy: by.Label()}
}

// labelTask adds labels to the session req asks for.
func labelTask(req *protocol.CreateWorkspaceRequest, labels map[string]string) {
	if req.InitialSession == nil || len(labels) == 0 {
		return
	}
	cfg := *req.InitialSession
	cfg.Labels = maps.Clone(cfg.Labels)
	if cfg.Labels == nil {
		cfg.Labels = map[string]string{}
	}
	maps.Copy(cfg.Labels, labels)
	req.InitialSession = &cfg
}

// dispatch records work before it has a session, by the labels that taskLabels made. It returns the ID, or "" for work without them.
func (l *taskLedger) dispatch(req protocol.CreateWorkspaceRequest) string {
	if req.InitialSession == nil || req.InitialSession.Labels[protocol.LabelTaskID] == "" {
		return ""
	}
	cfg, labels := req.InitialSession, req.InitialSession.Labels
	id := labels[protocol.LabelTaskID]
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err != nil || ok && r.SessionID != "" {
		return id
	}
	now := time.Now().UTC()
	if !ok {
		r = protocol.TaskRecord{ID: id, CreatedAt: now}
	}
	r.DispatchedBy = protocol.ParseTaskDispatcher(labels[protocol.LabelDispatchedBy])
	r.DispatchedBy.HostName = ""
	r.Key = cmp.Or(labels[protocol.LabelTaskKey], r.Key)
	title := ""
	if r.Card != nil {
		title = r.Card.Title
	}
	r.Title, r.Prompt = cmp.Or(title, cfg.Title, req.Title, protocol.DeriveSessionTitle(req.InitialPrompt)), protocol.TaskSummary(req.InitialPrompt)
	r.Provider, r.Model, r.Branch = cfg.Provider, cfg.Model, req.BranchName
	if r.Status == protocol.TaskArchived && r.Card != nil && r.Card.Column == protocol.TaskColumnNone {
		// It was put away, and is given out again.
		c := *r.Card
		c.Column = protocol.TaskColumnBacklog
		r.Card = &c
	}
	r.SetStatus(protocol.TaskQueued, protocol.TaskEventDispatched, "", now)
	if boardable(&r) {
		r.PutOnBoard(now)
	}
	r.UpdatedAt = now
	l.save(r)
	return id
}

// settle records how the dispatch of a task ended. The record of a session here is then kept by record, and that of one on another host by that host.
func (l *taskLedger) settle(id string, res protocol.CreateWorkspaceResponse, err error) {
	if id == "" {
		return
	}
	if err == nil && res.Session != nil && res.Host == nil {
		l.change(res.Session.ID, taskEventDelay, nil)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, rerr := l.d.store.TaskRecord(l.serverID, id)
	if rerr != nil || !ok || r.SessionID != "" {
		return
	}
	now := time.Now().UTC()
	switch {
	case err != nil:
		r.Failure = protocol.TaskFailure(err.Error())
		r.SetStatus(protocol.TaskFailed, protocol.TaskEventDispatched, r.Failure, now)
	case res.Session == nil:
		r.Failure = "the workspace was created without a session"
		r.SetStatus(protocol.TaskFailed, protocol.TaskEventDispatched, r.Failure, now)
	default:
		r.SessionID, r.WorkspaceID, r.ContinuedOn = res.Session.ID, res.Workspace.ID, res.Host.ServerID
		r.SetStatus(protocol.TaskRunning, protocol.TaskEventForwarded, res.Host.Name, now)
	}
	r.UpdatedAt = now
	l.save(r)
}

// findRollouts looks which merged pull requests of Kaji's own repository the running build carries.
func (l *taskLedger) findRollouts() {
	if build := BuildCommit(); build != "" && !strings.HasSuffix(build, "-dirty") {
		l.findRolloutsIn(build, Version, "https://github.com/"+backendrelease.Repository+"/")
	}
}

func (l *taskLedger) findRolloutsIn(build, version, repository string) {
	l.rolloutMu.Lock()
	defer l.rolloutMu.Unlock()
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
		return
	}
	waits := func(p protocol.TaskPullRequest) bool {
		return p.Rollout == nil && p.MergeCommit != "" && strings.HasPrefix(p.URL, repository)
	}
	fetched := map[string]bool{}
	for _, r := range records {
		if l.stopped.Err() != nil {
			return
		}
		if !slices.ContainsFunc(r.PullRequests, waits) {
			continue
		}
		dir := l.checkoutOf(r)
		if dir == "" {
			continue
		}
		if root, _ := l.d.git.MainRepoRoot(l.stopped, dir); !fetched[root] {
			fetched[root] = true
			if err := l.d.git.FetchReleases(l.stopped, dir); err != nil {
				l.d.logger().Info("task ledger: releases could not be fetched", "error", err)
			}
		}
		carried := map[string]string{}
		for _, p := range r.PullRequests {
			if waits(p) {
				if tag, ok := l.d.git.ReleaseWith(l.stopped, dir, p.MergeCommit, build); ok {
					carried[p.URL] = cmp.Or(strings.TrimPrefix(tag, "v"), version)
				}
			}
		}
		if len(carried) > 0 {
			l.update(r.ID, func(r *protocol.TaskRecord, now time.Time) error {
				for i := range r.PullRequests {
					p := &r.PullRequests[i]
					if v := carried[p.URL]; v != "" && p.Rollout == nil {
						p.Rollout = &protocol.TaskRollout{Version: v, SeenAt: now}
						r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventRolledOut, Detail: v})
					}
				}
				return nil
			})
		}
	}
}

// checkoutOf is a folder of the task's repository that is still there: its worktree can be gone.
func (l *taskLedger) checkoutOf(r protocol.TaskRecord) string {
	dirs := []string{r.Worktree}
	if ws, ok, err := l.d.store.GetWorkspace(r.WorkspaceID); err == nil && ok {
		dirs = append(dirs, ws.OriginalWorkDir)
		if p, ok, err := l.d.store.GetProject(ws.ProjectID); err == nil && ok {
			dirs = append(dirs, p.Path)
		}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}

// update changes one of the daemon's own records.
func (l *taskLedger) update(id string, fn func(r *protocol.TaskRecord, now time.Time) error) (protocol.TaskRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err != nil {
		return r, err
	}
	if !ok {
		return r, errTaskNotFound(id)
	}
	now := time.Now().UTC()
	if err := fn(&r, now); err != nil {
		return r, err
	}
	r.UpdatedAt = now
	return r, l.save(r)
}

// archiveFailedTasks archives this daemon's own failed task records that never received a session once they are older than after. What somebody wrote or registered is theirs to put away.
func (l *taskLedger) archiveFailedTasks(now time.Time, after time.Duration) error {
	if l == nil || after <= 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		return err
	}
	at := now.UTC()
	for _, r := range records {
		if r.Status != protocol.TaskFailed || r.SessionID != "" || r.ContinuedOn != "" || r.MergedInto != "" || r.Key != "" || !r.EditedAt().IsZero() {
			continue
		}
		if failedAt := taskFailedAt(r); !failedAt.IsZero() && now.Sub(failedAt) < after {
			continue
		}
		if r.Outcome == "" {
			r.Outcome = protocol.TaskFailed
		}
		r.SetStatus(protocol.TaskArchived, protocol.TaskEventArchived, "", at)
		r.UpdatedAt = at
		if err := l.save(r); err != nil {
			l.d.logger().Warn("task ledger: archive failed sessionless task", "task", r.ID, "error", err)
		}
	}
	return nil
}
