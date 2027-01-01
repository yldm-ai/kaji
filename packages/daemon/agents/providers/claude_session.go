//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/usage"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// claudeInterruptGrace is how long an interrupted turn may take to settle before the process is killed.
	claudeInterruptGrace = 8 * time.Second
	// claudeStopTimeout bounds a stop_task request and the wait for the task to leave the inventory.
	claudeStopTimeout = 15 * time.Second
)

// Claude task types announced on task_started / background_tasks_changed.
const (
	claudeTaskTypeSubagent = "local_agent"
	claudeTaskTypeWorkflow = "local_workflow"
	claudeTaskTypeBash     = "local_bash"
	// claudeSubagentHandbackTool delivers an auto-mode subagent's report to its caller; the report is shown as the child's final message.
	claudeSubagentHandbackTool = "SubagentHandback"
)

// errClaudeSessionGone reports that a session closed or exited before a turn could start on it.
var errClaudeSessionGone = errors.New("claude session is no longer running")

// claudeSessionStore keeps one interactive stream-json Claude process per session so the harness, its background shells and its backgrounded subagents survive across turns.
type claudeSessionStore struct {
	mu        sync.Mutex
	bySession map[string]*claudeSession
	// noPartial are the commands of Claude Code releases that refused --include-partial-messages; their replies come a block at a time.
	noPartial map[string]bool
	// ended are the commands that ended with a process that was replaced, by session, until a prompt tells of them.
	ended map[string][]string
}

func (s *claudeSessionStore) takeEnded(sessionID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ended := s.ended[sessionID]
	delete(s.ended, sessionID)
	return ended
}

type claudeTurn struct {
	ctx            context.Context
	req            TurnRequest
	sink           EventSink
	result         TurnResult
	lastText       strings.Builder
	done           chan struct{}
	err            error
	autonomousDone func(TurnResult, error)
	// limitText is the text of a rate_limit API error envelope; the turn's error result then reports a usage limit instead of streaming it as a reply.
	limitText string
	// failure is the assistant message that reports any other API error, held back until the result says whether the turn failed with it.
	failure map[string]any
	// compacting marks a /compact turn (see claude_compact.go); compacted records that Claude Code reported the compact boundary.
	compacting bool
	compacted  bool
	// contextTokens is what the turn's latest main-thread API request held in the context window (see claudeContextTokens).
	contextTokens int
}

type claudeTaskInfo struct {
	ID          string
	Type        string
	Description string
}

type claudeToolInput struct {
	description string
	command     string
	// result is the beginning of what the call answered, which names the output file of a command that went to the background.
	result string
}

type claudeChildCall struct {
	name  string
	input map[string]any
}

type claudeSubagentState struct {
	declared     bool // announced through task_started, so status comes from the task protocol
	backgrounded bool
	status       protocol.ProviderSubagentStatus
	calls        map[string]claudeChildCall
	textSeq      int
	model        string // the model that wrote its last message
}

type claudeSession struct {
	provider  *ClaudeProvider
	sessionID string
	key       string
	launchEnv map[string]string // what plugins added to the environment of the process
	command   string            // the binary with its leading arguments, as in claudeSessionStore.noPartial
	cost      claudeCost        // only the read loop uses it

	cmd     *exec.Cmd
	cancel  context.CancelFunc
	stdin   io.WriteCloser
	writeMu sync.Mutex
	stderr  *lockedBuffer
	exited  chan struct{}
	tmpMCP  string

	mu                sync.Mutex
	providerSessionID string
	turn              *claudeTurn
	turnPtr           atomic.Pointer[claudeTurn]
	turnPtrInit       atomic.Bool
	lastReq           TurnRequest
	reporter          BackgroundReporter
	idleTimer         *time.Timer
	closing           bool
	controlWaiters    map[string]chan map[string]any
	openRequests      map[string]context.CancelFunc // Claude's requests that wait for an answer, by id
	// rejectedLimits holds the reset time of each rate-limit window a rate_limit_event rejected. It lives on the session rather than the turn: once Claude Code knows a window is rejected it refuses later turns locally without another event.
	rejectedLimits map[string]time.Time

	// Background inventory (background_tasks_changed) and the tool inputs that describe its items.
	liveTasks    []claudeTaskInfo
	taskTools    map[string]string // task_id -> tool_use_id
	toolInputs   map[string]claudeToolInput
	monitorTools map[string]bool
	published    []BackgroundWorkInput
	// confirmedTasks is liveTasks as of the last change already delivered to the reporter; stop waits on it so the inventory is published before a stop returns.
	confirmedTasks []claudeTaskInfo
	bgChanged      chan struct{}

	// Provider subagents keyed by the parent Task tool_use id.
	subagentTasks map[string]string // task_id -> subagent id
	subagents     map[string]*claudeSubagentState
	parentInputs  map[string]map[string]any // Task/Agent tool_use id -> input
	parentAgents  map[string]string         // Task/Agent tool_use id -> the subagent that called it, for one that another started

	// live is the reply being written (see claude_partial.go); only the read loop uses it.
	live claudeLiveMessage
	// spoke is set once the process sent a frame; only the read loop uses it.
	spoke bool
	// lastSessionID caches providerSessionID for the read loop so unchanged session_id frames skip locking and string copies.
	lastSessionID        string
	lastSessionIDPattern []byte
}

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Keep only the tail: a long-lived process must not grow stderr without bound.
	if l.b.Len() > 64*1024 {
		tail := l.b.String()[l.b.Len()-16*1024:]
		l.b.Reset()
		l.b.WriteString(tail)
	}
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

var claudeSessionJSONOpts = jsonv1.DefaultOptionsV1()

type claudeLineEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var claudeLineEncPool = sync.Pool{
	New: func() any {
		p := &claudeLineEncoder{}
		p.buf.Grow(512)
		p.enc = jsontext.NewEncoder(&p.buf, claudeSessionJSONOpts)
		return p
	},
}

// claudeSessionKey fingerprints everything passed on the command line; a turn with a different fingerprint needs a new process.
func claudeSessionKey(bin string, prefix []string, req TurnRequest, partial bool) string {
	mcp, _ := jsonv2.Marshal(req.McpServers, claudeSessionJSONOpts)
	// Process-level environment is fixed at spawn, so launch and per-agent env overrides are part of the fingerprint too (DefaultOptionsV1 sorts map keys).
	launchEnv, _ := jsonv2.Marshal(req.Launch.Env, claudeSessionJSONOpts)
	turnEnv, _ := jsonv2.Marshal(req.Env, claudeSessionJSONOpts)
	// Claude Code learns at its start whether it calls for hooks at all.
	hooks, _ := jsonv2.Marshal(claudeHooks(req), claudeSessionJSONOpts)
	// --resume is excluded: reusableFor matches the live session id separately, and it changes after the first turn.
	keyReq := req
	keyReq.Resume = nil
	args := strings.Join(claudeInteractiveArgs(prefix, keyReq, partial), "\x00")
	return strings.Join([]string{bin, req.Cwd, args, string(mcp), string(launchEnv), string(turnEnv), strings.Join(req.Wrap, "\x00"), string(hooks)}, "\x00")
}

