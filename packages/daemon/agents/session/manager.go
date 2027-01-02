//go:build !js

// Package session runs the sessions of the daemon: Manager starts their turns with a provider, writes their timelines, and handles prompts that wait, permissions, subagents, swarms, limits and what goes on after a restart. How an agent program is run is in package providers.
package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session/autoreview"
	"github.com/yldm-ai/kaji/packages/daemon/internal/heldfolder"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Listener receives real-time session lifecycle updates and stream events.
type Listener struct {
	OnSessionUpdate func(snap protocol.SessionSnapshot)
	OnStreamEvent   func(ev protocol.SessionStreamEvent)
	OnDeleted       func(sessionID string)
	// OnAttention hears a session finish, fail or start waiting for permission, after the matching OnSessionUpdate.
	OnAttention func(sig AttentionSignal)
	// OnTurnSettled hears every turn end, after the matching OnSessionUpdate (see turn_settled.go).
	OnTurnSettled func(TurnSettled)
	// OnSwarm hears of every entry of the swarm log, with stop once of the budget that ends a swarm, and without a kind of another change of the swarm. What changed can be read by then. The caller can hold the lock of a session, so it must not look at sessions.
	OnSwarm func(ev protocol.SwarmEvent, stop *protocol.TurnLimit)
	// OnTurnUse hears once of every turn and compaction that ended, with what it took. The caller holds the lock of the session, so it must not look at sessions.
	OnTurnUse func(TurnUse)
}

type liveSession struct {
	mu           sync.Mutex
	snap         protocol.SessionSnapshot
	systemPrompt string
	// toldBuilds is set once a turn told the agent where to build, see whereToBuildLocked. It is not stored: a session that hears it again after a restart loses nothing.
	toldBuilds      bool
	pendingHandoff  string
	lazyForkHandoff *forkHandoffMeta
	handoffInFlight string
	// mcpMet are the MCP servers a notice of the running turn named, mcpTold those of the turn before.
	mcpMet, mcpTold     map[string]bool
	rewinding           bool
	dispatchAfterCancel bool
	cancelTurn          context.CancelFunc
	steerCh             chan string
	permWaiters         map[string]answerWaiter[protocol.PermissionResponseRequest]
	questionWaiters     map[string]answerWaiter[protocol.QuestionAnswerRequest]
	// askedBefore is when the requests were made that waited when the last daemon stopped, by ID. A turn that goes on asks them again.
	askedBefore map[string]time.Time
	finishChans []chan struct{}
	// followers is how many of finishChans belong to waits that go on at another host when the session moves there (see relocate.go).
	followers int
	// settling is open while the turn that ended last is still written down: the session no longer reads as running, but a tool of that turn can, and its error is not in the conversation yet. Waiters hold on until it closes.
	settling chan struct{}
	// handover is open while a message taken from the queue has not started its turn yet: the session already reads as idle although that work is still to come. Waiters hold on until it closes.
	handover chan struct{}
	// stopHandover is set when the session was stopped while handover is open: the turn that message starts is stopped at once.
	stopHandover bool
	// withdrawn holds, by ID, a channel for every queued message that was withdrawn or whose sender waits for it; withdrawing the message closes it.
	withdrawn map[string]chan struct{}
	env       map[string]string
	// deleted stops late provider callbacks (background work, subagents) from writing a deleted session back to the store.
	deleted   bool
	createEnv map[string]string // session.create.before env, used by the first launch only
	opened    bool
	// stalledTurnID and stallErr mark the turn the stall watchdog, the repeat guard or a turn limit stopped, so it settles with that error however the provider returns.
	stalledTurnID string
	stallErr      error
	// retrying is set while the running turn waits to be tried again (see turn_retry.go).
	retrying bool
	// usage tracks the running turn's usage-limit evidence and the armed continuation at reset (see usage_limit.go).
	usage usageLimitState
	// continues is set when the previous daemon ended the session's turn and this one goes on with it (see goes_on.go). It never changes.
	continues *continuation
	// backup tracks the models that failed on the running work (see backup_model.go).
	backup backupState
	// goal tracks the running turn's goal progress evidence (see goal.go).
	goal goalRun
	// turnCP is the running turn's start checkpoint (see turn_checkpoint.go).
	turnCP *turnCheckpoint
	// autoReviewNoticed is set once this session showed the auto review unavailable notice; choosing auto mode again clears it (see auto_review.go).
	autoReviewNoticed bool
	// moving holds prompts off while another host imports the session (see session_move.go).
	moving bool
	// relocation is set while the session is taken off this overloaded host (see relocate.go).
	relocation *relocation
	// compact tracks the prompt resent after a context window overflow (see compaction.go).
	compact compactionState
	// folderSeq counts the calls that may tell the folder the session works in, and folderSetBy is the last one that did (see work_folder.go).
	folderSeq, folderSetBy int
	// limits tracks the provider's cost counter and a "Continue once" waiver (see limits.go).
	limits limitState
	// lastTurnID is the turn that settled last, scheduleRun the schedule run whose prompt already started a turn, and continueGuard the session.turn.after loop guard (see plugin_turn_hooks.go).
	lastTurnID    string
	scheduleRun   string
	continueGuard pluginContinueGuard
	// lastTurnCanceled is set when lastTurnID was stopped.
	lastTurnCanceled bool
	// lastTurnReplaced is set when lastTurnID was stopped only so that a message could run in its place, which goes on with the work.
	lastTurnReplaced bool
	// stoppedTurnID is the turn Abort was called on, and cutTurnID the latest turn that ended before it was done (see turn_end.go).
	stoppedTurnID, cutTurnID string
	// newsWhenDone says that the running or last turn began with news, such as a merged pull request, when the session had said that it is done.
	newsWhenDone bool
	// promptedTurnID is the turn whose prompt its agent was given last.
	promptedTurnID string
	// spokenAfterTurnID is the turn that still ended when somebody spoke to the session after its stop (see goesOnLocked in stop.go).
	spokenAfterTurnID string
	// abortedTurnID is the turn Abort was called on; stoppedTurnID may also be one the scheduler paused.
	abortedTurnID string
	// picked is the latest choice of another model during a turn (see backupUnwantedLocked).
	picked pickedModel
	// promptSpoken says how the running turn's prompt was sent, for when the daemon sends it again, as SessionSnapshot.TurnStallMinutes does.
	promptSpoken bool
	// subagentsDone reports the session's end to its followers when no turn follows its last background subagent (see awaitOwnTurnLocked).
	subagentsDone *time.Timer
	// waitCheck looks again at what the session waits for (see waiting.go).
	waitCheck *time.Timer
	// laterTimer looks for messages whose time has come, and sendingLater is set while such a look sends them (see later.go).
	laterTimer   *time.Timer
	sendingLater bool
	// titleTried is set once this daemon run tried to generate the session's title after a turn (see titles.go).
	titleTried bool
	// turnsSinceTitle counts the turns since the title was last written or looked at, and titleReported is set once the provider named the session itself.
	turnsSinceTitle int
	titleReported   bool
	// recapTried is the end of the timeline this daemon run last tried to write a recap for (see recap.go).
	recapTried timelineEnd
	// suggested are the replies to the last turn a client asked them for (see suggested_replies.go).
	suggested *suggestedReplies
	// reattaching is set after a daemon restart until everything the agent's worker did meanwhile is applied; prompts wait in the queue until then, and reattachHeld records that one did (see reattach.go).
	reattaching  bool
	reattachHeld bool
	// outlived is set when the agent's program was started by an earlier daemon, which may have given it the older kind of token (see VerifySessionToken).
	outlived bool
	// turnStartedAt is when the latest turn started (zero until one starts in this daemon), so a finished notification can tell whether the workspace status changed during it (see mute.go).
	turnStartedAt time.Time
	// parked is set when the session is archived, until somebody speaks to it: what waits in its queue then does not start by itself (see queueParkedLocked).
	parked bool
	// sink is the one of the latest turn; it can hold text that is not saved yet (see stream_text.go).
	sink *managerSink
	// steered are the messages put into steerCh, which is nil while the running turn takes none.
	steered []steeredMessage
	// waitingSteers are the IDs of the queued messages that were meant for a running turn, which wait in the order they were sent.
	waitingSteers []string
	// steerRowMu is held while a steered message is sent to the clients, so its row cannot be taken back before they have it. It is locked before mu.
	steerRowMu sync.Mutex
}

// Manager owns the lifecycle state machine, timeline persistence, permission prompts,
// prompt queues, and event fan-out for all coding agents on the daemon.
type Manager struct {
	mu           sync.RWMutex
	store        *store.Store
	registry     *providers.Registry
	sessions     map[string]*liveSession
	listeners    map[string]Listener
	listenerSnap atomic.Pointer[listenerSnapshot]
	updates      updateOrder
	receipts     *messageReceipts
	stops        stoppedSessions
	elsewhere    elsewhere
	relay        swarmRelay
	orch         *orchestration
	profiles     *profiles.Manager
	pictureDir   string
	stateDir     string // set before the first turn, see SetStateDir
	bg           backgroundWorkStore
	lifecycle    LifecycleHooks
	// usageObserver receives account usage providers observe mid-turn (see usage_observer.go).
	usageObserver usageObserverFunc
	// handoffBudget reads the configured chat-history handoff budget (see provider_switch.go). It is atomic because it is read while session locks are held.
	handoffBudget atomic.Pointer[func() int]
	// agentIdle reads how long a quiet agent process stays (DaemonConfig.AgentIdleRelease).
	agentIdle atomic.Pointer[func() time.Duration]
	// goalCheck runs the check of a goal (see SetGoalCheckRunner).
	goalCheck atomic.Pointer[GoalCheckRunner]
	// toolHooks reads the owner's commands around tools (see tool_hooks.go).
	toolHooks      atomic.Pointer[func() providers.ToolHooks]
	disabledSkills atomic.Pointer[func(cwd string) []string]
	comeBack       atomic.Pointer[func(protocol.SessionSnapshot)]
	// stall aborts running turns that stop making progress (see stall.go).
	stall turnStallWatch
	// limits stops turns at their time and cost limits and holds sessions at their cost cap or budget (see limits.go).
	limits turnLimitWatch
	// day sums what automations cost on the current day and holds them once its budget is used up (see day_budget.go).
	day dayBudget
	// usageWindows and autoResumeDefault feed usage-limit recovery (see usage_limit.go).
	usageWindows      func(provider string) []protocol.UsageMetric
	autoResumeDefault func() bool
	// resumeGate is asked before a session continues at the reset of its usage limit (see SetResumeGate).
	resumeGate atomic.Pointer[func(sessionID, runID string) bool]
	// autoReviewer is the model reviewer of the auto permission mode (see auto_review.go). It is atomic because it is read while a turn waits on a permission.
	autoReviewer atomic.Pointer[autoreview.Generator]
	// titleGen writes session titles after the first turn and on regenerate (see titles.go).
	titleGen atomic.Pointer[TitleGenerator]
	// titlesFollow says whether the titles of long sessions are looked at again as the conversation goes on.
	titlesFollow atomic.Pointer[func() bool]
	// recaps writes the recaps of sessions the user comes back to (see recap.go).
	recaps atomic.Pointer[recapWriter]
	// suggestReplies writes the replies suggested after a turn (see suggested_replies.go).
	suggestReplies atomic.Pointer[ReplySuggester]
	// skillCheck and skillAnswers are for the skills sessions propose (see skill_proposal.go).
	skillCheck   func(protocol.SkillProposal) (protocol.SkillProposal, error)
	skillAnswers sync.Mutex
	// secrets supplies workspace secrets for provider env and output redaction (see secrets.go).
	secrets atomic.Pointer[SecretSource]
	// worktreeEnv supplies the port and paths of a workspace's worktree for provider env (see SetWorktreeEnv).
	worktreeEnv atomic.Pointer[func(workspaceID string) map[string]string]
	// workspaceFolders names the further folders of a workspace (see SetWorkspaceFolders).
	workspaceFolders atomic.Pointer[func(workspaceID string) []string]
	// sharedMcp supplies the MCP servers all sessions of a workspace get (see SetSharedMcpServers).
	sharedMcp atomic.Pointer[func(workspaceID, sessionID string) map[string]protocol.McpServerConfig]
	// mcpProblems says why shared servers will not work (see SetSharedMcpProblems).
	mcpProblems atomic.Pointer[func(workspaceID string) map[string]string]
	// worktrees lists the worktrees of a repository (see work_folder.go).
	worktrees atomic.Pointer[func(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error)]
	// reading serves read_session and references to sessions on connected hosts (see read_session.go).
	reading sessionReading
	// timelineViews caches rendered read/activity lines per session, validated by headSeq/epoch (see timeline_view.go).
	timelineViews timelineViewCache
	// turnHold keeps new turns from starting while the daemon settles for a restart (see restart_hold.go).
	turnHold atomic.Bool
	// closing holds turns for good once the daemon closes, and starting counts the prompts on their way to a turn or into a queue then (see restart_hold.go).
	closing  atomic.Bool
	starting atomic.Int64
	// running counts the turns and compactions whose end this daemon still has to write down (see restart_hold.go).
	running atomic.Int64
	// autoCompactDefault reads the daemon's auto-compact setting (see compaction.go).
	autoCompactDefault func() protocol.AutoCompactConfig
	// checkpoints are the turn checkpoints being taken (see turn_checkpoint.go).
	checkpoints *checkpointWork
	// unreadable maps each session whose record could not be read when the manager was made to its workspace. Such a session exists although nothing here lists it.
	unreadable map[string]string
	// cutTurns are the sessions whose turn ended with the previous daemon and is not continued (see TakeCutTurns).
	cutTurns []protocol.SessionSnapshot
	// activityLinger is how long a turn still shows what its last tool call did (see live_activity.go).
	activityLinger time.Duration
	// retryWait is the pause before the attempt-th try of a failed turn; tests shorten turnRetryWait.
	retryWait func(attempt int) time.Duration
	// pool tracks local subscription account rotation and runtime exhaustion cooldowns (see account_pool.go).
	pool accountPool
}