// KeepsSessionCost reports that the session's cost goes on over turns, as claudeCost adds what a process cost to TurnRequest.CostSoFar.
func (c *ClaudeProvider) KeepsSessionCost() bool { return true }

func claudeInteractiveArgs(prefix []string, req TurnRequest, partial bool) []string {
	args := append(append([]string(nil), prefix...), "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-prompt-tool", "stdio")
	if partial {
		args = append(args, claudePartialFlag)
	}
	args = append(args, claudeOptionArgs(req)...)
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "--effort", req.ThinkingOption)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	args = append(args, addDirArgs(req.ExtraDirs)...)
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		args = append(args, "--resume", req.Resume.ProviderSessionID)
	}
	if IsFullAccessMode(req.heldMode()) && claudeRefusesFullAccess(req) {
		// Claude Code asks for each tool instead, and handleClaudeControlTool allows it without asking the user.
		return append(args, "--permission-mode", "default")
	}
	return append(args, claudeModeArgs(req)...)
}

// acquireSession returns the session's live process when it matches the turn, replacing it otherwise. Claude Code ends the commands it left running with itself, so those of a replaced process are kept for the next prompt (takeEnded).
func (c *ClaudeProvider) acquireSession(bin string, prefix []string, req TurnRequest) (*claudeSession, error) {
	command := claudeCommand(bin, prefix)
	store := &c.sessions
	store.mu.Lock()
	partial := !store.noPartial[command]
	key := claudeSessionKey(bin, prefix, req, partial)
	existing := store.bySession[req.SessionID]
	if existing != nil && !existing.reusableFor(key, req) {
		delete(store.bySession, req.SessionID)
		store.mu.Unlock()
		var ended []string
		existing.mu.Lock()
		for _, it := range existing.buildInventoryLocked() {
			ended = append(ended, cmp.Or(it.Command, it.Description, it.ID))
		}
		existing.mu.Unlock()
		existing.close()
		// The next process resumes the same conversation, so this one must be gone first.
		<-existing.exited
		store.mu.Lock()
		if len(ended) > 0 {
			if store.ended == nil {
				store.ended = make(map[string][]string)
			}
			store.ended[req.SessionID] = append(store.ended[req.SessionID], ended...)
		}
		existing = store.bySession[req.SessionID]
	}
	if existing != nil {
		store.mu.Unlock()
		return existing, nil
	}
	sess, err := c.startSession(bin, prefix, key, req, partial)
	if err != nil {
		store.mu.Unlock()
		return nil, err
	}
	if store.bySession == nil {
		store.bySession = make(map[string]*claudeSession)
	}
	store.bySession[req.SessionID] = sess
	store.mu.Unlock()
	return sess, nil
}

func (s *claudeSession) reusableFor(key string, req TurnRequest) bool {
	select {
	case <-s.exited:
		return false
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != key || s.closing {
		return false
	}
	// A variable that plugins set for the first launch only is gone from the next turn, which is no reason to start again.
	for k, v := range req.LaunchEnv {
		if had, ok := s.launchEnv[k]; !ok || had != v {
			return false
		}
	}
	want := ""
	if req.Resume != nil {
		want = req.Resume.ProviderSessionID
	}
	return want == s.providerSessionID
}

func (c *ClaudeProvider) startSession(bin string, prefix []string, key string, req TurnRequest, partial bool) (*claudeSession, error) {
	args := claudeInteractiveArgs(prefix, req, partial)
	tmpMCP := ""
	started := false
	defer func() {
		if !started && tmpMCP != "" {
			_ = os.Remove(tmpMCP)
		}
	}()
	if len(req.McpServers) > 0 {
		if f, err := writeTempMCPConfig(req.McpServers); err == nil {
			tmpMCP = f
			args = append(args, "--mcp-config", f)
		}
	}
	pctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(pctx, bin, args...)
	// Claude Code ends its background shells when it is terminated; they run in process groups of their own, so killing it would leave them behind.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = harnessExitGrace
	cmd.Dir = req.Cwd
	applyClaudeDeprecatedAdvisorDefault(cmd)
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	applyClaudeText(cmd, req)
	applyLaunch(cmd, req)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	cost := newClaudeCost(req)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start claude interactive: %w", err)
	}
	started = true
	trackHarness(cmd, req.SessionID)
	s := &claudeSession{
		provider:       c,
		sessionID:      req.SessionID,
		key:            key,
		launchEnv:      req.LaunchEnv,
		command:        claudeCommand(bin, prefix),
		cost:           cost,
		cmd:            cmd,
		cancel:         cancel,
		stdin:          stdin,
		stderr:         stderr,
		exited:         make(chan struct{}),
		tmpMCP:         tmpMCP,
		controlWaiters: make(map[string]chan map[string]any),
		openRequests:   make(map[string]context.CancelFunc),
		taskTools:      make(map[string]string),
		toolInputs:     make(map[string]claudeToolInput),
		monitorTools:   make(map[string]bool),
		bgChanged:      make(chan struct{}),
		subagentTasks:  make(map[string]string),
		subagents:      make(map[string]*claudeSubagentState),
		parentInputs:   make(map[string]map[string]any),
		parentAgents:   make(map[string]string),
	}
	if req.Resume != nil {
		s.providerSessionID = req.Resume.ProviderSessionID
	}
	go s.readLoop(stdout)
	if hooks := claudeHooks(req); hooks != nil {
		// Claude Code reads this before the first prompt, which is written after it.
		s.writeLine(map[string]any{"type": "control_request", "request_id": "kaji-hooks", "request": map[string]any{"subtype": "initialize", "hooks": hooks}})
	}
	return s, nil
}

func (c *ClaudeProvider) dropSession(s *claudeSession) {
	c.sessions.mu.Lock()
	if c.sessions.bySession[s.sessionID] == s {
		delete(c.sessions.bySession, s.sessionID)
	}
	c.sessions.mu.Unlock()
	s.close()
}