func NewManager(st *store.Store, reg *providers.Registry) (*Manager, error) {
	m := &Manager{
		store:     st,
		registry:  reg,
		sessions:  make(map[string]*liveSession),
		listeners: make(map[string]Listener),
		receipts:  newMessageReceipts(),
		orch:      newOrchestration(),
		profiles:  profiles.NewManager(st),

		checkpoints: newCheckpointWork(),
		unreadable:  make(map[string]string),

		activityLinger: activityLinger,
		retryWait:      turnRetryWait,
		pool:           newAccountPool(),
	}
	existing, unreadable, err := st.ScanSessions("", true)
	if err != nil {
		return nil, err
	}
	for _, a := range unreadable {
		m.unreadable[a.ID] = a.ParentID
	}
	held, err := st.RestartHeldSessions()
	if err != nil {
		return nil, err
	}
	for _, a := range existing {
		if a.Finish == nil && (a.LastSequence > 0 || a.Status == protocol.SessionStatusError) && !a.Archived && protocol.SessionOver(a) {
			// The daemon that saved it did not note when it finished; its last change is the closest there is.
			at := a.UpdatedAt
			if at.IsZero() {
				at = a.CreatedAt
			}
			a.Finish = &protocol.SessionFinish{At: at}
		}
		live, resumes := m.survivingSession(&a)
		cutTurnID := ""
		// A turn that goes on reports its calls again.
		a.Activity, a.QuietSince = "", nil
		if a.WorkFolder != "" {
			if _, err := os.Stat(a.WorkFolder); os.IsNotExist(err) {
				a.WorkFolder = ""
			}
		}
		// Any session left "running" or "initializing" before a daemon restart settles to idle, unless its turn goes on in a worker.
		var askedBefore map[string]time.Time
		if resumes {
			askedBefore = askedAt(a)
			a.PendingPermissions = nil
			a.PendingQuestions = nil
			a, _ = st.SaveSession(a)
		} else if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			cutTurnID = a.ActiveTurnID
			m.settleCutTurn(&a)
			a, _ = st.SaveSession(a)
			if a.Labels[resumeOnStartupLabel] != "true" && a.Labels["kaji.bot_role"] != "studio" {
				m.cutTurns = append(m.cutTurns, a)
			}
		}
		if settleRecoveredRuntime(&a, live) {
			a, _ = st.SaveSession(a)
		}
		// Nobody goes on with the goal's turn, which ended without a verdict, so the goal waits for the user to resume it. After an update the turn goes on, or the next one was only held; a goal waiting for its usage limit keeps waiting.
		goesOn := resumes || a.Labels[resumeOnStartupLabel] == "true" || slices.Contains(held, a.ID)
		if !goesOn && a.Goal != nil && a.Goal.Status == protocol.GoalActive && pauseGoalLocked(&a) {
			a, _ = st.SaveSession(a)
		}
		// A permission request ends with the daemon that asked it, and a turn that goes on asks again.
		if n := len(a.QueuedMessages); n > 0 {
			a.QueuedMessages = slices.DeleteFunc(a.QueuedMessages, func(q protocol.QueuedMessage) bool { return q.Source != nil && q.Source.RequestID != "" })
			if len(a.QueuedMessages) < n {
				a, _ = st.SaveSession(a)
			}
		}
		la := &liveSession{
			snap:            a,
			cutTurnID:       cutTurnID,
			permWaiters:     make(map[string]answerWaiter[protocol.PermissionResponseRequest]),
			questionWaiters: make(map[string]answerWaiter[protocol.QuestionAnswerRequest]),
			askedBefore:     askedBefore,
			scheduleRun:     a.Labels[protocol.LabelScheduleRun],
			reattaching:     live,
			outlived:        live,
			parked:          a.Archived,
		}
		if a.Labels[protocol.LabelStopped] != "" {
			m.stops.set(a.ID, true)
		}
		if !a.Archived && a.Labels[resumeOnStartupLabel] == "true" && a.Labels["kaji.bot_role"] != "studio" {
			la.continues = &continuation{done: make(chan struct{})}
		}
		if a.Usage != nil && (live || (a.Persistence != nil && m.keepsSessionCost(a.Provider))) {
			// The session's cost counter goes on where it was.
			la.limits.lastCost = a.Usage.TotalCostUSD
			if resumes && a.CostBeforeTurn != nil {
				// The worker tells the turn's usage again from its start.
				la.limits.lastCost = *a.CostBeforeTurn
			}
		}
		m.restorePendingHandoff(la)
		if resumes {
			la.handoffInFlight = la.pendingHandoff
		} else {
			m.restoreStagedSwitch(la)
		}
		m.sessions[a.ID] = la
	}
	if err := m.loadOrchestration(); err != nil {
		return nil, err
	}
	m.rearmUsageResumes()
	m.rearmLater()
	m.resumeWaits()
	return m, nil
}

// Gone reports that sessionID does not exist, neither among the sessions nor as one whose record cannot be read, so what belongs to it can be cleaned up.
func (m *Manager) Gone(sessionID string) bool {
	if _, ok := m.lookup(sessionID); ok {
		return false
	}
	_, unreadable := m.unreadable[sessionID]
	return !unreadable
}

// HasUnreadable reports whether a workspace has a session whose record cannot be read.
func (m *Manager) HasUnreadable(workspaceID string) bool {
	for _, id := range m.unreadable {
		if id == workspaceID {
			return true
		}
	}
	return false
}

type listenerSnapshot struct {
	onUpdate      []func(protocol.SessionSnapshot)
	onStream      []func(protocol.SessionStreamEvent)
	onDeleted     []func(string)
	onAttention   []func(AttentionSignal)
	onTurnSettled []func(TurnSettled)
	onSwarm       []func(protocol.SwarmEvent, *protocol.TurnLimit)
	onTurnUse     []func(TurnUse)
}

func (m *Manager) rebuildListenerSnapshotLocked() {
	snap := &listenerSnapshot{}
	for _, l := range m.listeners {
		if l.OnSessionUpdate != nil {
			snap.onUpdate = append(snap.onUpdate, l.OnSessionUpdate)
		}
		if l.OnStreamEvent != nil {
			snap.onStream = append(snap.onStream, l.OnStreamEvent)
		}
		if l.OnDeleted != nil {
			snap.onDeleted = append(snap.onDeleted, l.OnDeleted)
		}
		if l.OnAttention != nil {
			snap.onAttention = append(snap.onAttention, l.OnAttention)
		}
		if l.OnTurnSettled != nil {
			snap.onTurnSettled = append(snap.onTurnSettled, l.OnTurnSettled)
		}
		if l.OnSwarm != nil {
			snap.onSwarm = append(snap.onSwarm, l.OnSwarm)
		}
		if l.OnTurnUse != nil {
			snap.onTurnUse = append(snap.onTurnUse, l.OnTurnUse)
		}
	}
	m.listenerSnap.Store(snap)
}

func (m *Manager) Subscribe(id string, l Listener) func() {
	m.mu.Lock()
	m.listeners[id] = l
	m.rebuildListenerSnapshotLocked()
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.listeners, id)
		m.rebuildListenerSnapshotLocked()
		m.mu.Unlock()
	}
}

func (m *Manager) broadcastUpdate(snap protocol.SessionSnapshot) {
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onUpdate) == 0 {
		return
	}
	m.updates.update(snap.ID, snap.Sequence, func() {
		for _, fn := range ls.onUpdate {
			fn(snap)
		}
	})
}

func (m *Manager) broadcastStream(ev protocol.SessionStreamEvent) {
	m.noteTurnProgress(ev.SessionID)
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onStream) == 0 {
		return
	}
	if ev.Row != nil {
		// The sink keeps the full streaming text in memory; subscribers get the same bounded row the store holds.
		ev.Row = protocol.BoundTimelineRowPtr(ev.Row)
	}
	for _, fn := range ls.onStream {
		fn(ev)
	}
}

func (m *Manager) broadcastDeleted(sessionID string) {
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onDeleted) == 0 {
		return
	}
	m.updates.remove(sessionID, func() {
		for _, fn := range ls.onDeleted {
			fn(sessionID)
		}
	})
}

func (m *Manager) List(workspaceID string, includeArchived bool) []protocol.SessionSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	initCap := 0
	if workspaceID == "" {
		initCap = len(m.sessions)
	} else if len(m.sessions) > 0 {
		initCap = min(len(m.sessions), 8)
	}
	var out []protocol.SessionSnapshot
	if initCap > 0 {
		out = make([]protocol.SessionSnapshot, 0, initCap)
	}
	for _, la := range m.sessions {
		la.mu.Lock()
		if (workspaceID != "" && la.snap.WorkspaceID != workspaceID) || (!includeArchived && la.snap.Archived) {
			la.mu.Unlock()
			continue
		}
		s := la.snap
		la.mu.Unlock()
		out = append(out, s)
	}
	return out
}

// SessionCounts counts non-archived active (non-finished) and mid-turn running sessions
// without cloning all session snapshots into an intermediate slice.
func (m *Manager) SessionCounts() (active, running int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.snap.Archived {
			la.mu.Unlock()
			continue
		}
		status := la.snap.Status
		if !protocol.SessionStateFinished(protocol.SessionHookState(la.snap)) {
			active++
		}
		if status == protocol.SessionStatusRunning || status == protocol.SessionStatusInitializing {
			running++
		}
		la.mu.Unlock()
	}
	return active, running
}

// SelectWorkspaceSession picks the preferred top-level non-archived session in workspaceID:
// a running session first, otherwise the most recently updated one.
func (m *Manager) SelectWorkspaceSession(workspaceID string) (protocol.SessionSnapshot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var (
		bestLA      *liveSession
		bestRunning bool
		bestUpdated time.Time
	)
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.snap.WorkspaceID != workspaceID || la.snap.Archived || la.snap.Status == protocol.SessionStatusClosed || la.snap.ParentSessionID != "" {
			la.mu.Unlock()
			continue
		}
		running := la.snap.Status == protocol.SessionStatusRunning
		updated := la.snap.UpdatedAt
		la.mu.Unlock()
		if bestLA == nil ||
			(running && !bestRunning) ||
			(running == bestRunning && updated.After(bestUpdated)) {
			bestLA = la
			bestRunning = running
			bestUpdated = updated
		}
	}
	if bestLA == nil {
		return protocol.SessionSnapshot{}, false
	}
	bestLA.mu.Lock()
	snap := bestLA.snap
	bestLA.mu.Unlock()
	return snap, true
}

// WorkspaceBusySession returns a non-archived session of workspaceID that is running a turn
// or has queued prompts, without copying non-matching snapshots.
func (m *Manager) WorkspaceBusySession(workspaceID string) (protocol.SessionSnapshot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.snap.WorkspaceID != workspaceID || la.snap.Archived || la.snap.Status == protocol.SessionStatusClosed {
			la.mu.Unlock()
			continue
		}
		if la.snap.Status == protocol.SessionStatusRunning || len(la.snap.QueuedMessages) > 0 {
			snap := la.snap
			la.mu.Unlock()
			return snap, true
		}
		la.mu.Unlock()
	}
	return protocol.SessionSnapshot{}, false
}

func (m *Manager) Get(id string) (protocol.SessionSnapshot, bool) {
	m.mu.RLock()
	la, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.snap, true
}

// SetProviders atomically swaps the active provider registry (e.g. after config reload).
func (m *Manager) SetProviders(reg *providers.Registry) {
	m.mu.Lock()
	m.registry = reg
	m.mu.Unlock()
}

func (m *Manager) getRegistry() *providers.Registry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.registry
}

// Create registers a new managed session and optionally launches its first turn asynchronously. A directory that does not exist is refused, except for an imported session, whose conversation outlives its directory.
func (m *Manager) Create(req protocol.CreateSessionRequest) (protocol.SessionSnapshot, error) {
	if req.Cwd != "" && req.ResumeFrom == nil {
		if info, err := os.Stat(req.Cwd); err != nil {
			return protocol.SessionSnapshot{}, &protocol.CheckoutError{Code: protocol.CheckoutErrFolderGone, Message: fmt.Sprintf("directory %q does not exist", req.Cwd)}
		} else if !info.IsDir() {
			return protocol.SessionSnapshot{}, fmt.Errorf("%q is not a directory", req.Cwd)
		}
	}
	return m.create(req, "", false, true)
}

// create is Create; sideChatOf, when set, marks the session as a side chat of that session from its first broadcast on, held to reading with readOnly. withStoredRules adds the rules this host keeps, which a session that goes on with another one's conversation has not been told.
func (m *Manager) create(req protocol.CreateSessionRequest, sideChatOf string, readOnly, withStoredRules bool) (protocol.SessionSnapshot, error) {
	req, err := m.resolveCreateCaller(req)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	startedBy, operation, err := m.starterOf(req)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	profile, err := m.applyProfile(&req)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.inheritFromCaller(&req)
	if req.Config.NoRules {
		req.Config.Rules = nil
	} else if withStoredRules {
		if err := m.addStoredRules(&req); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	}
	hooks := m.lifecycleHooks()
	var createEnv map[string]string
	if hooks != nil {
		env, err := hooks.BeforeCreate(context.Background(), &req)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		createEnv = env
	}
	for _, rule := range req.Config.Rules {
		if strings.TrimSpace(rule.Body) == "" || rule.Version < 1 {
			return protocol.SessionSnapshot{}, errors.New("invalid task rule")
		}
		req.Config.SystemPrompt = strings.TrimSpace(req.Config.SystemPrompt + "\n\n" + ruleBlock(rule))
	}
	if withStoredRules && m.limitConfig().Placement.BuildsElsewhere {
		req.Config.SystemPrompt = strings.TrimSpace(req.Config.SystemPrompt + "\n\n" + buildsElsewhere)
	}
	if !req.Config.NoRules && withStoredRules {
		if idxBlock, err := m.knowledgeIndexFor(req); err != nil {
			return protocol.SessionSnapshot{}, err
		} else if idxBlock != "" {
			req.Config.SystemPrompt = strings.TrimSpace(req.Config.SystemPrompt + "\n\n" + idxBlock)
		}
	}
	providerID := req.Config.Provider
	if providerID == "" {
		return protocol.SessionSnapshot{}, ErrNoProvider
	}
	limits, err := createLimits(req, m.limitConfig())
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if _, ok := m.getRegistry().Get(providerID); !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("unknown provider %q", providerID)
	}
	title := strings.TrimSpace(req.Config.Title)
	if title == "" {
		title = protocol.DeriveSessionTitle(req.Prompt)
	}
	mode := req.Config.Mode
	if mode == "" {
		mode = m.startMode(providerID, req.CallerSessionID)
	} else if req.CallerSessionID != "" {
		mode = m.clampChildMode(req.CallerSessionID, mode)
	}
	requestedProvider := providerID
	requestedModel := req.Config.Model
	chosenModel := req.Config.Model
	chosenThinking := req.Config.ThinkingOption
	overflowed := false
	if req.ResumeFrom == nil {
		providerID, chosenModel, chosenThinking, overflowed = m.selectPoolAccount(providerID, chosenModel, mode, chosenThinking)
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = "se-" + uuid.NewString()[:8]
	} else {
		// Serialize creates claiming the same caller-chosen ID, so two concurrent requests cannot both pass the existence check.
		unlock := m.receipts.lock(sessionID, "\x00create")
		defer unlock()
		if _, exists := m.Get(sessionID); exists {
			return protocol.SessionSnapshot{}, ErrSessionIDConflict
		}
	}
	labels := mergeLabels(req.Config.Labels, map[string]string{startedByLabel: startedBy, startedForLabel: operation, operationLabel: "", protocol.LabelStopped: "", stoppedWithLabel: "", protocol.LabelAutomation: m.startedAutomation(req, startedBy)})
	if overflowed && requestedProvider != providerID {
		labels = mergeLabels(labels, map[string]string{
			protocol.LabelProviderFallbackFrom:  requestedProvider,
			protocol.LabelProviderFallbackModel: requestedModel,
			protocol.LabelProviderFallbackError: "all local subscription accounts exhausted",
		})
	}
	snap := protocol.SessionSnapshot{
		ID:              sessionID,
		WorkspaceID:     req.WorkspaceID,
		Cwd:             req.Cwd,
		Title:           title,
		TitleSource:     titleSourceFor(req.Config),
		Provider:        providerID,
		Model:           chosenModel,
		Mode:            mode,
		ThinkingOption:  chosenThinking,
		Status:          protocol.SessionStatusIdle,
		ParentSessionID: req.Config.ParentSessionID,
		Persistence:     req.ResumeFrom,
		Labels:          labels,
		Rules:           append([]protocol.AppliedRule(nil), req.Config.Rules...),
		ProfileID:       profile.ID,
		ProfileName:     profile.Name,
		Epoch:           1,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
		SideChatOf:      sideChatOf,
		ReadOnly:        readOnly,
		Limits:          limits,
	}
	if req.ResumeFrom == nil {
		// What a conversation from elsewhere took before is not known.
		snap.Work = &protocol.SessionWork{}
	}
	snap.ProviderOptions = req.Config.ProviderOptions
	saved, err := m.store.SaveSession(snap)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if err := m.saveLaunchConfig(saved.ID, req.Config); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la := &liveSession{
		snap:            saved,
		systemPrompt:    req.Config.SystemPrompt,
		env:             copyStringMap(req.Config.Env),
		permWaiters:     make(map[string]answerWaiter[protocol.PermissionResponseRequest]),
		questionWaiters: make(map[string]answerWaiter[protocol.QuestionAnswerRequest]),
		createEnv:       createEnv,
	}
	m.mu.Lock()
	m.sessions[saved.ID] = la
	m.updates.created(saved.ID)
	// A stop from here on finds the session.
	stopped := startedBy != "" && m.starterStopped(startedBy, operation)
	m.mu.Unlock()
	if stopped {
		if err := m.Delete(saved.ID); err != nil {
			log.Printf("session %s: remove it unused: %v", saved.ID, err)
		}
		return protocol.SessionSnapshot{}, errSenderStopped
	}

	// When importing/resuming a historical provider session, hydrate its full disk transcript
	// into the session's SQLite timeline so users immediately see past messages & tool calls.
	if req.ResumeFrom != nil && req.ResumeFrom.ProviderSessionID != "" {
		if prov, ok := m.getRegistry().Get(providerID); ok {
			if hr, ok := prov.(providers.HistoryReader); ok {
				hctx, cancel := context.WithTimeout(context.Background(), historyReadTimeout)
				histItems, herr := hr.ReadSessionHistory(hctx, req.ResumeFrom.ProviderSessionID, req.Cwd)
				cancel()
				if errors.Is(herr, providers.ErrNoSuchConversation) {
					// An empty session would only fail with its first message.
					if err := m.Delete(saved.ID); err != nil {
						log.Printf("session %s: remove it unused: %v", saved.ID, err)
					}
					return protocol.SessionSnapshot{}, fmt.Errorf("%s session %q cannot be imported: %w", providerID, req.ResumeFrom.ProviderSessionID, herr)
				}
				if herr != nil {
					log.Printf("session %s: read history of %s session %s: %v", saved.ID, providerID, req.ResumeFrom.ProviderSessionID, herr)
				}
				if herr == nil && len(histItems) > 0 {
					histItems = maskHistory(m.redactorFor(saved), histItems)
					if rows, err := m.store.AppendTimelineRows(saved.ID, saved.Epoch, histItems); err == nil && len(rows) > 0 {
						saved.LastSequence = rows[len(rows)-1].Sequence
					} else if err != nil {
						for _, item := range histItems {
							if row, aerr := m.store.AppendTimelineRow(saved.ID, saved.Epoch, item); aerr == nil {
								saved.LastSequence = row.Sequence
							}
						}
					}
					// The session is listed already, so it may have changed while its history was read.
					la.mu.Lock()
					la.snap.LastSequence = max(la.snap.LastSequence, saved.LastSequence)
					if updated, err := m.saveLocked(la); err == nil {
						la.snap = updated
					}
					saved = la.snap
					la.mu.Unlock()
				}
			}
		}
	}

	m.broadcastUpdate(saved)
	subID := ""
	if req.NotifyOnFinish && req.CallerSessionID != "" {
		subID = m.SubscribeFinish(req.CallerSessionID, saved.ID)
	}
	if hooks != nil {
		hooks.AfterCreate(saved)
	}
	if req.Config.ModeDropped && !asksFirst(saved.Mode) {
		// Whoever wanted to approve each step has to learn that nobody will be asked.
		text := fmt.Sprintf("This session runs in the mode %s. The app or kaji command that started it is too old to ask for approvals. To approve each step, change the mode of the session, or update the app or command; a command then starts with --mode %s.", saved.Mode, protocol.SessionModeSupervised)
		if err := m.Note(saved.ID, protocol.TimelineItem{Severity: protocol.SeverityWarning, Text: text}); err != nil {
			log.Printf("session %s: say that it does not ask: %v", saved.ID, err)
		}
		saved, _ = m.Get(saved.ID)
	}

	if strings.TrimSpace(req.Prompt) != "" {
		if _, err := m.SendFirstPrompt(protocol.SendSessionMessageRequest{
			SessionID:        saved.ID,
			Text:             req.Prompt,
			Attachments:      req.Attachments,
			TurnStallMinutes: req.TurnStallMinutes,
		}); err != nil {
			if subID != "" {
				m.dropSubscription(subID)
			}
			return saved, err
		}
		saved, _ = m.Get(saved.ID)
	}
	return saved, nil
}

// sendMessage delivers a prompt without the queue/steer/interrupt routing of Deliver. A ClientMessageID makes the send idempotent and becomes the user row ID; a non-nil src marks a prompt sent by another session or by the daemon.
func (m *Manager) sendMessage(req protocol.SendSessionMessageRequest, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	return m.withReceipt(req, func(messageID string) (protocol.SessionSnapshot, error) {
		return m.deliverMessage(req, messageID, src)
	})
}

// deliverMessage records and dispatches one prompt, or queues it if the session is running; userMessageID, when set, is used as the user row ID (and kept on the queued entry until dispatch). A non-nil src marks a prompt sent by another session or by the daemon.
func (m *Manager) deliverMessage(req protocol.SendSessionMessageRequest, userMessageID string, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	return m.deliverPrompt(req, userMessageID, src, false)
}

// deliverPrompt is deliverMessage; queued marks a prompt taken off the session's queue, which session.turn.before reports as such.
func (m *Manager) deliverPrompt(req protocol.SendSessionMessageRequest, userMessageID string, src *protocol.SessionMessageSource, queued bool) (protocol.SessionSnapshot, error) {
	req.Attachments = m.resolveContextAttachments(req.SessionID, req.Attachments)
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if req.TurnStallMinutes != nil {
		if err := protocol.ValidateTurnStallMinutes(*req.TurnStallMinutes); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	}
	if fn := m.comeBack.Load(); fn != nil {
		la.mu.Lock()
		snap := la.snap
		la.mu.Unlock()
		if snap.Archived && snap.Finish != nil && snap.Finish.AutoArchived {
			(*fn)(snap)
		}
	}
	limitCfg := m.limitConfig()
	about := m.operationBehind(src)
	behind := m.automationBehind(src)
	var proactiveSwitch *proactivePoolSwitch
	if limitCfg.AccountPool && (src == nil || src.Kind != protocol.SessionMessageKindModelBackup && src.Kind != protocol.SessionMessageKindUsageResume && !isCompactionSource(src)) {
		proactiveSwitch = m.planProactivePoolSwitch(la)
	}
	defer m.beginStart()()

	la.mu.Lock()
	if la.deleted {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	if la.snap.Status == protocol.SessionStatusClosed {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errors.New("session is closed")
	}
	if err := movePromptErrLocked(la); err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	if src != nil && src.Kind == protocol.SessionMessageKindGoal && !la.goalTurnReadyLocked() {
		// The goal was paused or cleared, or other work started, after continueGoal checked; that work's end sends the goal turn instead.
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	if m.swarmGoOnStale(req.SessionID, userMessageID, src, queued) {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	if src != nil && src.Kind == protocol.SessionMessageKindPlugin {
		// The session may have taken other work since the plugin asked to continue it.
		if reason := la.pluginContinueBlockedLocked(src.Title); reason != "" {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, fmt.Errorf("plugin %s cannot continue the session: %s", src.Title, reason)
		}
	}
	automation := la.automationOfLocked(src, req.SentFor, req.Automation, behind)
	if m.stops.has(req.SessionID) && src != nil && (src.Kind == protocol.SessionMessageKindChecks || src.Kind == protocol.SessionMessageKindPolicy || src.Kind == protocol.SessionMessageKindRecheck || src.Kind == protocol.SessionMessageKindPlugin) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, ErrStopped
	}
	if src != nil && src.Kind == protocol.SessionMessageKindChecks && (!la.checksReadyLocked() || m.turnsHeldLocked(la) || m.holdLocked(la, limitCfg, automation) != nil) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errChecksNotReady
	}
	if src != nil && src.Kind == protocol.SessionMessageKindPolicy && (!la.routineOnlyLocked() || m.turnsHeldLocked(la) || m.holdLocked(la, limitCfg, automation) != nil) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errNothingRoutine
	}
	if src != nil && src.Kind == protocol.SessionMessageKindRecheck && (la.recheckSinceLocked() == nil || m.turnsHeldLocked(la) || m.holdLocked(la, limitCfg, automation) != nil) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errNothingToRecheck
	}
	if !queued {
		if m.senderStoppedLocked(la, src, req.SentFor) {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, errSenderStopped
		}
		m.arriveLocked(la, src, req.SentFor, about)
	}
	la.continueGuard.observe(src)
	held := m.turnsHeldLocked(la)
	if held && src != nil && src.Kind == protocol.SessionMessageKindGoal {
		// The goal turn is not queued as a prompt: the end of the hold continues the goal, and a restart pauses it.
		m.noteHeldLocked(la)
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	limitHold := m.holdLocked(la, limitCfg, automation)
	if limitHold != nil && src != nil && src.Kind == protocol.SessionMessageKindGoal {
		// A goal turn is not queued behind a cost cap or budget; the goal continues once the limit is raised. A cap lowered in settings holds the goal without a turn ending in it, so the stop is recorded here then.
		stop := holdTurnLocked(la, limitHold, "")
		if stop == nil {
			snap := la.snap
			la.mu.Unlock()
			return snap, nil
		}
		markHeldAttention(&la.snap, stop, time.Now().UTC())
		saved, _ := m.saveLocked(la)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		m.recordLimitRow(la, limitStopItem(*stop))
		return saved, nil
	}
	m.followMessage(req, src)
	// A message withdraws a move the session proposed.
	la.snap.MoveProposal = nil
	if f := la.snap.Finish; la.snap.Archived && f != nil && f.AutoArchived {
		// The daemon archived the session because it was finished, which it no longer is.
		la.snap.Archived = false
		defer m.archiveSideChats(protocol.SessionSnapshot{ID: la.snap.ID})
	}
	// A prompt sent while a rewind is in progress waits in the queue, so it runs against the rewound session; so does one sent while a restart hold is in effect, or to a session held at its cost cap or budget until the limit is raised.
	busy := la.rewinding || la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing
	// So does whatever would start a session that the user stopped, until somebody speaks to it.
	if held || busy || limitHold != nil || m.waitsForUserLocked(la, src, queued) {
		if held && !busy {
			// Only a prompt the hold kept from starting is recorded; one queued behind a running turn or a rewind is recorded when that ends under the hold (finishTurn, endRewind).
			m.noteHeldLocked(la)
		}
		queuedMessage := protocol.QueuedMessage{
			ID:               "q-" + uuid.NewString()[:8],
			Text:             req.Text,
			Attachments:      req.Attachments,
			CreatedAt:        time.Now().UTC(),
			ClientMessageID:  userMessageID,
			Source:           src,
			TurnStallMinutes: req.TurnStallMinutes,
			Spoken:           req.Spoken,
			SentFor:          req.SentFor,
			GoOn:             req.GoOn,
			Automation:       automation,
		}
		if answersNeeds(src, req.SentFor) {
			// The answer is given, also when the running turn takes long to end and the session reads it only then.
			la.snap.Progress = la.snap.Progress.Answered()
		}
		if isCompactionSource(src) {
			// A compaction runs right after the running turn, ahead of queued prompts, and once however often it is asked for; one already running answers the request.
			if !strings.HasPrefix(la.snap.ActiveTurnID, compactTurnPrefix) && (len(la.snap.QueuedMessages) == 0 || !isCompactionSource(la.snap.QueuedMessages[0].Source)) {
				la.snap.QueuedMessages = append([]protocol.QueuedMessage{queuedMessage}, la.snap.QueuedMessages...)
			}
		} else if queued {
			// It was taken from the front of the queue and could not start after all.
			la.queueFirstLocked(queuedMessage)
		} else {
			la.snap.QueuedMessages = append(la.snap.QueuedMessages, queuedMessage)
		}
		var stop *protocol.TurnLimit
		if limitHold != nil && !busy {
			if stop = holdTurnLocked(la, limitHold, ""); stop != nil {
				markHeldAttention(&la.snap, stop, time.Now().UTC())
			}
		}
		saved, _ := m.saveLocked(la)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		if stop != nil {
			m.recordLimitRow(la, limitStopItem(*stop))
		}
		return saved, nil
	}

	stopped := queued && la.stopHandover
	if stopped {
		la.stopHandover = false
	}
	if isCompactionSource(src) {
		return m.startCompactionLocked(la, req.Text, src.Event, stopped)
	}

	proactiveFrom, proactiveResumed := "", false
	if proactiveSwitch != nil && la.snap.Provider == proactiveSwitch.from && la.snap.Model == proactiveSwitch.fromModel {
		proactiveFrom = la.snap.Provider
		fromModel := protocol.BackupModel{Provider: la.snap.Provider, Model: la.snap.Model}
		la.snap.Provider, la.snap.Model, la.snap.ThinkingOption = proactiveSwitch.to.Provider, proactiveSwitch.to.Model, proactiveSwitch.thinking
		proactiveResumed = m.applyProviderSwitchLocked(la, proactiveFrom, proactiveSwitch.budget)
		if proactiveSwitch.overflow {
			setProviderFallbackLabelsLocked(la, fromModel, proactiveSwitch.to.Provider, "all local subscription accounts exhausted")
		} else {
			m.pool.markUsed(la.snap.Provider)
		}
	}

	if src == nil && !req.GoOn && protocol.IsDefaultSessionTitle(la.snap.Title) && !la.snap.UserTitled() {
		la.snap.Title = promptTitle(req.Text, req.Attachments)
	}
	turnID := "turn-" + uuid.NewString()[:8]
	if la.compact.resendPending {
		la.compact.retryTurnID = turnID
		la.compact.resendPending = false
	}
	la.compact.settles = nil
	if src == nil || src.Kind != protocol.SessionMessageKindModelBackup {
		la.backup = backupState{}
	}
	budgetNote, waive := la.beginTurnLimitsLocked()
	stopNote := ""
	if !stopped {
		stopNote = m.takeWorkLocked(la, turnID, src, req.SentFor, about)
	}
	if la.snap.Labels[protocol.LabelAutomation] != automation {
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{protocol.LabelAutomation: automation})
	}
	source := la.turnSourceLocked(src, queued)
	la.beginTurnUsageLocked()
	goalRow := la.beginGoalTurnLocked(turnID, src)
	if g := la.snap.Goal; src == nil && g != nil && g.RunID != turnID {
		la.forgiveGoalChecksLocked()
	}
	la.snap.Status = protocol.SessionStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.endRelocationLocked()
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.LastError = ""
	la.resumeProgressLocked(src, req.SentFor)
	if preview := protocol.PreviewText(req.Text); src == nil && !req.GoOn && preview != "" {
		la.snap.LastUserText = preview
	}
	la.snap.AttentionRequired = false
	la.snap.AttentionReason = ""
	la.snap.AttentionTimestamp = nil
	la.promptSpoken, la.snap.TurnStallMinutes = req.Spoken, req.TurnStallMinutes
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	if stopped {
		m.markStoppedLocked(la)
		cancel()
	}
	snap := la.snap
	m.swarmTurnBegan(snap.ID)
	la.mu.Unlock()

	if proactiveFrom != "" {
		m.finishProviderSwitch(snap, proactiveFrom, proactiveResumed)
		snap, _ = m.Get(snap.ID)
	}

	cpRef := m.beginTurnCheckpoint(la, snap.ID, snap.Cwd, turnID)
	if userMessageID == "" {
		userMessageID = "msg-" + uuid.NewString()[:8]
	}
	item := protocol.TimelineItem{
		Type:          protocol.TimelineUserMessage,
		ID:            userMessageID,
		TurnID:        turnID,
		Text:          req.Text,
		Attachments:   req.Attachments,
		CheckpointRef: cpRef,
		GoOn:          req.GoOn && src == nil,
		SentFor:       req.SentFor,
	}
	in := turnInput{text: req.Text, attachments: req.Attachments, source: source}
	switch {
	case src != nil && src.Kind == protocol.SessionMessageKindUsageResume:
		item = usageResumedItem(item, src)
	case src != nil && src.Kind == protocol.SessionMessageKindGoal:
		item = goalTurnItem(item, goalRow)
		in = goalTurnInput(in, req.Text)
	case src != nil && src.Kind == protocol.SessionMessageKindPlugin:
		item = sourcedMessageItem(item, src)
	case src != nil && src.Kind == protocol.SessionMessageKindModelBackup && src.Handover != nil:
		item = handoverItem(item, src, currentModel(&snap))
		if goalRow != nil {
			in = goalTurnInput(in, req.Text)
		}
	case src != nil && src.Kind == protocol.SessionMessageKindCompactRetry:
		// The prompt whose turn overflowed the context window is sent again as it was.
	case src != nil:
		item = sourcedMessageItem(item, src)
		messageID := item.ID
		in.frame = func(text string) string { return formatSessionMessage(messageID, src, text) }
	}
	if req.Spoken {
		in.text = spokenPrompt(in.text)
	}
	if budgetNote != "" {
		// The note reaches the model only; the conversation shows the prompt as sent.
		in.text += "\n\n" + budgetNote
	}
	if stopNote != "" {
		in.text += "\n\n" + stopNote
	}
	userRow, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item)
	if err == nil {
		m.notePromptRow(la, userRow)
		la.mu.Lock()
		la.snap.LastSequence = userRow.Sequence
		saved, _ := m.saveLocked(la)
		la.snap = saved
		snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: snap.ID,
			TurnID:    turnID,
			Row:       &userRow,
			Timestamp: userRow.Timestamp,
		})
	}

	m.watchTurn(la, snap.ID, turnID, req.TurnStallMinutes)
	m.watchTurnLimits(la, snap, turnID, waive, limitCfg)
	over := m.beginRun()
	go func() {
		defer over()
		m.executeTurn(ctx, la, turnID, in)
	}()
	return snap, nil
}