// CloseSession releases a session's Claude process together with its background shells and subagents.
func (c *ClaudeProvider) CloseSession(sessionID string) {
	c.sessions.mu.Lock()
	s := c.sessions.bySession[sessionID]
	delete(c.sessions.bySession, sessionID)
	delete(c.sessions.ended, sessionID)
	c.sessions.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// stopHelpers closes every session's Claude process on daemon shutdown. A replaced registry (force false) leaves them alone: a turn may still be running on one, and idle sessions expire on their own.
func (c *ClaudeProvider) stopHelpers(force bool) {
	if !force {
		return
	}
	c.sessions.mu.Lock()
	sessions := make([]*claudeSession, 0, len(c.sessions.bySession))
	for id, s := range c.sessions.bySession {
		sessions = append(sessions, s)
		delete(c.sessions.bySession, id)
	}
	c.sessions.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
	for _, s := range sessions {
		<-s.exited
	}
}

// StopBackgroundWork asks Claude to stop one background task (stop_task) and waits until it leaves the inventory.
func (c *ClaudeProvider) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	c.sessions.mu.Lock()
	s := c.sessions.bySession[sessionID]
	c.sessions.mu.Unlock()
	if s == nil || !s.canStop(itemID) {
		return errors.New("background work is no longer available")
	}
	ctx, cancel := context.WithTimeout(ctx, claudeStopTimeout)
	defer cancel()
	if _, err := s.control(ctx, "stop_task", map[string]any{"task_id": itemID}); err != nil {
		return fmt.Errorf("stop background task: %w", err)
	}
	for {
		s.mu.Lock()
		live := false
		for _, t := range s.confirmedTasks {
			if t.ID == itemID {
				live = true
				break
			}
		}
		changed := s.bgChanged
		s.mu.Unlock()
		if !live {
			return nil
		}
		select {
		case <-changed:
		case <-s.exited:
			return nil
		case <-ctx.Done():
			return errors.New("background task stop was not confirmed in time")
		}
	}
}

func (s *claudeSession) canStop(itemID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.buildInventoryLocked() {
		if it.ID == itemID && it.CanStop {
			return true
		}
	}
	return false
}

// close asks the process to end and does not wait for it: the read loop, which sees it exit, can be what closes the session.
func (s *claudeSession) close() {
	s.mu.Lock()
	s.closing = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()
	// Not under writeMu: a write to a process that no longer reads holds it until the process is gone.
	s.cancel()
	_ = s.stdin.Close()
}

func (s *claudeSession) writeLine(v any) {
	pe := claudeLineEncPool.Get().(*claudeLineEncoder)
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, claudeSessionJSONOpts)
	if err := jsonv2.MarshalEncode(pe.enc, v); err != nil {
		if pe.buf.Cap() <= 256*1024 {
			pe.buf.Reset()
			claudeLineEncPool.Put(pe)
		}
		return
	}
	b := pe.buf.Bytes()
	if len(b) == 0 || b[len(b)-1] != '\n' {
		pe.buf.WriteByte('\n')
		b = pe.buf.Bytes()
	}
	s.writeMu.Lock()
	_, _ = s.stdin.Write(b)
	s.writeMu.Unlock()
	if pe.buf.Cap() <= 256*1024 {
		pe.buf.Reset()
		claudeLineEncPool.Put(pe)
	}
}

// control sends a control_request to Claude and waits for its control_response.
func (s *claudeSession) control(ctx context.Context, subtype string, fields map[string]any) (map[string]any, error) {
	reqID := "kaji-" + uuid.NewString()[:8]
	ch := make(chan map[string]any, 1)
	s.mu.Lock()
	s.controlWaiters[reqID] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.controlWaiters, reqID)
		s.mu.Unlock()
	}()
	request := map[string]any{"subtype": subtype}
	for k, v := range fields {
		request[k] = v
	}
	s.writeLine(map[string]any{"type": "control_request", "request_id": reqID, "request": request})
	select {
	case resp := <-ch:
		if sub, _ := resp["subtype"].(string); sub == "error" {
			msg, _ := resp["error"].(string)
			if msg == "" {
				msg = subtype + " failed"
			}
			return resp, errors.New(msg)
		}
		return resp, nil
	case <-s.exited:
		return nil, errors.New("claude process exited")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *claudeSession) interrupt() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), claudeInterruptGrace)
		defer cancel()
		_, _ = s.control(ctx, "interrupt", nil)
	}()
}

// runTurn drives one user turn over the session and blocks until its result, an abort, or process exit.
func (s *claudeSession) runTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	return s.run(&claudeTurn{ctx: ctx, req: req, sink: sink, done: make(chan struct{})})
}

// run sends turn's prompt and blocks until its result, an abort, or process exit.
func (s *claudeSession) run(turn *claudeTurn) (TurnResult, error) {
	ctx, req := turn.ctx, turn.req
	s.mu.Lock()
	if s.closing {
		// terminate already ran (or is about to), so nothing would ever settle this turn.
		s.mu.Unlock()
		return TurnResult{}, errClaudeSessionGone
	}
	if s.turn != nil {
		s.mu.Unlock()
		return TurnResult{}, errors.New("claude session is already running a turn")
	}
	s.setTurnLocked(turn)
	s.lastReq = req
	if req.Background != nil {
		s.reporter = req.Background
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()

	// Written on the side, as a process that does not read yet would keep a stopped turn waiting here.
	written := make(chan struct{})
	go func() {
		defer close(written)
		s.writeLine(map[string]any{
			"type": "user",
			"message": map[string]any{
				"role":    "user",
				"content": claudeContent(req),
			},
		})
	}()

	select {
	case <-turn.done:
		return turn.result, turn.err
	case <-ctx.Done():
	}
	go func() {
		// An interrupt that overtook its prompt would stop nothing.
		<-written
		s.interrupt()
	}()
	grace := time.NewTimer(claudeInterruptGrace)
	defer grace.Stop()
	select {
	case <-turn.done:
	case <-grace.C:
		s.provider.dropSession(s)
		<-turn.done
	}
	s.emit(s.cancelForegroundSubagents())
	return turn.result, ctx.Err()
}

func (s *claudeSession) setTurnLocked(t *claudeTurn) {
	s.turn = t
	s.turnPtr.Store(t)
	s.turnPtrInit.Store(true)
}

func (s *claudeSession) readLoop(stdout io.Reader) {
	for raw := range stdiorpc.NewLineReader(stdout).Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		s.handleRawLine(line)
	}
	waitErr := s.cmd.Wait()
	untrackHarness(s.cmd)
	s.terminate(waitErr)
}

func (s *claudeSession) handleRawLine(raw []byte) {
	if s.tryHandleFastStreamEvent(raw) {
		return
	}
	var ev map[string]any
	if err := jsonv2.Unmarshal(raw, &ev, jsonv2Compat); err != nil {
		return
	}
	s.handle(ev)
}

// terminate settles everything the process owned once it exits.
func (s *claudeSession) terminate(waitErr error) {
	if s.tmpMCP != "" {
		_ = os.Remove(s.tmpMCP)
	}
	s.provider.sessionsForget(s)
	refused := s.refusedPartial()
	s.mu.Lock()
	turn := s.turn
	s.setTurnLocked(nil)
	closing := s.closing
	// Mark the session closed so a turn that acquired it just before the exit is refused instead of waiting forever.
	s.closing = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	hadInventory := len(s.published) > 0
	s.liveTasks = nil
	s.confirmedTasks = nil
	s.published = nil
	reporter := s.reporter
	var events []SubagentEvent
	ended := protocol.ProviderSubagentFailed
	if closing {
		ended = protocol.ProviderSubagentCanceled
	}
	for id, st := range s.subagents {
		if st.status == protocol.ProviderSubagentRunning {
			st.status = ended
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: ended})
		}
	}
	close(s.bgChanged)
	s.bgChanged = make(chan struct{})
	s.mu.Unlock()
	close(s.exited)

	if reporter != nil {
		if hadInventory {
			reporter.OnBackgroundWork(nil)
		}
		for _, ev := range events {
			reporter.OnSubagent(ev)
		}
	}
	if turn != nil {
		var err error
		switch {
		case turn.ctx != nil && turn.ctx.Err() != nil:
			err = turn.ctx.Err()
		case closing:
			err = errors.New("claude session closed")
		case refused:
			// The process never read the prompt, so the turn is started again without the flag.
			err = errClaudeSessionGone
		default:
			msg := strings.TrimSpace(s.stderr.String())
			if msg == "" && waitErr != nil {
				msg = waitErr.Error()
			}
			if msg == "" {
				msg = "claude exited before the turn completed"
			}
			err = claudeExitError(msg)
		}
		s.finishTurn(turn, err)
	}
}

func (c *ClaudeProvider) sessionsForget(s *claudeSession) {
	c.sessions.mu.Lock()
	if c.sessions.bySession[s.sessionID] == s {
		delete(c.sessions.bySession, s.sessionID)
	}
	c.sessions.mu.Unlock()
}

// finishTurn settles turn; only the read loop calls it.
func (s *claudeSession) finishTurn(turn *claudeTurn, err error) {
	s.live = claudeLiveMessage{}
	if turn.lastText.Len() > 0 {
		turn.result.LastText = turn.lastText.String()
	}
	s.mu.Lock()
	if s.turn == turn {
		s.setTurnLocked(nil)
	}
	if s.providerSessionID != "" {
		turn.result.Persistence = &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: s.providerSessionID}
	}
	turn.err = err
	s.armIdleLocked()
	s.mu.Unlock()
	close(turn.done)
	if turn.autonomousDone != nil {
		turn.autonomousDone(turn.result, err)
	}
}

// armIdleLocked releases the process once it had no turn, no background task and no running subagent for the time its last turn asked for.
func (s *claudeSession) armIdleLocked() {
	if s.closing {
		return
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	if after := cmp.Or(s.lastReq.IdleRelease, protocol.DefaultAgentIdleMinutes*time.Minute); after > 0 {
		s.idleTimer = time.AfterFunc(after, s.idleCheck)
	}
}

func (s *claudeSession) idleCheck() {
	s.mu.Lock()
	busy := s.turn != nil || len(s.liveTasks) > 0
	for _, st := range s.subagents {
		if st.status == protocol.ProviderSubagentRunning {
			busy = true
		}
	}
	if busy || s.closing {
		if !s.closing {
			s.armIdleLocked()
		}
		s.mu.Unlock()
		return
	}
	s.idleTimer = nil
	// Close under the same lock as the busy check so a turn racing the release is refused and retried on a fresh process.
	s.closing = true
	s.mu.Unlock()
	s.provider.dropSession(s)
}

// activeTurn returns the running turn, opening an autonomous one when Claude starts work on its own.
func (s *claudeSession) activeTurn() *claudeTurn {
	s.mu.Lock()
	if s.turn != nil || s.closing {
		t := s.turn
		s.mu.Unlock()
		return t
	}
	starter, _ := s.reporter.(AutonomousTurnStarter)
	req := s.lastReq
	s.mu.Unlock()
	if starter == nil {
		return nil
	}
	ctx, sink, done, ok := starter.StartAutonomousTurn()
	if !ok {
		return nil
	}
	turn := &claudeTurn{ctx: ctx, req: req, sink: sink, done: make(chan struct{}), autonomousDone: done}
	s.mu.Lock()
	if s.turn != nil {
		s.mu.Unlock()
		done(TurnResult{}, nil)
		return s.currentTurn()
	}
	s.setTurnLocked(turn)
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-turn.done:
			return
		}
		s.interrupt()
		// Like a user turn, an autonomous turn that does not settle after the interrupt releases the process so the agent leaves the running state.
		grace := time.NewTimer(claudeInterruptGrace)
		defer grace.Stop()
		select {
		case <-turn.done:
		case <-grace.C:
			s.provider.dropSession(s)
		}
	}()
	return turn
}

func (s *claudeSession) currentTurn() *claudeTurn {
	if s.turnPtrInit.Load() {
		return s.turnPtr.Load()
	}
	s.mu.Lock()
	t := s.turn
	s.mu.Unlock()
	return t
}