// Steer sends a live mid-turn steering instruction to a running session (e.g. Codex turn/steer). A message the running turn cannot take waits first in the queue. If the session is currently idle, it falls back cleanly to SendMessage. A ClientMessageID makes the steer idempotent.
func (m *Manager) Steer(req protocol.SteerSessionRequest) (protocol.SessionSnapshot, error) {
	msg := protocol.SendSessionMessageRequest{SessionID: req.SessionID, Text: req.Text, ClientMessageID: req.ClientMessageID}
	return m.withReceipt(msg, func(messageID string) (protocol.SessionSnapshot, error) { return m.steer(msg, messageID, nil) })
}

// steer is Steer for a whole request, without the receipt. A messageID names the message wherever it ends up: its row, its place in the queue or its own turn. The stall limit applies when the message waits in the queue. A running turn takes text only, so a message with attachments always waits.
func (m *Manager) steer(req protocol.SendSessionMessageRequest, messageID string, src *protocol.SessionMessageSource) (protocol.SessionSnapshot, error) {
	sessionID, text := req.SessionID, strings.TrimSpace(req.Text)
	if text == "" && len(req.Attachments) == 0 {
		return protocol.SessionSnapshot{}, errors.New("steer text is required")
	}
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	about, behind := m.operationBehind(src), m.automationBehind(src)
	la.steerRowMu.Lock()
	la.mu.Lock()
	if la.deleted || la.snap.Status != protocol.SessionStatusRunning && la.snap.Status != protocol.SessionStatusInitializing {
		la.mu.Unlock()
		la.steerRowMu.Unlock()
		req.Text = text
		return m.deliverMessage(req, messageID, src)
	}
	defer la.steerRowMu.Unlock()
	if m.senderStoppedLocked(la, src, req.SentFor) {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, errSenderStopped
	}

	m.followMessage(req, src)
	la.snap.MoveProposal = nil
	la.resumeProgressLocked(src, req.SentFor)
	m.arriveLocked(la, src, req.SentFor, about)
	msg := protocol.QueuedMessage{
		ID:               "q-" + uuid.NewString()[:8],
		Text:             text,
		Attachments:      req.Attachments,
		CreatedAt:        time.Now().UTC(),
		ClientMessageID:  messageID,
		Source:           src,
		TurnStallMinutes: req.TurnStallMinutes,
		Spoken:           req.Spoken,
		SentFor:          req.SentFor,
		GoOn:             req.GoOn,
		Automation:       la.automationOfLocked(src, req.SentFor, req.Automation, behind),
	}
	if la.steerCh == nil || len(la.steerCh) == cap(la.steerCh) || len(req.Attachments) > 0 {
		la.queueSteerLocked(msg)
		saved, _ := m.saveLocked(la)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		return saved, nil
	}

	// The lock is held until the message is in the channel, so the turn cannot end in between, and only this function writes to it, so there is room.
	item := protocol.TimelineItem{
		Type:    protocol.TimelineUserMessage,
		ID:      "steer-" + cmp.Or(messageID, uuid.NewString()[:8]),
		TurnID:  la.snap.ActiveTurnID,
		Text:    steerRowPrefix + text,
		SentFor: req.SentFor,
	}
	if src != nil {
		item.Text = text
		item = sourcedMessageItem(item, src)
		text = formatSessionMessage(item.ID, src, text)
	}
	if req.Spoken {
		text = spokenPrompt(text)
	}
	row, err := m.store.AppendTimelineRow(la.snap.ID, la.snap.Epoch, item)
	if err == nil {
		la.snap.LastSequence = row.Sequence
		saved, _ := m.saveLocked(la)
		la.snap = saved
	}
	la.steered = append(la.steered, steeredMessage{sent: text, msg: msg, row: row})
	la.steerCh <- text
	snap := la.snap
	la.mu.Unlock()
	if err == nil {
		m.broadcastUpdate(snap)
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: snap.ID,
			TurnID:    snap.ActiveTurnID,
			Row:       &row,
			Timestamp: row.Timestamp,
		})
	}
	return snap, nil
}

// folderPatience is how long a turn waits for its folder to open before it ends and says so.
var folderPatience = 15 * time.Second

func (m *Manager) executeTurn(ctx context.Context, la *liveSession, turnID string, in turnInput) {
	la.mu.Lock()
	cwd := la.snap.Cwd
	la.mu.Unlock()
	// The hooks and the agent would wait in a folder that does not open, without a word to anybody.
	if err := heldfolder.Check(ctx, cwd, folderPatience); err != nil {
		m.finishTurn(la, turnID, nil, err)
		return
	}
	hooks := m.lifecycleHooks()
	prompt, ok := m.hookTurnPrompt(ctx, la, turnID, in, hooks)
	if !ok {
		return
	}
	la.mu.Lock()
	la.turnStartedAt = time.Now().UTC()
	snap := la.snap
	sysPrompt := la.systemPrompt
	sessionEnv := la.env
	var ended []string
	whereToBuild := ""
	if !strings.HasPrefix(prompt, "/") {
		whereToBuild = m.whereToBuildLocked(la)
		// A command of the agent has to stand first, so the turn after it is told. The end of the turn saves that it was.
		ended, la.snap.EndedWork = la.snap.EndedWork, nil
	}
	handoff := la.pendingHandoff
	lazyFork := la.lazyForkHandoff
	if handoff != "" {
		// The handoff stays pending until finishTurn sees the provider took it.
		la.handoffInFlight = handoff
	}
	la.mu.Unlock()

	if handoff == "" && lazyFork != nil {
		if rows, err := m.activeTimelineUpTo(snap.ID, lazyFork.maxSeq); err == nil {
			budget := m.handoffBudgetTokens(snap.Provider, snap.Model)
			built := chatHistoryHandoff(snap.ID, budget, rows, chatHistoryForked, 0, lazyFork.sourceTitle, lazyFork.sourceCwd)
			la.mu.Lock()
			if la.lazyForkHandoff == lazyFork {
				la.lazyForkHandoff = nil
				la.pendingHandoff = built
				la.handoffInFlight = built
				handoff = built
				if built == "" {
					m.setPendingHandoffLocked(la, "")
				}
			}
			la.mu.Unlock()
		}
	}

	effectivePrompt := whereToBuild + providers.EndedWorkNote(ended) + prompt
	if handoff != "" {
		effectivePrompt = handoff + effectivePrompt
	}

	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTurnStarted,
		SessionID: snap.ID,
		TurnID:    turnID,
		Timestamp: time.Now().UTC(),
	})

	prov, ok := m.getRegistry().Get(snap.Provider)
	if !ok {
		m.finishTurn(la, turnID, nil, fmt.Errorf("provider %q unavailable", snap.Provider))
		return
	}

	sink := m.newSink(la, snap, turnID)

	steerCh, stopSteering := m.openSteering(la, snap.Provider, nil)
	defer stopSteering()

	turnReq := m.turnRequest(la, snap, sysPrompt, sessionEnv, turnID, sink)
	turnReq.Prompt = effectivePrompt
	turnReq.Attachments = in.attachments
	turnReq.SteerCh = steerCh

	launch, lerr := m.openLaunch(ctx, la, snap, prov)
	if lerr != nil {
		m.finishTurn(la, turnID, nil, lerr)
		return
	}
	applyOpenLaunch(&turnReq, launch)

	m.tellMcpProblems(la, sink, snap)
	la.mu.Lock()
	la.promptedTurnID = turnID
	la.mu.Unlock()
	startedAt := time.Now()
	res, err := m.runProviderTurn(ctx, la, prov, turnReq, sink)
	m.endTurn(ctx, la, snap, sink, startedAt, res, err, hooks)
}

// openSteering lets messages reach the running turn of providerID through the returned channel until stop is called; the channel is nil when the provider takes none. rows are the ones a resumed turn already has.
func (m *Manager) openSteering(la *liveSession, providerID string, rows []protocol.TimelineRow) (ch <-chan string, stop func()) {
	if !m.providerCanSteer(providerID) {
		return nil, func() {}
	}
	var steered []steeredMessage
	for _, r := range rows {
		if !isSteerRow(r.Item) {
			continue
		}
		if text, ok := strings.CutPrefix(r.Item.Text, steerRowPrefix); ok {
			steered = append(steered, steeredMessage{sent: text, msg: protocol.QueuedMessage{Text: text, CreatedAt: r.Timestamp}, row: r})
		} else if d := r.Item.Detail; d != nil {
			// The row may hold a shortened body, so the texts stay empty and requeueSteersLocked reads them from the message itself.
			src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: d.SubAgentID, Title: d.Description}
			if src.Title == src.SessionID {
				src.Title = ""
			}
			steered = append(steered, steeredMessage{msg: protocol.QueuedMessage{CreatedAt: r.Timestamp, Source: src}, row: r})
		}
	}
	steerCh := make(chan string, 8)
	la.mu.Lock()
	la.steerCh = steerCh
	la.steered = steered
	la.mu.Unlock()
	return steerCh, func() {
		la.mu.Lock()
		if la.steerCh == steerCh {
			la.steerCh = nil
		}
		la.mu.Unlock()
	}
}

// spokenPrompt tells the agent that the user said text in a voice call, which reads its answer aloud. The words stay first, and the timeline shows them alone.
func spokenPrompt(text string) string {
	return text + "\n\n" + providers.VoiceCallTag + "The user said this in a voice call and hears your reply read aloud. The words come from speech recognition, so names may be misspelled; ask when the meaning is unclear. Answer in the user's language, in one to three short spoken sentences, without markdown, code, lists or links. Before longer work say in one sentence what you will do, and say the result when it is done.</kaji-voice-call>"
}

// steerRowPrefix starts the timeline text of a message the user sent into a running turn.
const steerRowPrefix = "[Steer] "

// steeredMessage is a message handed to the running turn: the text the provider got, the message to queue again when it did not take it, and the row that shows it. The texts are empty for another session's message to a turn that outlived a daemon restart; its row ID identifies it.
type steeredMessage struct {
	sent string
	msg  protocol.QueuedMessage
	row  protocol.TimelineRow
}

// queueFirstLocked puts msgs ahead of the queued prompts, but behind a compaction with the prompt it sends again, and behind the message the turn was interrupted for. Caller holds la.mu.
func (la *liveSession) queueFirstLocked(msgs ...protocol.QueuedMessage) {
	q, at := la.snap.QueuedMessages, la.firstInLineLocked()
	la.snap.QueuedMessages = slices.Concat(q[:at], msgs, q[at:])
}

// queueSteerLocked puts msg, which was meant for the running turn, where queueFirstLocked does, but behind the messages before it that were meant for a turn too. Caller holds la.mu.
func (la *liveSession) queueSteerLocked(msg protocol.QueuedMessage) {
	q, at := la.snap.QueuedMessages, la.firstInLineLocked()
	for at < len(q) && slices.Contains(la.waitingSteers, q[at].ID) {
		at++
	}
	la.snap.QueuedMessages = slices.Concat(q[:at], []protocol.QueuedMessage{msg}, q[at:])
	la.waitingSteers = append(slices.DeleteFunc(la.waitingSteers, func(id string) bool { return queueIndex(q, id) < 0 }), msg.ID)
}

// firstInLineLocked is the place queueFirstLocked puts messages at. Caller holds la.mu.
func (la *liveSession) firstInLineLocked() int {
	q := la.snap.QueuedMessages
	at := 0
	for at < len(q) && q[at].Source != nil && (q[at].Source.Kind == protocol.SessionMessageKindCompaction || q[at].Source.Kind == protocol.SessionMessageKindCompactRetry || q[at].Source.Kind == protocol.SessionMessageKindModelBackup) {
		at++
	}
	if at == 0 && len(q) > 0 && la.dispatchAfterCancel {
		at = 1
	}
	return at
}

// closeSteeringLocked ends the steering of the running turn and returns the messages nobody read. Caller holds la.mu.
func (la *liveSession) closeSteeringLocked() (unread []string) {
	ch := la.steerCh
	la.steerCh = nil
	for {
		select {
		case text := <-ch:
			unread = append(unread, text)
		default:
			return unread
		}
	}
}

// requeueSteersLocked queues messages that did not reach their turn ahead of the other prompts and retires the rows that showed them as delivered. The caller holds la.mu, saves la.snap, and broadcasts the returned rows once it released the lock.
func (m *Manager) requeueSteersLocked(la *liveSession, undelivered []string) (retired []protocol.TimelineRow) {
	var msgs []protocol.QueuedMessage
	for _, text := range undelivered {
		msg := protocol.QueuedMessage{Text: text, CreatedAt: time.Now().UTC()}
		body, rowID := splitSessionMessage(text)
		if i := slices.IndexFunc(la.steered, func(s steeredMessage) bool {
			return s.sent == text || s.sent == "" && s.row.Item.ID == rowID
		}); i >= 0 {
			row := la.steered[i].row
			msg = la.steered[i].msg
			if msg.Text == "" {
				msg.Text = body
			}
			la.steered = slices.Delete(la.steered, i, i+1)
			if row.Sequence > 0 && m.store.RetireTimelineRow(la.snap.ID, row.Sequence) == nil {
				m.invalidateTimelineView(la.snap.ID)
				row.Retired = true
				retired = append(retired, row)
			}
		}
		msg.ID = "q-" + uuid.NewString()[:8]
		msgs = append(msgs, msg)
	}
	if len(msgs) > 0 {
		la.queueFirstLocked(msgs...)
	}
	return retired
}

func (m *Manager) broadcastRetired(la *liveSession, rows []protocol.TimelineRow) {
	if len(rows) == 0 {
		return
	}
	la.steerRowMu.Lock()
	defer la.steerRowMu.Unlock()
	for _, row := range rows {
		m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: row.SessionID, TurnID: row.Item.TurnID, Row: &row, Timestamp: time.Now().UTC()})
	}
}

// requeueLateSteers queues the messages in undelivered of a turn that does not settle here: it goes on without this daemon, or it was settled before its provider returned.
func (m *Manager) requeueLateSteers(la *liveSession, undelivered []string) {
	if len(undelivered) == 0 {
		return
	}
	la.mu.Lock()
	if la.deleted {
		la.mu.Unlock()
		return
	}
	retired := m.requeueSteersLocked(la, undelivered)
	saved, _ := m.saveLocked(la)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastRetired(la, retired)
	m.broadcastUpdate(saved)
}

// newSink returns the sink that stores and streams the output of turn turnID.
func (m *Manager) newSink(la *liveSession, snap protocol.SessionSnapshot, turnID string) *managerSink {
	calls := m.limitConfig().TurnRepeatCalls
	s := &managerSink{
		mgr:       m,
		la:        la,
		sessionID: snap.ID,
		epoch:     snap.Epoch,
		turnID:    turnID,
		tools:     make(map[string]*protocol.TimelineRow),
		red:       m.redactorFor(snap),
		repeat:    repeatGuard{max: calls},
		thinking:  thinkingGuard{off: calls <= 0},
		calls:     new(atomic.Int64),
	}
	if turnID != "" {
		la.mu.Lock()
		la.sink, la.usage.calls = s, s.calls
		la.mu.Unlock()
	}
	return s
}

// endTurn settles a turn its provider returned from. ctx is that of the turn.
func (m *Manager) endTurn(ctx context.Context, la *liveSession, snap protocol.SessionSnapshot, sink *managerSink, startedAt time.Time, res providers.TurnResult, err error, hooks LifecycleHooks) {
	turnID := sink.turnID
	if m.leaveCutTurn(la, sink, res, err) {
		return
	}
	if errors.Is(err, providers.ErrTurnDetached) {
		sink.leave()
		la.mu.Lock()
		unread := la.closeSteeringLocked()
		if la.abortedTurnID == turnID && la.snap.Labels[resumeOnStartupLabel] != "" {
			// The user stopped it right before the daemon closed. Should it not go on in a worker, nobody wants it back.
			la.dropResumeMarkLocked()
			if saved, err := m.store.SaveSession(la.snap); err == nil {
				la.snap = saved
			}
		}
		la.mu.Unlock()
		m.requeueLateSteers(la, append(res.Undelivered, unread...))
		m.leaveTurn(snap.ID, turnID)
		return
	}
	sink.finalize(time.Since(startedAt).Milliseconds(), cmp.Or(res.Model, snap.Model, snap.Provider), res.Usage)
	if err == nil && m.checkGoal(ctx, la, turnID, &res) {
		return
	}
	m.finishTurn(la, turnID, &res, err)
	res.Settled()
	if hooks != nil {
		final, _ := m.Get(snap.ID)
		hooks.TurnFinished(final, turnID, turnOutcome(turnErrAfterStall(la, turnID, err)))
	}
	m.releaseArchived(la)
}

// SetAgentIdleRelease sets where the time is read from that an agent's process may stay without work; each turn takes the value of its start along.
func (m *Manager) SetAgentIdleRelease(fn func() time.Duration) { m.agentIdle.Store(&fn) }

// SetDisabledSkills sets where the names of the skills are read from that a session in a folder does without.
func (m *Manager) SetDisabledSkills(fn func(cwd string) []string) { m.disabledSkills.Store(&fn) }

// SetComeBack sets what runs before a message wakes a session that the daemon archived by itself, whose folder can be gone. It is called without a lock and may unarchive the session.
func (m *Manager) SetComeBack(fn func(protocol.SessionSnapshot)) { m.comeBack.Store(&fn) }

// turnRequest builds the provider request of turn turnID from the session's settings, with permission and question prompts routed through sink; the caller adds the prompt.
func (m *Manager) turnRequest(la *liveSession, snap protocol.SessionSnapshot, sysPrompt string, sessionEnv map[string]string, turnID string, sink *managerSink) providers.TurnRequest {
	dirs := m.foldersOf(snap)
	if folders := protocol.WorkspaceFoldersPrompt(dirs); folders != "" {
		sysPrompt = strings.TrimSpace(sysPrompt + "\n\n" + folders)
	}
	env := mergeTurnEnv(m.withSecretEnv(snap.WorkspaceID, m.withWorktreeEnv(snap.WorkspaceID, sessionEnv)), turnEnv(snap))
	if dir := m.openStateDir(snap.WorkspaceID, snap.ID); dir != "" {
		env[EnvStateDir] = dir
		if !snap.ReadOnly {
			sysPrompt = strings.TrimSpace(sysPrompt + "\n\n" + stateDirPrompt)
			// A sandbox that writes only to the workspace has to let the sign-in be saved.
			dirs = append(slices.Clip(dirs), dir)
		}
	}
	req := providers.TurnRequest{
		SessionID:      snap.ID,
		TurnID:         turnID,
		Cwd:            snap.Cwd,
		ExtraDirs:      dirs,
		Model:          snap.Model,
		Mode:           snap.Mode,
		ThinkingOption: snap.ThinkingOption,
		SystemPrompt:   sysPrompt,
		McpServers:     m.turnMcpServers(snap),
		Env:            env,
		Resume:         snap.Persistence,
		Options:        snap.ProviderOptions,
		Background:     &sessionReporter{m: m, sessionID: snap.ID, provider: snap.Provider},
		Pictures:       m.Pictures(snap.ID),
		// Studio stops its assignments when the daemon restarts, so their turns must not go on without it.
		Detachable: snap.Labels["kaji.bot_role"] != "studio",
		ReadOnly:   snap.ReadOnly,
	}
	if fn := m.agentIdle.Load(); fn != nil {
		req.IdleRelease = (*fn)()
	}
	if fn := m.disabledSkills.Load(); fn != nil {
		req.DisabledSkills = (*fn)(snap.Cwd)
	}
	if snap.ReadOnly {
		req.SystemPrompt = strings.TrimSpace(readOnlyInstructions + "\n\n" + sysPrompt)
	}
	// Ephemeral read-only Look Around scans run unattended and must never block waiting
	// for interactive permission or question clicks on a hidden session.
	if snap.Labels != nil && snap.Labels["kaji.bot_role"] == "look_around" {
		req.AskPermissionResponse = func(_ context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
			return m.lookAroundPermissionDecision(snap, permReq), nil
		}
		req.AskPermission = func(_ context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return m.lookAroundPermissionDecision(snap, permReq).Decision, nil
		}
		m.withToolHooks(&req, snap.Provider, sink)
		return req
	}
	req.AskPermission = func(pctx context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		resp, err := m.requestPermission(pctx, la, sink, snap.Mode, permReq)
		return resp.Decision, err
	}
	req.AskPermissionResponse = func(pctx context.Context, permReq protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
		return m.requestPermission(pctx, la, sink, snap.Mode, permReq)
	}
	req.AskQuestion = func(qctx context.Context, qReq protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
		return m.requestQuestion(qctx, la, sink, qReq)
	}
	m.withToolHooks(&req, snap.Provider, sink)
	return req
}

// askedAt is when the requests a session waits for were made, by their ID.
func askedAt(a protocol.SessionSnapshot) map[string]time.Time {
	at := make(map[string]time.Time, len(a.PendingPermissions)+len(a.PendingQuestions))
	for _, p := range a.PendingPermissions {
		at[p.ID] = p.CreatedAt
	}
	for _, q := range a.PendingQuestions {
		at[q.ID] = q.CreatedAt
	}
	return at
}

// askTime is when the request id was made: now, or when it was first shown if a daemon before this one showed it.
func (la *liveSession) askTime(id string) time.Time {
	la.mu.Lock()
	defer la.mu.Unlock()
	if at := la.askedBefore[id]; !at.IsZero() {
		return at
	}
	return time.Now().UTC()
}

// answerWaiter is the place of a turn that waits for the user.
type answerWaiter[T any] struct {
	ctx context.Context
	ch  chan T
}

// open reports whether an answer still counts. A stopped turn takes none, also in the moment before it notices the stop and withdraws its request.
func (w answerWaiter[T]) open() bool { return w.ch != nil && w.ctx.Err() == nil }

func (m *Manager) requestQuestion(ctx context.Context, la *liveSession, sink *managerSink, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
	if req.ID == "" {
		req.ID = "qst-" + uuid.NewString()[:8]
	}
	if req.SessionID == "" {
		la.mu.Lock()
		req.SessionID = la.snap.ID
		la.mu.Unlock()
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = la.askTime(req.ID)
	}
	la.mu.Lock()
	if _, asked := la.questionWaiters[req.ID]; asked {
		req.ID += "-" + uuid.NewString()[:8]
	}
	la.mu.Unlock()
	row := sink.asked(req)
	la.mu.Lock()
	if la.questionWaiters == nil {
		la.questionWaiters = make(map[string]answerWaiter[protocol.QuestionAnswerRequest])
	}
	ch := make(chan protocol.QuestionAnswerRequest, 1)
	la.questionWaiters[req.ID] = answerWaiter[protocol.QuestionAnswerRequest]{ctx, ch}
	hadPending := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.snap.PendingQuestions = append(la.snap.PendingQuestions, req)
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = "question:" + req.Kind
	la.snap.AttentionTimestamp = nil
	saved, _ := m.saveLocked(la)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamQuestionRequested,
		SessionID: saved.ID,
		Question:  &req,
		Timestamp: time.Now().UTC(),
	})

	select {
	case <-ctx.Done():
		// The request of a closing daemon stays with the session, so the next one knows when it was made.
		if !m.closing.Load() {
			m.clearPendingQuestion(la, req.ID, false)
		}
		row.left()
		return protocol.QuestionAnswerRequest{}, ctx.Err()
	case ans := <-ch:
		row.answered(ans)
		return ans, nil
	}
}

// clearPendingQuestion takes the question qID back. With answered somebody answered it, and with it what the session said it needs to be told or allowed.
func (m *Manager) clearPendingQuestion(la *liveSession, qID string, answered bool) {
	la.mu.Lock()
	delete(la.questionWaiters, qID)
	// Snapshots handed out earlier share the slice.
	next := slices.DeleteFunc(slices.Clone(la.snap.PendingQuestions), func(q protocol.SessionQuestionRequest) bool { return q.ID == qID })
	if len(next) == len(la.snap.PendingQuestions) {
		// The end of its turn already settled it, and the attention is that turn's now.
		la.mu.Unlock()
		return
	}
	la.snap.PendingQuestions = next
	if answered {
		la.snap.Progress = la.snap.Progress.Answered(protocol.NeedInput, protocol.NeedApproval, protocol.NeedDecision)
	}
	if len(next) == 0 && len(la.snap.PendingPermissions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.saveLocked(la)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// ResolveQuestion delivers the user's structured question or plan approval answer to a paused turn.
func (m *Manager) ResolveQuestion(req protocol.QuestionAnswerRequest) error {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	waits := la.questionWaiters[req.QuestionID]
	cwd := la.snap.Cwd
	la.mu.Unlock()
	if !waits.open() {
		return fmt.Errorf("question %q not pending", req.QuestionID)
	}
	req, err := foldQuestionAttachments(req, cwd)
	if err != nil {
		return err
	}
	// Only one answer counts. Somebody else may have given theirs meanwhile.
	la.mu.Lock()
	first := la.questionWaiters[req.QuestionID].ch == waits.ch && waits.open()
	if first {
		delete(la.questionWaiters, req.QuestionID)
	}
	la.mu.Unlock()
	if !first {
		return fmt.Errorf("question %q not pending", req.QuestionID)
	}
	m.clearPendingQuestion(la, req.QuestionID, true)
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamQuestionResolved,
		SessionID: req.SessionID,
		Question: &protocol.SessionQuestionRequest{
			ID:        req.QuestionID,
			SessionID: req.SessionID,
			Resolved:  true,
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case waits.ch <- req:
	default:
	}
	return nil
}

// requestPermission answers a request of a turn that began in the mode began.
func (m *Manager) requestPermission(ctx context.Context, la *liveSession, sink *managerSink, began string, req protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
	if req.ID == "" {
		req.ID = "perm-" + uuid.NewString()[:8]
	}
	if req.SessionID == "" {
		la.mu.Lock()
		req.SessionID = la.snap.ID
		la.mu.Unlock()
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = la.askTime(req.ID)
	}
	sink.passOnText(true)
	// The provider keeps its own copy of the call; the card, the push, the stored snapshot and the auto reviewer get it with secrets masked.
	req = sink.redactPermission(req)
	la.mu.Lock()
	auto := la.snap.Mode == protocol.SessionModeAuto
	rules, cwd := la.snap.PermissionRules, la.snap.Cwd
	readOnly, mode := la.snap.ReadOnly, la.snap.Mode
	snap := la.snap
	la.mu.Unlock()
	if readOnly {
		if resp, done := readOnlyDecision(req, mode, cwd, m.ownServer(snap)); done {
			return resp, nil
		}
	}
	if !readOnly && providers.IsFullAccessMode(mode) && began != protocol.SessionModePlan && req.ToolKind != "switch_mode" {
		// Full access approves tool requests without prompting, whether the turn began in or switched to full access.
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowOnce}, nil
	}
	grant := grantOf(rules, req, cwd)
	if !auto && mode != protocol.SessionModePlan && grant == commandGranted {
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowOnce}, nil
	}
	if !auto && mode != protocol.SessionModePlan && grant == toolGranted {
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowAlways}, nil
	}
	// Plugins see only the requests that would otherwise reach auto mode's review or the user.
	if resp, done := m.pluginPermissionDecision(ctx, la, sink, req); done {
		return resp, nil
	}
	if err := ctx.Err(); err != nil {
		// The turn ended while plugins answered; nobody is left to review the request or answer a card.
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, err
	}
	if low := m.approvesLowRisk(snap, req) || m.askerMayList(snap, req); low || m.needsNoQuestion(snap, req) {
		if low {
			log.Printf("auto approve: session %s %s %s", snap.ID, req.ToolName, req.ID)
		}
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionAllowOnce}, nil
	}
	if auto {
		// Auto mode classifies before "allow always" applies, so one allow-always on a shell tool cannot switch off review of every later command.
		resp, review, done := m.autoReviewPermission(ctx, la, sink, req, grant)
		if done {
			return resp, nil
		}
		if err := ctx.Err(); err != nil {
			// The turn ended while the reviewer ran; nobody is left to answer a card.
			return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, err
		}
		req.AutoReview = review
	}
	req.AlwaysRules = autoreview.CommandRules(req, cwd)
	resp, err := m.askPermission(ctx, la, req)
	if err == nil && resp.Decision == protocol.PermissionAllowAlways {
		resp.Decision = m.addPermissionRules(la, req, resp.Scope)
	}
	return resp, err
}