func (s *claudeSession) handle(ev map[string]any) {
	s.spoke = true
	if sid, _ := ev["session_id"].(string); sid != "" {
		s.mu.Lock()
		s.providerSessionID = sid
		s.mu.Unlock()
	}
	typ, _ := ev["type"].(string)
	switch typ {
	case "rate_limit_event":
		// Claude Code reports account utilization once per query after its first API response; it is the only usage a turn reports without spending the usage endpoint's rate limit.
		if turn := s.currentTurn(); turn != nil {
			observeUsage(turn.sink, usage.Observation{Provider: "claude", Windows: readClaudeRateLimitUsage(ev["rate_limit_info"])})
		}
		s.trackRateLimitRejection(ev["rate_limit_info"])
	case "control_request":
		reqID, _ := ev["request_id"].(string)
		// Kept before the next line is read, which may already withdraw the request.
		withdrawn, withdraw := context.WithCancel(context.Background())
		s.mu.Lock()
		s.openRequests[reqID] = withdraw
		s.mu.Unlock()
		go func() {
			s.handleControlRequest(withdrawn, reqID, ev)
			s.mu.Lock()
			delete(s.openRequests, reqID)
			s.mu.Unlock()
			withdraw()
		}()
	case "control_cancel_request":
		// Claude no longer waits for the answer, for example because a hook gave it or the subagent that asked was stopped.
		reqID, _ := ev["request_id"].(string)
		s.mu.Lock()
		withdraw := s.openRequests[reqID]
		s.mu.Unlock()
		if withdraw != nil {
			withdraw()
		}
	case "control_response":
		resp, _ := ev["response"].(map[string]any)
		reqID, _ := resp["request_id"].(string)
		s.mu.Lock()
		ch := s.controlWaiters[reqID]
		s.mu.Unlock()
		if ch != nil {
			select {
			case ch <- resp:
			default:
			}
		}
	case "system":
		s.handleSystem(ev)
	case "stream_event":
		s.handlePartial(ev)
	case "assistant", "user":
		s.observeTools(ev)
		if parent, _ := ev["parent_tool_use_id"].(string); parent != "" {
			s.emit(s.handleSidechain(parent, typ, ev))
			return
		}
		if typ == "user" && !hasToolResult(ev) {
			// Plain user frames are prompt echoes or queued task notifications; neither is turn output.
			return
		}
		if turn := s.activeTurn(); turn != nil {
			if apiErr, _ := ev["error"].(string); typ == "assistant" && apiErr == "rate_limit" {
				// Claude Code reports a refused request as an assistant message carrying the error; the turn's error result settles it as a usage limit.
				turn.limitText = assistantText(ev)
				return
			} else if typ == "assistant" && apiErr != "" && apiErr != "max_output_tokens" {
				turn.failure = ev
				return
			}
			if typ == "assistant" {
				if n := claudeContextTokens(ev); n > 0 {
					turn.contextTokens = n
				}
			}
			s.dispatch(turn, typ, ev)
		}
	case "result":
		turn := s.currentTurn()
		if turn == nil {
			return
		}
		if cost, ok := ev["total_cost_usd"].(float64); ok {
			u := protocol.SessionUsage{TotalCostUSD: s.cost.total(cost)}
			claudeResultUsage(ev, &u)
			// A /compact turn's own request says nothing about the compacted context, which the compaction row reports instead.
			if window := claudeContextWindow(ev); window > 0 && turn.contextTokens > 0 && !turn.compacting {
				u.ContextWindowMaxTokens = window
				u.ContextWindowUsed = turn.contextTokens
			}
			turn.result.Usage = &u
			turn.sink.OnUsage(u)
		}
		s.emit(s.settleUndeclaredSubagents())
		if isErr, _ := ev["is_error"].(bool); turn.failure != nil && !isErr {
			// The turn went well after all, so the message was one of its replies.
			s.dispatch(turn, "assistant", turn.failure)
		}
		var err error
		if turn.autonomousDone != nil && turn.ctx.Err() != nil {
			// An aborted autonomous turn settles as canceled; user turns report their own cancellation from runTurn.
			err = turn.ctx.Err()
		} else if lostErr := claudeLostSession(ev); lostErr != nil && turn.ctx.Err() == nil {
			err = lostErr
		} else if limitErr := s.usageLimitResult(turn, ev); limitErr != nil {
			err = limitErr
		} else if apiErr := failedResult(turn, ev); apiErr != nil {
			err = apiErr
		} else if turn.compacting && !turn.compacted && turn.ctx.Err() == nil {
			err = compactNotDone(ev)
		}
		s.finishTurn(turn, err)
	}
}

func hasToolResult(ev map[string]any) bool {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	for _, b := range content {
		if block, _ := b.(map[string]any); block["type"] == "tool_result" {
			return true
		}
	}
	return false
}