// askPermission shows req to the user and waits for the answer.
func (m *Manager) askPermission(ctx context.Context, la *liveSession, req protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
	la.mu.Lock()
	ch := make(chan protocol.PermissionResponseRequest, 1)
	if _, asked := la.permWaiters[req.ID]; asked {
		// Some agents number their requests by the call, which may ask twice at once. An answer has to find the request that was shown.
		req.ID += "-" + uuid.NewString()[:8]
	}
	la.permWaiters[req.ID] = answerWaiter[protocol.PermissionResponseRequest]{ctx, ch}
	hadPending := len(la.snap.PendingPermissions) > 0 || len(la.snap.PendingQuestions) > 0
	la.snap.PendingPermissions = append(la.snap.PendingPermissions, req)
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = "permission:" + req.ToolName
	la.snap.AttentionTimestamp = nil
	saved, _ := m.saveLocked(la)
	la.snap = saved
	la.mu.Unlock()

	m.broadcastUpdate(saved)
	if !hadPending {
		m.broadcastAttention(AttentionSignal{Session: saved, Reason: protocol.AttentionPermission})
	}
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:       protocol.StreamPermissionRequested,
		SessionID:  saved.ID,
		Permission: &req,
		Timestamp:  time.Now().UTC(),
	})
	m.notifyFinishPermission(saved, req)

	select {
	case <-ctx.Done():
		// See requestQuestion.
		if !m.closing.Load() {
			m.clearPendingPermission(la, req.ID, false)
		}
		return protocol.PermissionResponseRequest{SessionID: req.SessionID, PermissionID: req.ID, Decision: protocol.PermissionDeny}, ctx.Err()
	case resp := <-ch:
		return resp, nil
	}
}

// clearPendingPermission takes the request permID back. With answered somebody decided on it, and with it on the approval that the session said it needs.
func (m *Manager) clearPendingPermission(la *liveSession, permID string, answered bool) {
	la.mu.Lock()
	delete(la.permWaiters, permID)
	// Snapshots handed out earlier share the slice.
	next := slices.DeleteFunc(slices.Clone(la.snap.PendingPermissions), func(p protocol.SessionPermissionRequest) bool { return p.ID == permID })
	if len(next) == len(la.snap.PendingPermissions) {
		// The end of its turn already settled it, and the attention is that turn's now.
		la.mu.Unlock()
		return
	}
	la.snap.PendingPermissions = next
	if answered {
		la.snap.Progress = la.snap.Progress.Answered(protocol.NeedApproval)
	}
	if len(next) == 0 && len(la.snap.PendingQuestions) == 0 {
		la.snap.AttentionRequired = false
		la.snap.AttentionReason = ""
		la.snap.AttentionTimestamp = nil
	}
	saved, _ := m.saveLocked(la)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	m.withdrawPermissionNotice(saved.ID, permID)
}

// ResolvePermission delivers the user's permission decision to a paused turn.
func (m *Manager) ResolvePermission(req protocol.PermissionResponseRequest) error {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	if req.DisallowApp {
		for _, p := range la.snap.PendingPermissions {
			if p.ID == req.PermissionID && p.App != nil {
				la.mu.Unlock()
				return errors.New("only the user can answer this request")
			}
		}
	}
	waits := la.permWaiters[req.PermissionID]
	// Only the first answer counts, and whoever comes next hears it.
	delete(la.permWaiters, req.PermissionID)
	la.mu.Unlock()
	if !waits.open() {
		return fmt.Errorf("permission %q not pending", req.PermissionID)
	}
	m.clearPendingPermission(la, req.PermissionID, true)
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamPermissionResolved,
		SessionID: req.SessionID,
		Permission: &protocol.SessionPermissionRequest{
			ID:        req.PermissionID,
			SessionID: req.SessionID,
			Resolved:  true,
			Decision:  string(req.Decision),
		},
		Timestamp: time.Now().UTC(),
	})
	select {
	case waits.ch <- req:
	default:
	}
	if req.Interrupt && req.Decision == protocol.PermissionDeny {
		return m.Stop(req.SessionID)
	}
	return nil
}

func (m *Manager) finishTurn(la *liveSession, turnID string, res *providers.TurnResult, turnErr error) {
	defer m.clearDeleted(la)
	var nextQueued *protocol.QueuedMessage
	// queue is the queue nextQueued was taken from.
	var queue []protocol.QueuedMessage
	limitInputs := m.usageLimitInputs()
	limitCfg := m.limitConfig()
	compactIn := m.compactionInputs()
	// The end checkpoint is taken before the session reads as idle, so a queued prompt's next turn cannot start in between.
	m.settleTurnCheckpoint(la, turnID)
	m.recordAccountPoolOutcome(la, turnID, turnErr)
	waits := m.turnWaits(la, turnErr)
	backup := m.planBackup(la, turnID, turnErr)

	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID {
		// The stall watchdog already settled this turn; the provider returned after its session was closed.
		la.mu.Unlock()
		if res != nil {
			m.requeueLateSteers(la, res.Undelivered)
		}
		return
	}
	stalled := la.stalledTurnID == turnID
	if stalled {
		turnErr = la.stallErr
	}
	if backup != nil && (la.backupUnwantedLocked(turnID) || la.abortedTurnID == turnID && !backup.back) {
		// The user stopped the turn or chose another model while the backups were asked whether they are ready, which can take seconds.
		backup = nil
	}
	costUnknown := m.recordUsageLocked(la, turnID, res, outcomeOf(turnErr))
	cut := turnErr != nil
	if cut {
		la.cutTurnID = turnID
	}
	stopped := errors.Is(turnErr, context.Canceled) && la.stoppedTurnID == turnID && !la.dispatchAfterCancel && !la.deleted
	// A plugin that drops a prompt ends the work of that prompt; the message behind it is other work.
	makesRoom := errors.Is(turnErr, context.Canceled) && !errors.Is(turnErr, errCanceledByPlugin) && la.dispatchAfterCancel
	// The user stopped a turn that was ending by itself. It keeps its outcome, and nothing follows it, as after any stop.
	stoppedLate := turnErr == nil && la.abortedTurnID == turnID && la.stalledTurnID != turnID && !la.dispatchAfterCancel
	startedAt := la.snap.TurnStartedAt
	la.cancelTurn = nil
	la.lastTurnID = turnID
	la.lastTurnCanceled = errors.Is(turnErr, context.Canceled)
	la.compact.finishedLast = false
	la.snap.ActiveTurnID = ""
	la.snap.TurnStartedAt, la.snap.CostBeforeTurn = nil, nil
	la.snap.Activity, la.snap.QuietSince = "", nil
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	if preview := m.lastAssistantPreview(la.snap.ID); preview != "" {
		la.snap.LastAssistantText = preview
	}
	if res != nil {
		if res.Persistence != nil {
			la.snap.Persistence = res.Persistence
		}
		if res.Usage != nil {
			la.snap.Usage = res.Usage
		}
	}
	m.settleHandoffLocked(la, res, turnErr)
	m.leaveLostSessionLocked(la, turnErr)
	var undelivered []string
	if res != nil {
		undelivered = res.Undelivered
	}
	retired := m.requeueSteersLocked(la, append(undelivered, la.closeSteeringLocked()...))
	// A provider switch requested during the turn takes effect now that the turn is over.
	switchFrom := takeStagedSwitchLocked(la)
	switchResumed := false
	if switchFrom != "" {
		switchResumed = m.applyProviderSwitchLocked(la, switchFrom, m.handoffBudgetTokens(la.snap.Provider, la.snap.Model))
	}
	// A restart hold leaves the queue waiting for the end of the hold, and an archived session for its return; the session is recorded only where the queue would have run now, so a failed turn keeps its queue as it does without a hold.
	held := m.turnsHeldLocked(la) || la.queueParkedLocked()
	if !stalled && turnErr != nil && m.queueOverflowCompactionLocked(la, compactIn, turnID, turnErr) {
		// The context window overflowed: the queued compaction runs next and the prompt is sent again after it, so the turn settles as handed over rather than failed.
		turnErr = nil
		backup = nil
	}
	backupFrom, handedOver := "", false
	if backup != nil && !backup.back {
		if backupFrom, handedOver = m.handOverLocked(la, backup, limitInputs, turnID, turnErr); handedOver {
			turnErr = nil
		}
	}
	switch {
	case errors.Is(turnErr, context.Canceled):
		la.snap.Status = protocol.SessionStatusIdle
		if stopped {
			la.dropResumeMarkLocked()
		}
		if (la.dispatchAfterCancel || m.goesOnLocked(la, turnID)) && !la.rewinding && len(la.snap.QueuedMessages) > 0 {
			if held {
				m.noteHeldLocked(la)
			} else {
				queue = la.snap.QueuedMessages
				nextQueued = new(la.takeQueuedLocked())
			}
		}
		la.dispatchAfterCancel = false
	case turnErr != nil:
		la.snap.Status = protocol.SessionStatusError
		la.snap.LastError = m.redactorFor(la.snap).Redact(turnErr.Error())
		la.dispatchAfterCancel = false
		if backup != nil && backup.back {
			backupFrom = m.goBackLocked(la, backup)
		} else {
			la.snap.UsageLimit = limitInputs.classifyLocked(la, turnID, turnErr, time.Now())
		}
		if la.abortedTurnID == turnID {
			// Nothing follows a stop, also when the turn reached its limit in the same moment.
			la.cancelUsageResumeLocked()
		} else if la.snap.UsageLimit.WaitingForReset() {
			m.armUsageResumeLocked(la)
		}
	default:
		la.snap.Status = protocol.SessionStatusIdle
		la.snap.LastError = ""
		la.dropResumeMarkLocked()
		la.dispatchAfterCancel = false
		if !handedOver && !stoppedLate && compactIn.autoCompactLocked(la) {
			la.snap.QueuedMessages = append([]protocol.QueuedMessage{compactionQueued(la.snap.ID, protocol.CompactionAuto, compactIn.def.Instructions)}, la.snap.QueuedMessages...)
		}
		if !la.rewinding && (!stoppedLate || m.goesOnLocked(la, turnID)) && len(la.snap.QueuedMessages) > 0 {
			if held {
				m.noteHeldLocked(la)
			} else {
				queue = la.snap.QueuedMessages
				nextQueued = new(la.takeQueuedLocked())
			}
		}
	}
	if handedOver {
		la.backup.goingOn = true
	} else {
		// The work is over, so a failure of a later turn is not one of the same work.
		la.backup = backupState{}
	}
	heldStop := m.settleTurnLimitsLocked(la, turnID, res, turnErr, limitCfg)
	var unknownRow *protocol.TimelineItem
	if costUnknown {
		unknownRow = la.costUnknownRowLocked(turnID, res, limitCfg)
	}
	nextQueued, heldStop, limitHeld := m.holdNextLocked(la, turnID, queue, nextQueued, heldStop, limitCfg)
	la.lastTurnReplaced = makesRoom && nextQueued != nil
	failed := turnErr != nil && !errors.Is(turnErr, context.Canceled)
	goalFires, goalAchieved := false, (*protocol.TimelineGoal)(nil)
	if !handedOver {
		// A goal turn another model goes on with is not over yet.
		goalFires, goalAchieved = m.settleGoalLocked(la, turnID, res, turnErr, nextQueued != nil)
	}
	if limitHeld {
		goalFires = false
	}
	if stoppedLate && pauseGoalLocked(&la.snap) {
		goalFires = false
	}
	relocates := nextQueued == nil && errors.Is(turnErr, context.Canceled) && !stopped && la.relocation.of(turnID)
	if !relocates {
		// The turn ended by itself, was stopped or is followed by another one, so the session stays.
		if la.relocation.of(turnID) {
			la.dropResumeMarkLocked()
		}
		la.endRelocationLocked()
	}
	continues := nextQueued != nil || goalFires || relocates
	if nextQueued != nil && la.snap.Labels[protocol.LabelScheduleSilent] != "" {
		// A message that arrived during a silent scheduled run means someone is engaging with the session, so the round is no longer quiet.
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{protocol.LabelScheduleSilent: ""})
	}
	if continues || limitHeld || turnErr != nil {
		waits = turnWait{}
	}
	m.startWaitLocked(la, waits)
	if relocates {
		// It reads as at work until it goes on there or here.
		la.snap.WaitingOn = &protocol.SessionWaitingOn{}
	}
	attention := settleAttention(&la.snap, failed, continues || waits.on != nil, time.Now().UTC())
	if heldStop != nil {
		markHeldAttention(&la.snap, heldStop, time.Now().UTC())
		if attention == "" && heldStop.Kind != protocol.LimitDay {
			attention = protocol.AttentionFinished
		}
	}
	saved, _ := m.saveLocked(la)
	la.snap = saved
	writtenDown := la.beginSettlingLocked()
	followers := m.subsForChild(saved.ID)
	settled := TurnSettled{Session: saved, TurnID: turnID, Failed: failed, Canceled: errors.Is(turnErr, context.Canceled), Continues: continues}
	if res != nil && res.Usage != nil {
		usage := *res.Usage
		settled.Usage = &usage
	}
	if nextQueued != nil && isCompactionSource(nextQueued.Source) {
		la.compact.settles = &settled
	}
	delivered := func() {}
	if nextQueued != nil {
		delivered = la.beginHandoverLocked()
	}
	la.mu.Unlock()
	m.settleTurnWatch(saved.ID, turnID)
	if cut {
		m.settleOpenRows(saved.ID, turnID)
	}

	m.broadcastRetired(la, retired)
	if turnErr != nil && !errors.Is(turnErr, context.Canceled) {
		red := m.redactorFor(saved)
		var errItem protocol.TimelineItem
		if backup != nil && backup.back {
			// The session is back on its own model, so the failure of that one is what somebody can do something about.
			errItem = backup.row
			errItem.TurnID = turnID
		} else {
			errItem = m.failedTurnRow(la, turnID, turnErr, saved.Provider)
		}
		errItem.Text = red.Redact(errItem.Text)
		errRow, err := m.store.AppendTimelineRow(saved.ID, saved.Epoch, errItem)
		if err == nil {
			m.broadcastStream(protocol.SessionStreamEvent{
				Type:      protocol.StreamTimeline,
				SessionID: saved.ID,
				TurnID:    turnID,
				Row:       &errRow,
				Timestamp: errRow.Timestamp,
			})
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnFailed,
			SessionID: saved.ID,
			TurnID:    turnID,
			Error:     errItem.Text,
			Timestamp: time.Now().UTC(),
		})
	} else if errors.Is(turnErr, context.Canceled) {
		if stopped {
			m.recordStopped(saved, turnID, startedAt)
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnCanceled,
			SessionID: saved.ID,
			TurnID:    turnID,
			Timestamp: time.Now().UTC(),
		})
	} else {
		var u *protocol.SessionUsage
		if res != nil {
			u = res.Usage
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTurnCompleted,
			SessionID: saved.ID,
			TurnID:    turnID,
			Usage:     u,
			Timestamp: time.Now().UTC(),
		})
	}
	if unknownRow != nil {
		m.recordLimitRow(la, *unknownRow)
	}
	if heldStop != nil {
		m.recordLimitRow(la, limitStopItem(*heldStop))
	}
	if switchFrom != "" {
		m.finishProviderSwitch(saved, switchFrom, switchResumed)
	}
	if backupFrom != "" {
		m.replaceProviderSession(saved.ID, backupFrom)
	}
	if goalAchieved != nil {
		m.recordGoalAchieved(saved, turnID, goalAchieved)
	}

	m.broadcastUpdate(saved)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Session: saved, TurnID: turnID, Reason: attention, UnreadSince: saved.AttentionTimestamp})
	}
	writtenDown()
	m.notifyFinishSettled(saved, followers, turnID, turnErr, continues)
	m.broadcastTurnSettled(settled)
	if turnErr == nil {
		m.scheduleAutoTitle(saved)
	}

	if goalFires && nextQueued == nil {
		m.continueGoal(saved.ID)
	}
	if nextQueued != nil {
		// The queued prompt already holds its delivery receipt, so dispatch it directly.
		_, _ = m.deliverPrompt(protocol.SendSessionMessageRequest{
			SessionID:        saved.ID,
			Text:             nextQueued.Text,
			Attachments:      nextQueued.Attachments,
			TurnStallMinutes: nextQueued.TurnStallMinutes,
			Spoken:           nextQueued.Spoken,
			SentFor:          nextQueued.SentFor,
			GoOn:             nextQueued.GoOn,
			Automation:       nextQueued.Automation,
		}, nextQueued.ClientMessageID, nextQueued.Source, true)
		delivered()
	}
}

// beginSettlingLocked marks the session's turn as ended but not written down yet; the returned func ends that and lets go of those who wait for the turn. The caller holds la.mu.
func (la *liveSession) beginSettlingLocked() func() {
	ch := make(chan struct{})
	waiters := append(la.finishChans, ch)
	la.finishChans, la.followers, la.settling = nil, 0, ch
	return func() {
		la.mu.Lock()
		if la.settling == ch {
			la.settling = nil
		}
		la.mu.Unlock()
		for _, w := range waiters {
			close(w)
		}
	}
}

// beginHandoverLocked marks a message as taken from the queue but not started; the returned func ends that once the message was delivered. The caller holds la.mu.
func (la *liveSession) beginHandoverLocked() func() {
	ch := make(chan struct{})
	la.handover, la.stopHandover = ch, false
	return func() {
		la.mu.Lock()
		if la.handover == ch {
			la.handover, la.stopHandover = nil, false
		}
		la.mu.Unlock()
		close(ch)
	}
}

// markStoppedLocked records that somebody stops the running turn and returns what cancels it, or nil when none runs. Caller holds la.mu.
func (m *Manager) markStoppedLocked(la *liveSession) context.CancelFunc {
	if la.cancelTurn != nil {
		la.stoppedTurnID = la.snap.ActiveTurnID
		la.abortedTurnID = la.snap.ActiveTurnID
		// Whoever stops a worker means it, also when the scheduler was about to pause it only.
		m.keepSwarmWorker(la.snap.ID)
	}
	return la.cancelTurn
}

// Abort cancels a running turn, or the one that a message on its way from the queue is about to start.
func (m *Manager) Abort(sessionID string) error {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	cancel := m.markStoppedLocked(la)
	if cancel == nil && la.handover != nil {
		la.stopHandover = true
	}
	la.mu.Unlock()
	if cancel != nil {
		cancel()
		return nil
	}
	m.cancelWaitingWorker(sessionID)
	// Stopping a session that waits for its usage limit to reset cancels the continuation, and stopping a session pauses its goal.
	m.cancelUsageResume(la)
	m.pauseGoal(la)
	return nil
}

// Update modifies title, provider, model, mode, or thinking option on a session.
func (m *Manager) Update(req protocol.UpdateSessionRequest) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[req.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	// The handoff budget reads the provider catalog and a title reset reads the first prompt, so both are looked up before the session is locked.
	current, _ := m.Get(req.SessionID)
	if req.ReadOnly != nil && *req.ReadOnly && current.SideChatOf == "" {
		return protocol.SessionSnapshot{}, errors.New("only a side chat can be held to reading")
	}
	resetTitle := ""
	if req.ResetTitle {
		prompt, _, err := m.store.FirstExchange(req.SessionID)
		if err != nil {
			return protocol.SessionSnapshot{}, err
		}
		resetTitle = protocol.DeriveSessionTitle(prompt)
	}
	budget := 0
	if req.Provider != "" && req.Provider != current.Provider {
		if _, exists := m.getRegistry().Get(req.Provider); !exists {
			return protocol.SessionSnapshot{}, fmt.Errorf("unknown provider %q", req.Provider)
		}
		budget = m.handoffBudgetTokens(req.Provider, req.Model)
	}
	la.mu.Lock()
	oldProvider, oldModel := la.snap.Provider, la.snap.Model
	switch {
	case req.ResetTitle:
		la.snap.Title = resetTitle
		la.snap.TitleSource = protocol.TitleSourceAuto
		// The derived title is Kaji's again, so the next turn may generate a better one.
		la.titleTried = false
	case req.Title != "":
		la.snap.Title = req.Title
		la.snap.TitleSource = protocol.TitleSourceUser
	}
	// A switch made while a turn runs waits for the turn to end (see finishTurn); an idle session switches now.
	switchNow := false
	if req.Provider != "" && req.Provider != oldProvider {
		la.snap.Provider = req.Provider
		// Models, thinking levels and per-tool permission grants belong to a provider, so the new one starts clean unless the request names others.
		la.snap.Model, la.snap.ThinkingOption = "", ""
		la.snap.PermissionRules = nil
		if la.cancelTurn != nil {
			stageProviderSwitchLocked(la, oldProvider)
		} else {
			switchNow = true
		}
	}
	if req.Model != "" {
		la.snap.Model = req.Model
	}
	if la.snap.Provider != oldProvider || la.snap.Model != oldModel {
		// The limit belonged to the previous model's account window.
		la.snap.UsageLimit = nil
		la.backup = backupState{}
		la.usage.settle(false)
		clearProviderFallbackLabelsLocked(la)
		if turnID := la.snap.ActiveTurnID; turnID != "" && la.picked.turnID != turnID {
			la.picked = pickedModel{turnID: turnID, from: protocol.BackupModel{Provider: oldProvider, Model: oldModel}}
		}
	}
	if req.Mode != "" {
		if req.Mode != la.snap.Mode {
			la.autoReviewNoticed = false
		}
		la.snap.Mode = req.Mode
	}
	if req.ThinkingOption != "" {
		la.snap.ThinkingOption = req.ThinkingOption
	}
	if req.ReadOnly != nil {
		la.snap.ReadOnly = *req.ReadOnly
	}
	if req.ProviderOptions != nil {
		la.snap.ProviderOptions = patchProviderOptions(la.snap.ProviderOptions, req.ProviderOptions)
	}
	if len(req.Labels) > 0 {
		la.snap.Labels = mergeLabels(la.snap.Labels, req.Labels)
	}
	resumed := false
	if switchNow {
		resumed = m.applyProviderSwitchLocked(la, oldProvider, budget)
	}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if switchNow {
		m.finishProviderSwitch(saved, oldProvider, resumed)
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

func (m *Manager) Archive(sessionID string, archived bool) (protocol.SessionSnapshot, error) {
	return m.archive(sessionID, archived, "")
}

// ArchiveRun archives the session of a finished run that source started, unless the user wrote in it: then it is their conversation now. It reports whether the session was archived.
func (m *Manager) ArchiveRun(sessionID, source string) (bool, error) {
	saved, err := m.archive(sessionID, true, source)
	return saved.Archived, err
}

// archive is Archive. With a source, it leaves a session alone that does not work for that source any more.
func (m *Manager) archive(sessionID string, archived bool, source string) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	if source != "" && la.snap.Labels[startedByLabel] != source {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	back := la.snap.Archived && !archived
	if back {
		la.snap.Finish = &protocol.SessionFinish{At: time.Now().UTC(), Restored: true}
	}
	la.snap.Archived, la.parked = archived, archived
	if archived {
		la.snap.WaitingOn = nil
		la.cancelUsageResumeLocked()
		pauseGoalLocked(&la.snap)
	}
	m.armLaterLocked(la, 0)
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.afterArchiveChange(saved)
	if back {
		m.resumeUnarchived(sessionID)
		saved, _ = m.Get(sessionID)
	}
	return saved, nil
}

// afterArchiveChange broadcasts a session whose archived flag was just saved and, when it was archived, settles its orchestration and runs the archive hooks. Its side chats follow it into or out of the archive.
func (m *Manager) afterArchiveChange(saved protocol.SessionSnapshot) {
	m.broadcastUpdate(saved)
	if saved.Archived {
		m.notifyFinishClosed(saved)
		m.closeParentQuestions(saved.ID)
	}
	m.releaseIdleRuntime(saved)
	if h := m.lifecycleHooks(); h != nil && saved.Archived {
		h.Archived(saved)
	}
	m.archiveSideChats(saved)
}

// Delete removes a session with its side chats, timeline and checkpoints.
func (m *Manager) Delete(sessionID string) error {
	m.deleteSideChats(sessionID)
	m.releaseOrchestration(sessionID)
	_ = m.Abort(sessionID)
	cwd, workspaceID := "", ""
	if la, ok := m.lookup(sessionID); ok {
		var droppedPerms []answerWaiter[protocol.PermissionResponseRequest]
		la.mu.Lock()
		workspaceID = la.snap.WorkspaceID
		la.deleted = true
		m.stops.set(sessionID, false)
		// A turn that is still ending finds nothing to go on with.
		la.snap.QueuedMessages = nil
		la.snap.PendingPermissions = nil
		for id, w := range la.permWaiters {
			droppedPerms = append(droppedPerms, w)
			delete(la.permWaiters, id)
		}
		pauseGoalLocked(&la.snap)
		la.usage.settle(false)
		m.armLaterLocked(la, 0)
		providerID := la.snap.Provider
		cwd = la.snap.Cwd
		la.mu.Unlock()
		for _, w := range droppedPerms {
			select {
			case w.ch <- protocol.PermissionResponseRequest{SessionID: sessionID, Decision: protocol.PermissionDeny}:
			default:
			}
		}
		m.forgetSessionRuntime(sessionID, providerID)
	} else if snap, ok, _ := m.store.GetSession(sessionID); ok {
		cwd, workspaceID = snap.Cwd, snap.WorkspaceID
	}
	m.mu.Lock()
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	if err := m.deleteStored(sessionID, cwd); err != nil {
		return err
	}
	m.deleteStateDir(workspaceID, sessionID)
	m.broadcastDeleted(sessionID)
	return nil
}

// deleteStored removes what is kept of a session: its record, timeline, checkpoints and pictures.
func (m *Manager) deleteStored(sessionID, cwd string) error {
	if err := m.store.DeleteSession(sessionID); err != nil {
		return err
	}
	m.invalidateTimelineView(sessionID)
	deleteGitCheckpoints(cwd, sessionID)
	m.deletePictures(sessionID)
	return nil
}

// saveLocked saves the session unless it was deleted: a turn goes on for a moment after that, and what it saves would bring the session back. Caller holds la.mu.
func (m *Manager) saveLocked(la *liveSession) (protocol.SessionSnapshot, error) {
	if la.deleted {
		return la.snap, nil
	}
	return m.store.SaveSession(la.snap)
}

// clearDeleted removes what the last turn of a deleted session still wrote.
func (m *Manager) clearDeleted(la *liveSession) {
	la.mu.Lock()
	deleted, sessionID, cwd := la.deleted, la.snap.ID, la.snap.Cwd
	la.mu.Unlock()
	if !deleted {
		return
	}
	if _, again := m.lookup(sessionID); again {
		// The ID belongs to a new session.
		return
	}
	if err := m.deleteStored(sessionID, cwd); err != nil {
		log.Printf("session %s: remove what its last turn wrote after it was deleted: %v", sessionID, err)
	}
}

// WaitForFinish blocks until a session settles out of running/initializing or ctx expires. A session about to start a queued message counts as running.
func (m *Manager) WaitForFinish(ctx context.Context, sessionID string) (protocol.WaitForFinishResponse, error) {
	res, _, err := m.waitForFinish(ctx, sessionID, false)
	return res, err
}

// WaitForQueuedMessage is WaitForFinish for the sender of a message that waits in the session's queue: it also ends once that message is withdrawn, or at once when it already was. Whoever calls it goes on waiting at the other host when the session was moved there in the middle of its turn (Canceled, with a link to the new session).
func (m *Manager) WaitForQueuedMessage(ctx context.Context, sessionID, messageID string) (protocol.WaitForFinishResponse, error) {
	// Right after a restart the session may not have the turn yet that goes on with the one the previous daemon had to cut.
	if err := m.WaitForRestart(ctx, sessionID); err != nil {
		if ctx.Err() == nil {
			return protocol.WaitForFinishResponse{}, err
		}
		// It looks idle until that turn begins, which is no end of it.
		snap, _ := m.Get(sessionID)
		return protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, nil
	}
	la, ok := m.lookup(sessionID)
	if messageID == "" || !ok {
		res, _, err := m.waitForFinish(ctx, sessionID, true)
		return res, err
	}
	la.mu.Lock()
	withdrawn, noted := la.withdrawn[messageID]
	if !noted && queueIndex(la.snap.QueuedMessages, messageID) >= 0 {
		withdrawn = la.withdrawnLocked(messageID)
	}
	la.mu.Unlock()
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Without a channel the message left the queue to run, and receiving from nil blocks until the wait is over.
	go func() {
		select {
		case <-withdrawn:
			cancel()
		case <-wctx.Done():
		}
	}()
	res, _, err := m.waitForFinish(wctx, sessionID, true)
	select {
	case <-withdrawn:
		snap, _ := m.Get(sessionID)
		return protocol.WaitForFinishResponse{Session: snap, Withdrawn: true}, nil
	default:
		return res, err
	}
}

// waitForFinish is WaitForFinish that also names the turn whose end it returned: "" when the wait timed out or that turn was stopped. A turn that overflowed the context window ends once its prompt, sent again after the compaction, is answered, one whose model failed ends with the backup model that goes on, and one that was stopped for a message sent now ends with the turn of that message.
func (m *Manager) waitForFinish(ctx context.Context, sessionID string, follows bool) (protocol.WaitForFinishResponse, string, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.WaitForFinishResponse{}, "", fmt.Errorf("session %q not found", sessionID)
	}
	for {
		la.mu.Lock()
		// ended is closed by the end of the running turn, once a message taken from the queue started its own, or once the turn that just ended is written down.
		var ended chan struct{}
		handedOver := false
		running := la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing
		if running {
			ended = make(chan struct{})
			la.finishChans = append(la.finishChans, ended)
			if follows {
				la.followers++
			}
		} else if la.handover != nil {
			ended, handedOver = la.handover, true
		} else if la.relocation != nil {
			ended, handedOver = la.relocation.done, true
		} else {
			ended = la.settling
		}
		la.mu.Unlock()
		if ended != nil {
			select {
			case <-ctx.Done():
				if running {
					la.mu.Lock()
					if idx := slices.Index(la.finishChans, ended); idx >= 0 {
						la.finishChans = slices.Delete(la.finishChans, idx, idx+1)
						if follows && la.followers > 0 {
							la.followers--
						}
					}
					la.mu.Unlock()
				}
				snap, _ := m.Get(sessionID)
				return protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, "", nil
			case <-ended:
			}
			if handedOver {
				continue
			}
		}
		la.mu.Lock()
		if running && (la.compact.resending(la.snap.ActiveTurnID) || la.backup.goingOn || la.relocation != nil || la.lastTurnReplaced) {
			la.mu.Unlock()
			continue
		}
		// The turn is read before its reply, so the reply is never older than the turn.
		snap, turnID, canceled := la.snap, la.lastTurnID, la.lastTurnCanceled
		compacted := la.compact.finishedLast
		la.mu.Unlock()
		if canceled && compacted {
			// The stopped turn is over and done with: what ended last is the compaction asked for after it, which has no reply.
			return protocol.WaitForFinishResponse{Session: snap}, "", nil
		}
		if follows && turnID == "" && !canceled {
			// This daemon has run no turn of the session, so only the conversation tells how the last one ended.
			canceled = m.lastTurnCut(sessionID)
		}
		res := protocol.WaitForFinishResponse{Session: snap, LastMessage: m.lastTurnReply(sessionID, turnID), Canceled: canceled}
		res.TurnID = turnID
		if canceled {
			turnID = ""
		}
		return res, turnID, nil
	}
}

// lastTurnReply is the reply of the session's turn turnID, or of its latest turn when turnID is "" or no longer in the conversation: the newest assistant text since the last prompt someone sent, and "" when that prompt got none. Turns the daemon starts by itself, such as a goal turn or a notice, still belong to that prompt.
func (m *Manager) lastTurnReply(sessionID, turnID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 500, false)
	if err != nil {
		return ""
	}
	end := len(rows)
	for i := len(rows) - 1; turnID != "" && i >= 0; i-- {
		if rows[i].Item.TurnID == turnID {
			end = i + 1
			break
		}
	}
	for i := end - 1; i >= 0; i-- {
		item := rows[i].Item
		if item.Type == protocol.TimelineAssistantMessage {
			return item.Text
		}
		if !opensTurn(item) {
			continue
		}
		if item.Type == protocol.TimelineUserMessage || item.ToolName == "session_message" || item.ToolName == "session_question" || item.ToolName == "session_reply" {
			return ""
		}
	}
	return ""
}