// handleControlRequest answers a request of Claude's, until withdrawn ends. Claude waits for every one of them, so one that Kaji does not know is refused.
func (s *claudeSession) handleControlRequest(withdrawn context.Context, reqID string, ev map[string]any) {
	creq, _ := ev["request"].(map[string]any)
	switch subtype, _ := creq["subtype"].(string); subtype {
	case "can_use_tool":
	case "hook_callback":
		in, _ := creq["input"].(map[string]any)
		when, _ := creq["callback_id"].(string)
		ctx, req, sink, end := s.asking(withdrawn)
		defer end()
		answer := claudeHookAnswer(ctx, req, sink, when, in)
		if withdrawn.Err() == nil {
			s.writeLine(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": answer}})
		}
		return
	case "elicitation":
		// Kaji has no form for what an MCP server asks through Claude.
		s.writeLine(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": map[string]any{"action": "decline"}}})
		return
	default:
		s.writeLine(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": reqID, "error": "Unsupported control request subtype: " + subtype}})
		return
	}
	toolName, _ := creq["tool_name"].(string)
	input, _ := creq["input"].(map[string]any)
	ctx, req, _, end := s.asking(withdrawn)
	defer end()
	s.provider.handleClaudeControlTool(ctx, reqID, toolName, input, req, func(answer any) {
		if withdrawn.Err() == nil {
			s.writeLine(answer)
		}
	})
}

// asking returns the turn that a request of Claude's belongs to: its context, which ends with withdrawn as well, its request and its sink, nil between turns. end releases the context.
func (s *claudeSession) asking(withdrawn context.Context) (ctx context.Context, req TurnRequest, sink EventSink, end func()) {
	s.mu.Lock()
	turn := s.turn
	req = s.lastReq
	s.mu.Unlock()
	ctx = withdrawn
	if turn != nil {
		ctx, req, sink = turn.ctx, turn.req, turn.sink
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(withdrawn, cancel)
	if turn == nil {
		// A backgrounded subagent can ask for a tool after the parent turn ended; the prompt lives until the session closes.
		go func() {
			select {
			case <-s.exited:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, req, sink, func() {
		stop()
		cancel()
	}
}

// dispatch maps a main-thread frame to the turn's sink.
func (s *claudeSession) dispatch(turn *claudeTurn, typ string, ev map[string]any) {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	msgID, _ := msg["id"].(string)
	for _, blockAny := range content {
		block, _ := blockAny.(map[string]any)
		btype, _ := block["type"].(string)
		switch {
		case typ == "assistant" && btype == "thinking":
			if t, _ := block["thinking"].(string); t != "" {
				if rest := s.live.rest(msgID, btype, t); rest != "" {
					turn.sink.OnReasoningDelta(rest)
				}
			}
		case typ == "assistant" && btype == "text":
			if t, _ := block["text"].(string); t != "" {
				if rest := s.live.rest(msgID, btype, t); rest != "" {
					turn.sink.OnAssistantDelta(rest)
				}
				turn.lastText.WriteString(t)
			}
		case typ == "assistant" && btype == "tool_use":
			id, _ := block["id"].(string)
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			detail := normalizeToolDetail(name, input)
			if detail.Type == protocol.ToolDetailSubAgent {
				detail.SubAgentID = id
				s.mu.Lock()
				s.parentInputs[id] = input
				s.mu.Unlock()
			}
			s.live.cutOff = false // what follows a tool call is a new row
			s.live.finishTool(id)
			turn.sink.OnToolCallStart(id, name, detail)
		case typ == "user" && btype == "tool_result":
			callID, _ := block["tool_use_id"].(string)
			isErr, _ := block["is_error"].(bool)
			status := protocol.ToolCallCompleted
			if isErr {
				status = protocol.ToolCallFailed
			}
			turn.sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailPlainText,
				Output:   stringifyToolContent(block["content"]),
				Pictures: turn.req.Pictures.keep(block["content"]),
			})
		}
	}
}

// observeTools records Bash/Monitor inputs so background shells show their command and monitors their kind.
func (s *claudeSession) observeTools(ev map[string]any) {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	changed := false
	s.mu.Lock()
	for _, b := range content {
		block, _ := b.(map[string]any)
		if block["type"] == "tool_result" {
			id, _ := block["tool_use_id"].(string)
			if in, ok := s.toolInputs[id]; ok {
				if text := stringifyToolContent(block["content"]); strings.Contains(text[:min(len(text), claudeResultHead)], claudeOutputMark) {
					in.result = strings.Clone(text[:min(len(text), claudeResultHead)])
					s.toolInputs[id] = in
					changed = true
				}
			}
			continue
		}
		if block["type"] != "tool_use" {
			continue
		}
		name, _ := block["name"].(string)
		id, _ := block["id"].(string)
		if id == "" || (name != "Bash" && name != "Monitor") {
			continue
		}
		input, _ := block["input"].(map[string]any)
		next := claudeToolInput{
			description: strings.TrimSpace(firstString(input, "description")),
			command:     strings.TrimSpace(firstString(input, "command")),
			result:      s.toolInputs[id].result,
		}
		if name == "Monitor" && !s.monitorTools[id] {
			s.monitorTools[id] = true
			changed = true
		}
		if s.toolInputs[id] != next {
			s.toolInputs[id] = next
			changed = true
		}
	}
	var items []BackgroundWorkInput
	publish := false
	if changed && len(s.liveTasks) > 0 {
		items, publish = s.refreshInventoryLocked()
	}
	reporter := s.reporter
	s.mu.Unlock()
	if publish && reporter != nil {
		reporter.OnBackgroundWork(items)
	}
}

func (s *claudeSession) handleSystem(ev map[string]any) {
	subtype, _ := ev["subtype"].(string)
	switch subtype {
	case "init":
		if turn := s.currentTurn(); turn != nil {
			list, _ := ev["mcp_servers"].([]any)
			for _, it := range list {
				server, _ := it.(map[string]any)
				switch firstString(server, "status") {
				case "failed":
					reportMcpFailure(turn.sink, turn.req, firstString(server, "name"), "")
				case "needs-auth":
					reportMcpFailure(turn.sink, turn.req, firstString(server, "name"), "it asks for a sign-in: sign in to it in Settings > MCP servers or with kaji mcp login")
				}
			}
		}
	case "background_tasks_changed":
		rawTasks, _ := ev["tasks"].([]any)
		tasks := make([]claudeTaskInfo, 0, len(rawTasks))
		for _, rt := range rawTasks {
			m, _ := rt.(map[string]any)
			id, _ := m["task_id"].(string)
			if id == "" {
				continue
			}
			typ, _ := m["task_type"].(string)
			desc, _ := m["description"].(string)
			tasks = append(tasks, claudeTaskInfo{ID: id, Type: typ, Description: strings.TrimSpace(desc)})
		}
		s.mu.Lock()
		events := s.trackBackgroundSubagentsLocked(s.liveTasks, tasks)
		s.liveTasks = tasks
		items, publish := s.refreshInventoryLocked()
		reporter := s.reporter
		s.mu.Unlock()
		if publish && reporter != nil {
			reporter.OnBackgroundWork(items)
		}
		s.emit(events)
		s.mu.Lock()
		s.confirmedTasks = tasks
		close(s.bgChanged)
		s.bgChanged = make(chan struct{})
		s.mu.Unlock()
	case "compact_boundary":
		if turn := s.currentTurn(); turn != nil && turn.compacting {
			turn.compacted = true
			turn.result.Compaction = readClaudeCompactBoundary(ev)
		} else if parent, _ := ev["parent_tool_use_id"].(string); turn != nil && parent == "" {
			reportCompaction(turn.sink, readClaudeCompactBoundary(ev))
		}
	case "task_started":
		s.emit(s.observeTaskStarted(ev))
	case "task_updated":
		taskID, _ := ev["task_id"].(string)
		patch, _ := ev["patch"].(map[string]any)
		s.mu.Lock()
		id := s.subagentTasks[taskID]
		st := s.subagents[id]
		var events []SubagentEvent
		if st != nil {
			if bg, ok := patch["is_backgrounded"].(bool); ok {
				if bg && !st.backgrounded {
					events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Background: true})
				}
				st.backgrounded = bg
			}
			if status := mapClaudeTaskStatus(firstString(patch, "status")); status != "" && status != st.status {
				st.status = status
				events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: status})
			}
		}
		s.mu.Unlock()
		s.emit(events)
	case "task_notification":
		taskID, _ := ev["task_id"].(string)
		s.mu.Lock()
		id := s.subagentTasks[taskID]
		st := s.subagents[id]
		var events []SubagentEvent
		if st != nil {
			if status := mapClaudeTaskStatus(firstString(ev, "status")); status != "" && status != st.status {
				st.status = status
				events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: status})
			}
		}
		s.mu.Unlock()
		s.emit(events)
	}
}

// trackBackgroundSubagentsLocked compares the list of background tasks with the one before it. A listed subagent goes on after its turn. One that left the list without an end of its own (its process died, or it was paused) no longer runs; Claude Code reports a proper end before it shortens the list.
func (s *claudeSession) trackBackgroundSubagentsLocked(before, now []claudeTaskInfo) []SubagentEvent {
	var events []SubagentEvent
	listed := make(map[string]bool, len(now))
	for _, t := range now {
		listed[t.ID] = true
		id := s.subagentTasks[t.ID]
		if st := s.subagents[id]; st != nil && !st.backgrounded {
			st.backgrounded = true
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Background: true})
		}
	}
	for _, t := range before {
		id := s.subagentTasks[t.ID]
		if st := s.subagents[id]; st != nil && !listed[t.ID] && st.status == protocol.ProviderSubagentRunning {
			st.status = protocol.ProviderSubagentCanceled
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: st.status})
		}
	}
	return events
}

// mapClaudeTaskStatus maps Claude task statuses onto subagent statuses; killed and stopped are cancellations, not failures.
func mapClaudeTaskStatus(status string) protocol.ProviderSubagentStatus {
	switch status {
	case "pending", "running", "paused":
		return protocol.ProviderSubagentRunning
	case "completed":
		return protocol.ProviderSubagentCompleted
	case "failed":
		return protocol.ProviderSubagentFailed
	case "killed", "stopped":
		return protocol.ProviderSubagentCanceled
	default:
		return ""
	}
}

func (s *claudeSession) observeTaskStarted(ev map[string]any) []SubagentEvent {
	taskID, _ := ev["task_id"].(string)
	toolUseID, _ := ev["tool_use_id"].(string)
	taskType, _ := ev["task_type"].(string)
	subagentType := strings.TrimSpace(firstString(ev, "subagent_type"))
	description := strings.TrimSpace(firstString(ev, "description"))
	backgrounded, _ := ev["is_backgrounded"].(bool)
	if taskID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if toolUseID != "" {
		s.taskTools[taskID] = toolUseID
	}
	// task_type separates subagents from background shells; releases without it only announce a subagent_type for subagents.
	isSubagent := taskType == claudeTaskTypeSubagent || taskType == claudeTaskTypeWorkflow || (taskType == "" && subagentType != "")
	if !isSubagent || toolUseID == "" {
		return nil
	}
	s.subagentTasks[taskID] = toolUseID
	st := s.subagentStateLocked(toolUseID)
	st.declared = true
	// The task can be on the list of background tasks before it is announced; workflows carry no flag of their own.
	st.backgrounded = backgrounded || slices.ContainsFunc(s.liveTasks, func(t claudeTaskInfo) bool { return t.ID == taskID })
	st.status = protocol.ProviderSubagentRunning
	title := subagentType
	if title == "" && taskType == claudeTaskTypeWorkflow {
		title = "Workflow"
	}
	if title == "" {
		title = firstString(s.parentInputs[toolUseID], "subagent_type", "name")
	}
	if title == "" {
		title = "Claude subagent"
	}
	if description == "" {
		description = firstString(s.parentInputs[toolUseID], "description")
	}
	return []SubagentEvent{{
		Type:             SubagentUpsert,
		ID:               toolUseID,
		Title:            title,
		Description:      description,
		Status:           protocol.ProviderSubagentRunning,
		ToolCallID:       toolUseID,
		Cwd:              s.lastReq.Cwd,
		Background:       st.backgrounded,
		ParentSubagentID: s.parentAgents[toolUseID],
	}}
}

func (s *claudeSession) subagentStateLocked(id string) *claudeSubagentState {
	st := s.subagents[id]
	if st == nil {
		st = &claudeSubagentState{status: protocol.ProviderSubagentRunning, calls: make(map[string]claudeChildCall)}
		s.subagents[id] = st
	}
	return st
}

// handleSidechain maps a frame a subagent emitted (parent_tool_use_id set) onto that subagent's own timeline.
func (s *claudeSession) handleSidechain(parentID, typ string, ev map[string]any) []SubagentEvent {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	msgID, _ := msg["id"].(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	st, known := s.subagents[parentID]
	if !known {
		st = s.subagentStateLocked(parentID)
		input := s.parentInputs[parentID]
		title := firstString(input, "subagent_type", "name")
		if title == "" {
			title = "Claude subagent"
		}
		events = append(events, SubagentEvent{
			Type:             SubagentUpsert,
			ID:               parentID,
			Title:            title,
			Description:      firstString(input, "description"),
			Status:           protocol.ProviderSubagentRunning,
			ToolCallID:       parentID,
			Cwd:              s.lastReq.Cwd,
			ParentSubagentID: s.parentAgents[parentID],
		})
	}
	// The answer names the model that wrote it, which can be another one than the prompt asked for. Claude Code puts its own error messages under "<synthetic>".
	if model := firstString(msg, "model"); typ == "assistant" && model != "" && model != st.model && !strings.HasPrefix(model, "<") {
		st.model = model
		events = append(events, SubagentEvent{Type: SubagentUpsert, ID: parentID, Subtitle: claudeModelName(model)})
	}
	timeline := func(item protocol.TimelineItem) {
		it := item
		events = append(events, SubagentEvent{Type: SubagentTimeline, ID: parentID, Item: &it})
	}
	nextTextID := func(kind string) string {
		st.textSeq++
		if msgID != "" {
			return fmt.Sprintf("%s-%s-%d", msgID, kind, st.textSeq)
		}
		return fmt.Sprintf("%s-%s-%d", parentID, kind, st.textSeq)
	}
	for _, blockAny := range content {
		block, _ := blockAny.(map[string]any)
		btype, _ := block["type"].(string)
		switch {
		case typ == "assistant" && btype == "text":
			if t := strings.TrimSpace(firstString(block, "text")); t != "" {
				timeline(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: nextTextID("text"), Text: t})
			}
		case typ == "assistant" && btype == "thinking":
			if t := strings.TrimSpace(firstString(block, "thinking")); t != "" {
				timeline(protocol.TimelineItem{Type: protocol.TimelineReasoning, ID: nextTextID("reasoning"), Text: t})
			}
		case typ == "assistant" && (btype == "tool_use" || btype == "mcp_tool_use" || btype == "server_tool_use"):
			id, _ := block["id"].(string)
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			if id == "" || name == "" {
				continue
			}
			if name == claudeSubagentHandbackTool {
				st.calls[id] = claudeChildCall{name: name}
				if report := strings.TrimSpace(firstString(input, "message")); report != "" {
					timeline(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: id, Text: report})
				}
				continue
			}
			st.calls[id] = claudeChildCall{name: name, input: input}
			detail := sidechainToolDetail(id, name, input)
			if detail.SubAgentID != "" {
				s.parentInputs[id], s.parentAgents[id] = input, parentID
			}
			timeline(protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         id,
				CallID:     id,
				ToolName:   name,
				ToolStatus: protocol.ToolCallRunning,
				Detail:     detail,
			})
		case typ == "user" && btype == "tool_result":
			callID, _ := block["tool_use_id"].(string)
			call, ok := st.calls[callID]
			if !ok || call.name == claudeSubagentHandbackTool {
				continue
			}
			delete(st.calls, callID)
			status := protocol.ToolCallCompleted
			if isErr, _ := block["is_error"].(bool); isErr {
				status = protocol.ToolCallFailed
			}
			detail := sidechainToolDetail(callID, call.name, call.input)
			detail.Output = stringifyToolContent(block["content"])
			detail.Pictures = s.lastReq.Pictures.keep(block["content"])
			timeline(protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         callID,
				CallID:     callID,
				ToolName:   call.name,
				ToolStatus: status,
				Detail:     detail,
			})
		}
	}
	return events
}