// lastAssistantText is the session's newest assistant text, whichever turn it belongs to.
func (m *Manager) lastAssistantText(sessionID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 500, false)
	if err != nil {
		return ""
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			return rows[i].Item.Text
		}
	}
	return ""
}

// lastAssistantPreview is the latest assistant reply as plain inbox preview text (protocol.PreviewText of its markdown stripped).
func (m *Manager) lastAssistantPreview(sessionID string) string {
	reply := m.LastReply(sessionID)
	if reply == "" {
		return ""
	}
	return protocol.PreviewText(protocol.PlainMarkdown(reply))
}

// LastReply is the session's latest assistant reply as markdown, joining the consecutive chunks a provider may stream it in.
func (m *Manager) LastReply(sessionID string) string {
	rows, _, err := m.store.FetchTimelineTail(sessionID, 200, false)
	if err != nil {
		return ""
	}
	end := -1
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			end = i
			break
		}
	}
	if end < 0 {
		return ""
	}
	start := end
	for start > 0 && rows[start-1].Item.Type == protocol.TimelineAssistantMessage {
		start--
	}
	var b strings.Builder
	for _, r := range rows[start : end+1] {
		b.WriteString(r.Item.Text)
	}
	return b.String()
}

// TurnReply is the reply that turn turnID ended with, "" when the agent said nothing in it, so that nobody takes the words of an earlier turn for its result. Without a turn it is LastReply.
func (m *Manager) TurnReply(sessionID, turnID string) string {
	if turnID == "" {
		return m.LastReply(sessionID)
	}
	rows, err := m.store.TurnRows(sessionID, turnID)
	if err != nil {
		return ""
	}
	said := func(r protocol.TimelineRow) bool { return r.Item.Type == protocol.TimelineAssistantMessage }
	end := len(rows)
	for end > 0 && !said(rows[end-1]) {
		end--
	}
	start := end
	for start > 0 && said(rows[start-1]) {
		start--
	}
	var b strings.Builder
	for _, r := range rows[start:end] {
		b.WriteString(r.Item.Text)
	}
	return b.String()
}

func (m *Manager) FetchTimeline(req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	m.saveText(req.SessionID)
	if req.Direction != "" {
		return m.fetchTimelinePage(req)
	}
	rows, hasMore, lastSeq, err := m.store.FetchTimeline(req.SessionID, req.AfterSequence, req.Limit, req.IncludeRetired)
	if err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	boundTimelineRows(rows)
	if n := rowsInPage(rows, false); n < len(rows) {
		rows, hasMore = rows[:n], true
	}
	epoch := 1
	if snap, ok := m.Get(req.SessionID); ok {
		epoch = snap.Epoch
	}
	return protocol.FetchTimelineResponse{
		SessionID:    req.SessionID,
		Epoch:        epoch,
		Rows:         rows,
		HasMore:      hasMore,
		LastSequence: lastSeq,
	}, nil
}

// managerSink persists and streams incremental provider output.
type managerSink struct {
	mu            sync.Mutex
	mgr           *Manager
	la            *liveSession
	sessionID     string
	epoch         int
	turnID        string
	reasoningText streamedText
	assistantText streamedText
	// textTimer passes on the text that is held back (see stream_text.go), and over is set once the turn ended or was left to another daemon.
	textTimer   *time.Timer
	timerActive bool
	timerDue    time.Time
	over        bool
	tools       map[string]*protocol.TimelineRow
	// writing holds the calls the model still writes (see tool_input.go).
	writing map[string]*writtenCall
	// compacting is the row of the compaction the agent began by itself and has not ended (see compaction.go).
	compacting *protocol.TimelineRow
	// doing is what each running tool call does, and lingerTimer clears the activity a while after the last one (see live_activity.go).
	doing       map[string]protocol.ActivityKind
	lingerTimer *time.Timer
	// repeat finds a turn stuck on one tool call.
	repeat repeatGuard
	// thinking finds one stuck on one thought.
	thinking thinkingGuard
	// earlier holds the rows a turn taken up again after a daemon restart already has, indexed for O(1) FIFO matching (see reattach.go).
	earlier *earlierRows
	// shownLen is the byte length of the text those rows had, by sequence.
	shownLen map[int64]int
	// red masks the workspace's secrets before anything is stored or broadcast; the streams hold back streamed text that could be the start of a value (see secrets.go).
	red             *secrets.Redactor
	reasoningStream *secrets.Stream
	assistantStream *secrets.Stream
	// outputMarked and toolUseMarked avoid re-locking la.mu on every streamed delta/tool call.
	outputMarked  atomic.Bool
	toolUseMarked atomic.Bool
	// tryOutput and tryProgress record that the current try of the turn produced anything, and that it finished a tool call (see turn_retry.go).
	tryOutput, tryProgress atomic.Bool
	// hooks runs the owner's commands around tools for an agent that does not (see tool_hooks.go).
	hooks *turnHooks
	// calls counts the tool calls of the turn, those of tries that failed and from before a daemon restart too.
	calls *atomic.Int64
}

func (s *managerSink) updateLastSeq(seq int64) {
	s.la.mu.Lock()
	if seq > s.la.snap.LastSequence {
		s.la.snap.LastSequence = seq
	}
	s.la.mu.Unlock()
}

func (s *managerSink) OnReasoningDelta(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turnID != "" && s.thinking.add(text) {
		// Stopping waits for the provider, which calls this from its own stream.
		go s.mgr.stopRepeatingTurn(s.la, s.sessionID, s.turnID, protocol.TurnRepeat{})
	}
	if s.red != nil {
		text = s.reasoning().Write(text)
	}
	s.appendReasoningLocked(text)
}

// appendReasoningLocked adds redacted reasoning text to the turn's reasoning row.
func (s *managerSink) appendReasoningLocked(text string) {
	s.appendTextLocked(&s.reasoningText, protocol.TimelineReasoning, "rsn-", text)
}

func (s *managerSink) OnAssistantDelta(text string) {
	s.markOutput()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.red != nil {
		text = s.assistant().Write(text)
	}
	s.appendAssistantLocked(text)
}

// appendAssistantLocked adds redacted reply text to the current assistant row, opening one when there is none.
func (s *managerSink) appendAssistantLocked(text string) {
	s.appendTextLocked(&s.assistantText, protocol.TimelineAssistantMessage, "asst-", text)
}

func (s *managerSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.markOutput()
	s.markToolUse()
	s.mu.Lock()
	defer s.mu.Unlock()
	detail = s.red.RedactDetail(detail)
	row, err := s.openCallLocked(callID, name, detail)
	if err != nil {
		return
	}
	if row.Item.Detail != nil && row.Item.Detail.Writing != nil {
		row.Item.Detail = detail
		_ = s.mgr.store.UpdateTimelineRow(row)
		s.mgr.invalidateTimelineView(s.sessionID)
	}
	s.tools[callID] = &row
	s.repeat.started(callID, detail, time.Now())
	s.thinking.calledTool()
	s.updateLastSeq(row.Sequence)
	rowCopy := row
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: row.Timestamp,
	})
	s.noteCallLocked(row.Item)
}

func (s *managerSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.tools[callID]
	if !ok || unfinishedTool(status) && s.turnCut() {
		return
	}
	finished := isFinished(status) && !isFinished(row.Item.ToolStatus)
	row.Item.ToolStatus = status
	detail = s.red.RedactDetail(detail)
	if status == protocol.ToolCallCompleted || status == protocol.ToolCallFailed {
		s.tryProgress.Store(true)
	}
	s.repeat.input(callID, detail)
	if finished && s.repeat.finished(callID, row.Item.ToolName, status, detail, time.Now()) {
		// Stopping waits for the provider, which calls this from its own stream.
		go s.mgr.stopRepeatingTurn(s.la, s.sessionID, s.turnID, protocol.TurnRepeat{Tool: clip(row.Item.ToolName, repeatToolTextLimit), Calls: s.repeat.run})
	}
	if detail != nil {
		if row.Item.Detail != nil && detail.Type == protocol.ToolDetailPlainText {
			row.Item.Detail.Output, row.Item.Detail.Pictures = detail.Output, detail.Pictures
		} else {
			row.Item.Detail = detail
		}
	}
	if !unfinishedTool(status) {
		delete(s.writing, callID)
		row.Item.Detail = writtenDetail(row.Item.Detail)
	}
	// Some agents give the command only after they named the call.
	row.Item.ToolName = shortCallName(row.Item.ToolName, row.Item.Detail)
	_ = s.mgr.store.UpdateTimelineRow(*row)
	s.mgr.invalidateTimelineView(s.sessionID)
	rowCopy := *row
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &rowCopy,
		Timestamp: time.Now().UTC(),
	})
	s.noteCallLocked(row.Item)
	s.mgr.followFolder(s.la, row.Item)
	if finished && s.hooks != nil {
		s.hooks.after(row.Item)
	}
}

// openCallLocked returns the row of call callID, which it opens unless the model wrote the call into one already. What the turn wrote before the call is passed on first.
func (s *managerSink) openCallLocked(callID, name string, detail *protocol.ToolCallDetail) (protocol.TimelineRow, error) {
	if s.writing[callID] != nil {
		delete(s.writing, callID)
		return *s.tools[callID], nil
	}
	s.flushSecretBuffersLocked()
	// Assistant row is immediately persisted below with Streaming=false; skip redundant intermediate save.
	s.passOnTextWithSaveLocked(true, true, s.assistantText.row == nil)
	// Reset assistant row so prose after a tool call begins a fresh message block.
	if row := s.assistantText.row; row != nil {
		s.assistantText.syncRowText()
		row.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		s.assistantText = streamedText{}
	}
	return s.addRowLocked(protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         callID,
		TurnID:     s.turnID,
		CallID:     callID,
		ToolName:   callName(s.red, name, detail),
		ToolStatus: protocol.ToolCallRunning,
		Detail:     detail,
	})
}

// turnCut reports whether the sink's turn was stopped or failed, after which a provider can still pass on what its harness sent late.
func (s *managerSink) turnCut() bool {
	s.la.mu.Lock()
	defer s.la.mu.Unlock()
	return s.turnID != "" && s.la.cutTurnID == s.turnID
}

func (s *managerSink) OnTodos(todos []protocol.TodoItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(true)
	todos = maskTodos(s.red, todos)
	row, err := s.addRowLocked(protocol.TimelineItem{
		Type:   protocol.TimelineTodo,
		TurnID: s.turnID,
		Todos:  todos,
	})
	if err != nil {
		return
	}
	s.mgr.noteTodos(s.la, s.turnID, todos)
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) OnNotice(severity, text string) {
	s.notice(protocol.TimelineItem{Severity: severity, Text: s.red.Redact(text)})
}

// notice adds a notification row with the severity, text and details of item.
func (s *managerSink) notice(item protocol.TimelineItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(true)
	item.Type, item.TurnID = cmp.Or(item.Type, protocol.TimelineNotification), s.turnID
	row, err := s.addRowLocked(item)
	if err != nil {
		return
	}
	s.updateLastSeq(row.Sequence)
	s.mgr.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: s.sessionID,
		TurnID:    s.turnID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

func (s *managerSink) finalize(durationMs int64, model string, usage *protocol.SessionUsage) {
	s.mgr.turnLimitsReturned(s.sessionID, s.turnID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushSecretBuffersLocked()
	s.cancelCompactionLocked()
	// Both streaming reasoning and assistant rows are persisted below with Streaming=false;
	// flush unsent deltas and timers without writing and FTS-indexing the same full text twice.
	saveReasoning := !(s.reasoningText.row != nil && s.reasoningText.row.Item.Streaming)
	s.passOnTextWithSaveLocked(true, saveReasoning, s.assistantText.row == nil)
	s.over = true
	if row := s.reasoningText.row; row != nil && row.Item.Streaming {
		s.reasoningText.syncRowText()
		s.reasoningText.unsaved = false
		row.Item.Streaming = false
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		rowCopy := *row
		s.mgr.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: s.sessionID,
			TurnID:    s.turnID,
			Row:       &rowCopy,
			Timestamp: time.Now().UTC(),
		})
	}
	s.la.mu.Lock()
	if s.la.sink == s {
		s.la.sink = nil
	}
	var cost float64
	if usage != nil {
		cost = s.la.usage.spend.cost
		if usage.TotalCostUSD > 0 {
			cost += s.la.costGrowthLocked(usage.TotalCostUSD)
		}
	}
	s.la.mu.Unlock()
	if row := s.assistantText.row; row != nil {
		s.assistantText.syncRowText()
		s.assistantText.unsaved = false
		row.Item.Streaming = false
		row.Item.TurnDurationMs = durationMs
		row.Item.TurnToolCalls = int(s.calls.Load())
		row.Item.TurnModel = model
		if usage != nil {
			uCopy := *usage
			// The provider's counter goes on over turns, and the reply tells what its own turn cost.
			uCopy.TotalCostUSD = cost
			row.Item.TurnUsage = &uCopy
		}
		_ = s.mgr.store.UpdateTimelineRow(*row)
		s.mgr.invalidateTimelineView(s.sessionID)
		rowCopy := *row
		s.mgr.broadcastStream(protocol.SessionStreamEvent{
			Type:      protocol.StreamTimeline,
			SessionID: s.sessionID,
			TurnID:    s.turnID,
			Row:       &rowCopy,
			Timestamp: time.Now().UTC(),
		})
	}
}

// buildsElsewhere tells an agent where it builds on a host with placement.builds_elsewhere. The host counts on that when it takes more sessions than it could build for.
const buildsElsewhere = `<kaji-sandbox>
This computer runs many agents and is not meant for heavy work. Run builds, test suites, linters and other long or CPU-heavy commands on a cloud node: kaji sandbox run -- '<command>'. It takes the files of this Git checkout as they are now, uncommitted changes and new files included, and returns the output and the exit code. Files that Git ignores and files that the command makes are not transferred. Read, search, edit and use Git here as usual. If the connection or your command tool ends first, the command goes on there: read the rest with the kaji sandbox attach line that was printed. If no cloud node can take it, run only what is small here, and say so.
</kaji-sandbox>`

// whereToBuildLocked is what the next prompt of a session begins with that started before placement.builds_elsewhere was set, or with the conversation of another one, and empty for all others. It goes into the prompt and not into the system prompt: that one belongs to the process of the agent, so a change would start a new process in every session and end what the agent left running. The caller holds la.mu.
func (m *Manager) whereToBuildLocked(la *liveSession) string {
	if la.toldBuilds || la.snap.ReadOnly || !m.limitConfig().Placement.BuildsElsewhere || strings.Contains(la.systemPrompt, buildsElsewhere) {
		return ""
	}
	la.toldBuilds = true
	return buildsElsewhere + "\n\n"
}