// sidechainToolDetail is the detail of a subagent's call id, which names the subagent that a Task/Agent call starts in turn.
func sidechainToolDetail(id, name string, input map[string]any) *protocol.ToolCallDetail {
	detail := normalizeToolDetail(name, input)
	if detail.Type == protocol.ToolDetailSubAgent {
		detail.SubAgentID = id
	}
	return detail
}

// settleUndeclaredSubagents completes subagents seen only through sidechain frames when the parent turn ends; older releases announce no task lifecycle, so the turn's end is the only completion signal.
func (s *claudeSession) settleUndeclaredSubagents() []SubagentEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	for id, st := range s.subagents {
		if !st.declared && st.status == protocol.ProviderSubagentRunning {
			st.status = protocol.ProviderSubagentCompleted
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: protocol.ProviderSubagentCompleted})
		}
	}
	return events
}

// cancelForegroundSubagents marks the subagents an aborted turn was running in the foreground as canceled; backgrounded ones outlive the turn.
func (s *claudeSession) cancelForegroundSubagents() []SubagentEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	for id, st := range s.subagents {
		if st.backgrounded || st.status != protocol.ProviderSubagentRunning {
			continue
		}
		st.status = protocol.ProviderSubagentCanceled
		events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: protocol.ProviderSubagentCanceled})
	}
	return events
}

func (s *claudeSession) emit(events []SubagentEvent) {
	if len(events) == 0 {
		return
	}
	s.mu.Lock()
	reporter := s.reporter
	s.mu.Unlock()
	if reporter == nil {
		return
	}
	for _, ev := range events {
		reporter.OnSubagent(ev)
	}
}

// buildInventoryLocked maps live tasks to background work. Subagents and workflows live in the subagent track instead.
func (s *claudeSession) buildInventoryLocked() []BackgroundWorkInput {
	items := make([]BackgroundWorkInput, 0, len(s.liveTasks))
	for _, t := range s.liveTasks {
		if t.Type == claudeTaskTypeSubagent || t.Type == claudeTaskTypeWorkflow {
			continue
		}
		item := BackgroundWorkInput{ID: t.ID, Kind: protocol.BackgroundWorkKindOther, Description: t.Description, CanStop: t.Type == claudeTaskTypeBash}
		if t.Type == claudeTaskTypeBash {
			item.Kind = protocol.BackgroundWorkKindShell
		}
		tool := s.taskTools[t.ID]
		if s.monitorTools[tool] {
			item.Kind = protocol.BackgroundWorkKindMonitor
		}
		if in, ok := s.toolInputs[tool]; ok {
			if in.description != "" {
				item.Description = in.description
			}
			if in.command != "" {
				item.Command = in.command
			}
			item.OutputFile = claudeOutputFile(in.result, t.ID)
		}
		items = append(items, item)
	}
	return items
}

const (
	// claudeOutputMark stands before the output file in the answer to a command that goes on in the background.
	claudeOutputMark = "Output is being written to: "
	// claudeResultHead is how much of an answer is searched for it.
	claudeResultHead = 4 << 10
)

// claudeOutputFile is the file that the answer of a background command names for the output of its task, "" for none. The name of the file is the task's, so a path that only appears in some output is not taken.
func claudeOutputFile(result, taskID string) string {
	_, rest, ok := strings.Cut(result, claudeOutputMark)
	if !ok {
		return ""
	}
	name := taskID + ".output"
	path, _, ok := strings.Cut(rest, name)
	if path = filepath.Clean(path + name); !ok || strings.Contains(path, "\n") || !filepath.IsAbs(path) || filepath.Base(path) != name {
		return ""
	}
	return path
}

func (s *claudeSession) refreshInventoryLocked() ([]BackgroundWorkInput, bool) {
	items := s.buildInventoryLocked()
	if len(items) == len(s.published) {
		same := true
		for i := range items {
			if items[i] != s.published[i] {
				same = false
				break
			}
		}
		if same {
			return nil, false
		}
	}
	s.published = items
	return items, true
}

// trackRateLimitRejection records or clears the rejected window a rate_limit_event describes.
func (s *claudeSession) trackRateLimitRejection(info any) {
	window, resetAt, rejected, ok := readClaudeRateLimitRejection(info)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !rejected {
		delete(s.rejectedLimits, window)
		return
	}
	if resetAt.IsZero() {
		return
	}
	if s.rejectedLimits == nil {
		s.rejectedLimits = make(map[string]time.Time)
	}
	s.rejectedLimits[window] = resetAt
}

// usageLimitResult turns an error result into a UsageLimitError when the turn hit a rate_limit error or a window is rejected. Several rejected windows reset at the latest of them, since waking earlier only hits the limit again. Windows already past their reset are reported once and then dropped: Claude Code refuses locally without a new event, so repeating a stale time would schedule immediate retries forever.
func (s *claudeSession) usageLimitResult(turn *claudeTurn, ev map[string]any) error {
	if isErr, _ := ev["is_error"].(bool); !isErr || turn.ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	var resetAt time.Time
	for _, at := range s.rejectedLimits {
		if at.After(resetAt) {
			resetAt = at
		}
	}
	now := time.Now()
	for window, at := range s.rejectedLimits {
		if !at.After(now) {
			delete(s.rejectedLimits, window)
		}
	}
	s.mu.Unlock()
	if turn.limitText == "" && resetAt.IsZero() {
		return nil
	}
	msg, _ := ev["result"].(string)
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = turn.limitText
	}
	if msg == "" {
		msg = "Claude usage limit reached"
	}
	if IsThrottled(msg) {
		return errors.New(msg)
	}
	return &UsageLimitError{Message: msg, ResetAt: resetAt}
}

// failedResult turns an error result into the turn's error when a request to the API failed for good: the service is down, the login or the model is refused, the credit is used up. Claude Code reports these like a reply, so the turn would otherwise look finished.
func failedResult(turn *claudeTurn, ev map[string]any) error {
	if isErr, _ := ev["is_error"].(bool); !isErr || turn.ctx.Err() != nil {
		return nil
	}
	msg, _ := ev["result"].(string)
	msg = strings.TrimSpace(msg)
	if turn.failure == nil && !(strings.Contains(msg, "API Error") && IsPassingError(msg)) {
		return nil
	}
	msg = cmp.Or(msg, assistantText(turn.failure), "Claude Code could not reach the model")
	if kind, _ := turn.failure["error"].(string); kind == "authentication_failed" {
		return &SignInError{Message: msg}
	}
	return errors.New(msg)
}

// assistantText joins the text blocks of an assistant frame.
func assistantText(ev map[string]any) string {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	var parts []string
	for _, b := range content {
		if block, _ := b.(map[string]any); block["type"] == "text" {
			if t, _ := block["text"].(string); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
