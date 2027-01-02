//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errBackgroundWorkGone = errors.New("background work is no longer available to stop")

// DaemonBackgroundWork is background work owned by a daemon service (a heartbeat schedule, a pull request watch) rather than by the provider harness. It outlives provider sessions and is stopped through its own Stop callback.
type DaemonBackgroundWork struct {
	SessionID string
	// Namespace scopes the ID: "heartbeat" items are published as "heartbeat:<id>", anything else as "daemon:<namespace>:<id>".
	Namespace   string
	ID          string
	Kind        string
	Description string
	StartedAt   time.Time
	// Idle marks work that does not keep the session busy, such as a heartbeat waiting for its next run.
	Idle bool
	Stop func(ctx context.Context) error
}

type daemonWork struct {
	item protocol.BackgroundWorkItem
	stop func(ctx context.Context) error
}

// backgroundWorkStore is the live per-session background work inventory. Providers replace their whole contribution; daemon services publish individual items. The zero value is ready to use.
type backgroundWorkStore struct {
	mu       sync.Mutex
	provider map[string][]protocol.BackgroundWorkItem
	daemon   map[string]map[string]daemonWork
	// outputs are the files the provider's items write to, by session and item.
	outputs map[string]map[string]string
}

func isDaemonBackgroundWorkID(id string) bool {
	return strings.HasPrefix(id, protocol.BackgroundWorkHeartbeatPrefix) || strings.HasPrefix(id, protocol.BackgroundWorkDaemonPrefix)
}

func daemonBackgroundWorkID(namespace, id string) string {
	if namespace == "heartbeat" {
		return protocol.BackgroundWorkHeartbeatPrefix + id
	}
	return protocol.BackgroundWorkDaemonPrefix + namespace + ":" + id
}

// encodeProviderItemID keeps provider IDs out of the daemon-reserved namespaces.
func encodeProviderItemID(id string) string {
	if isDaemonBackgroundWorkID(id) || strings.HasPrefix(id, protocol.BackgroundWorkProviderEscapePrefix) {
		return protocol.BackgroundWorkProviderEscapePrefix + id
	}
	return id
}

func decodeProviderItemID(id string) string {
	return strings.TrimPrefix(id, protocol.BackgroundWorkProviderEscapePrefix)
}

// apply replaces the provider's items for sessionID and reports whether the visible inventory changed. Items that persist keep their start time and stop token.
func (b *backgroundWorkStore) apply(sessionID string, inputs []providers.BackgroundWorkInput, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := b.provider[sessionID]
	prevByID := make(map[string]protocol.BackgroundWorkItem, len(previous))
	for _, it := range previous {
		prevByID[it.ID] = it
	}
	seen := make(map[string]bool, len(inputs))
	next := make([]protocol.BackgroundWorkItem, 0, len(inputs))
	outputs := make(map[string]string)
	for _, in := range inputs {
		id := encodeProviderItemID(in.ID)
		if in.ID == "" || seen[id] {
			continue
		}
		seen[id] = true
		kind := in.Kind
		if kind == "" {
			kind = protocol.BackgroundWorkKindOther
		}
		item := protocol.BackgroundWorkItem{
			ID:          id,
			Kind:        kind,
			Description: strings.TrimSpace(in.Description),
			Command:     strings.TrimSpace(in.Command),
			StartedAt:   now,
			HasOutput:   in.OutputFile != "",
		}
		if item.HasOutput {
			outputs[id] = in.OutputFile
		}
		prev, had := prevByID[id]
		if had {
			item.StartedAt = prev.StartedAt
		}
		if in.CanStop {
			item.CanStop = true
			item.StopToken = prev.StopToken
			if item.StopToken == "" {
				item.StopToken = uuid.NewString()
			}
		}
		next = append(next, item)
	}
	if len(outputs) == 0 {
		delete(b.outputs, sessionID)
	} else {
		if b.outputs == nil {
			b.outputs = make(map[string]map[string]string)
		}
		b.outputs[sessionID] = outputs
	}
	if sameBackgroundItems(previous, next) {
		return false
	}
	if b.provider == nil {
		b.provider = make(map[string][]protocol.BackgroundWorkItem)
	}
	if len(next) == 0 {
		delete(b.provider, sessionID)
	} else {
		b.provider[sessionID] = next
	}
	return true
}

func (b *backgroundWorkStore) setDaemon(w DaemonBackgroundWork) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := daemonBackgroundWorkID(w.Namespace, w.ID)
	if b.daemon == nil {
		b.daemon = make(map[string]map[string]daemonWork)
	}
	items := b.daemon[w.SessionID]
	if items == nil {
		items = make(map[string]daemonWork)
		b.daemon[w.SessionID] = items
	}
	prev, had := items[id]
	item := protocol.BackgroundWorkItem{
		ID:          id,
		Kind:        w.Kind,
		Description: w.Description,
		StartedAt:   w.StartedAt.UTC(),
		CanStop:     w.Stop != nil,
		Idle:        w.Idle,
	}
	if item.CanStop {
		item.StopToken = prev.item.StopToken
		if item.StopToken == "" {
			item.StopToken = uuid.NewString()
		}
	}
	items[id] = daemonWork{item: item, stop: w.Stop}
	return !had || !sameBackgroundItems([]protocol.BackgroundWorkItem{prev.item}, []protocol.BackgroundWorkItem{item})
}

func (b *backgroundWorkStore) removeDaemon(sessionID, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := b.daemon[sessionID]
	if _, ok := items[id]; !ok {
		return false
	}
	delete(items, id)
	if len(items) == 0 {
		delete(b.daemon, sessionID)
	}
	return true
}

func (b *backgroundWorkStore) list(sessionID string) []protocol.BackgroundWorkItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]protocol.BackgroundWorkItem(nil), b.provider[sessionID]...)
	daemonItems := make([]protocol.BackgroundWorkItem, 0, len(b.daemon[sessionID]))
	for _, w := range b.daemon[sessionID] {
		daemonItems = append(daemonItems, w.item)
	}
	sort.Slice(daemonItems, func(i, j int) bool { return daemonItems[i].ID < daemonItems[j].ID })
	return append(out, daemonItems...)
}

func (b *backgroundWorkStore) authorizeProviderStop(sessionID, itemID, token string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range b.provider[sessionID] {
		if it.ID == itemID && it.CanStop && it.StopToken == token && token != "" {
			return decodeProviderItemID(itemID), nil
		}
	}
	return "", errBackgroundWorkGone
}

func (b *backgroundWorkStore) daemonStopper(sessionID, itemID, token string) (func(context.Context) error, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w, ok := b.daemon[sessionID][itemID]
	if !ok || w.stop == nil || token == "" || w.item.StopToken != token {
		return nil, errBackgroundWorkGone
	}
	return w.stop, nil
}

// clearProvider drops the provider contribution, e.g. when the provider session is released.
func (b *backgroundWorkStore) clearProvider(sessionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.provider[sessionID]; !ok {
		return false
	}
	delete(b.provider, sessionID)
	delete(b.outputs, sessionID)
	return true
}

func (b *backgroundWorkStore) forget(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.provider, sessionID)
	delete(b.daemon, sessionID)
	delete(b.outputs, sessionID)
}

func sameBackgroundItems(a, b []protocol.BackgroundWorkItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// backgroundWorkKeepsBusy reports whether any item counts as the session still working.
func backgroundWorkKeepsBusy(items []protocol.BackgroundWorkItem) bool {
	for _, it := range items {
		if !it.Idle {
			return true
		}
	}
	return false
}

func (m *Manager) lookup(sessionID string) (*liveSession, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	la, ok := m.sessions[sessionID]
	return la, ok
}

// publishBackgroundWork copies the live inventory onto the session snapshot and broadcasts it.
func (m *Manager) publishBackgroundWork(sessionID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	// Read the inventory under the session lock so concurrent publishers cannot write an older inventory over a newer one.
	items := m.bg.list(sessionID)
	if la.deleted || sameBackgroundItems(la.snap.BackgroundWork, items) {
		la.mu.Unlock()
		return
	}
	signInOver := false
	if runsCommand(la.snap.BackgroundWork) && !runsCommand(items) && la.snap.Progress.PendingCode() != "" {
		until := time.Now().UTC()
		if started := la.snap.TurnStartedAt; la.snap.ActiveTurnID != "" && started != nil {
			// Claude Code may begin to go on before this is heard. A code that it asks for within the turn is a new one.
			until = *started
		} else {
			signInOver = la.checksReadyLocked()
		}
		la.snap.Progress = la.snap.Progress.CodesOver(until)
	}
	la.snap.BackgroundWork = items
	saved, err := m.saveLocked(la)
	if err == nil {
		la.snap = saved
	}
	snap, turnID := la.snap, la.lastTurnID
	la.mu.Unlock()
	m.broadcastUpdate(snap)
	if signInOver {
		time.AfterFunc(signInOverGrace, func() { m.noteSignInOver(sessionID, turnID) })
	}
}

// signInOverGrace is how long an agent has to go on by itself after its sign-in ended, as Claude Code does, before somebody is asked to write to it. It is shorter than the time after which a session is reported as done.
const signInOverGrace = 500 * time.Millisecond

func runsCommand(items []protocol.BackgroundWorkItem) bool {
	return slices.ContainsFunc(items, func(it protocol.BackgroundWorkItem) bool { return !it.Idle })
}

// noteSignInOver has a session that came to rest with turn turnID ask for a message when nothing went on since its sign-in ended. Without it the session would count as done, although its work waited for the sign-in.
func (m *Manager) noteSignInOver(sessionID, turnID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	if a := la.snap; la.deleted || a.Archived || la.lastTurnID != turnID || !la.checksReadyLocked() || a.WaitingOn != nil || len(a.LaterMessages) > 0 || a.Progress.NeedsSince() != nil || runsCommand(a.BackgroundWork) {
		la.mu.Unlock()
		return
	}
	changed := la.snap
	changed.Progress = changed.Progress.SignInOver(time.Now().UTC())
	saved, err := m.store.SaveSession(changed)
	if err != nil {
		la.mu.Unlock()
		return
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
}

// ListBackgroundWork returns a session's live background work inventory.
func (m *Manager) ListBackgroundWork(sessionID string) ([]protocol.BackgroundWorkItem, error) {
	if _, ok := m.lookup(sessionID); !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}
	return m.bg.list(sessionID), nil
}

// StopBackgroundWork stops one item. The stop token must match the item's current token, so a client acting on a stale list cannot stop work it never saw.
func (m *Manager) StopBackgroundWork(ctx context.Context, req protocol.BackgroundWorkStopRequest) error {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return fmt.Errorf("session %q not found", req.SessionID)
	}
	if isDaemonBackgroundWorkID(req.ItemID) {
		stop, err := m.bg.daemonStopper(req.SessionID, req.ItemID, req.StopToken)
		if err != nil {
			return err
		}
		if err := stop(ctx); err != nil {
			return err
		}
		if m.bg.removeDaemon(req.SessionID, req.ItemID) {
			m.publishBackgroundWork(req.SessionID)
		}
		return nil
	}
	providerItemID, err := m.bg.authorizeProviderStop(req.SessionID, req.ItemID, req.StopToken)
	if err != nil {
		return err
	}
	la.mu.Lock()
	providerID := la.snap.Provider
	la.mu.Unlock()
	prov, ok := m.getRegistry().Get(providerID)
	if !ok {
		return fmt.Errorf("provider %q unavailable", providerID)
	}
	stopper, ok := prov.(providers.BackgroundWorkStopper)
	if !ok {
		return fmt.Errorf("provider %q cannot stop background work", providerID)
	}
	return stopper.StopBackgroundWork(ctx, req.SessionID, providerItemID)
}

// SetDaemonBackgroundWork publishes (or refreshes) a daemon-owned background item on a session.
func (m *Manager) SetDaemonBackgroundWork(w DaemonBackgroundWork) error {
	if _, ok := m.lookup(w.SessionID); !ok {
		return fmt.Errorf("session %q not found", w.SessionID)
	}
	if w.Namespace == "" || w.ID == "" {
		return errors.New("daemon background work needs a namespace and an id")
	}
	if w.StartedAt.IsZero() {
		w.StartedAt = time.Now()
	}
	if m.bg.setDaemon(w) {
		m.publishBackgroundWork(w.SessionID)
	}
	return nil
}

// RemoveDaemonBackgroundWork withdraws a daemon-owned background item.
func (m *Manager) RemoveDaemonBackgroundWork(sessionID, namespace, id string) {
	if m.bg.removeDaemon(sessionID, daemonBackgroundWorkID(namespace, id)) {
		m.publishBackgroundWork(sessionID)
	}
}

// sessionReporter forwards a provider's session-scoped background state into the manager. One is created per turn, but it only depends on the session, so a long-lived provider session may keep using it after the turn ends.
type sessionReporter struct {
	m         *Manager
	sessionID string
	provider  string
}

// red masks the secrets of the session, which may have changed since the reporter was made.
func (r *sessionReporter) red() *secrets.Redactor {
	la, ok := r.m.lookup(r.sessionID)
	if !ok {
		return nil
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	return r.m.redactorFor(snap)
}

func (r *sessionReporter) OnBackgroundWork(items []providers.BackgroundWorkInput) {
	if red := r.red(); red != nil {
		items = slices.Clone(items)
		for i := range items {
			items[i].Description, items[i].Command = red.Redact(items[i].Description), red.Redact(items[i].Command)
		}
	}
	if r.m.bg.apply(r.sessionID, items, time.Now().UTC()) {
		r.m.publishBackgroundWork(r.sessionID)
	}
}

func (r *sessionReporter) OnSubagent(ev providers.SubagentEvent) {
	red := r.red()
	ev.Title, ev.Description = red.Redact(ev.Title), red.Redact(ev.Description)
	if ev.Item != nil {
		item := maskItem(red, *ev.Item)
		ev.Item = &item
	}
	r.m.applyProviderSubagent(r.sessionID, r.provider, ev)
}

func (r *sessionReporter) StartAutonomousTurn() (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	ctx, sink, done, ok := r.m.startAutonomousTurn(r.sessionID, "turn-"+uuid.NewString()[:8])
	if !ok {
		return nil, nil, nil, false
	}
	// It runs in this daemon. One of a worker (ResumeAutonomousTurn) goes on without the daemon, and nobody says so.
	over := sync.OnceFunc(r.m.beginRun())
	return ctx, sink, func(res providers.TurnResult, err error) {
		defer over()
		done(res, err)
	}, true
}

// ResumeAutonomousTurn implements providers.AutonomousTurnResumer.
func (r *sessionReporter) ResumeAutonomousTurn(turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	return r.m.resumeAutonomousTurn(r.sessionID, turnID)
}

// startAutonomousTurn opens a turn the provider harness started on its own while the session was idle.
func (m *Manager) startAutonomousTurn(sessionID, turnID string) (_ context.Context, _ providers.EventSink, _ func(providers.TurnResult, error), ok bool) {
	la, found := m.lookup(sessionID)
	if !found {
		return nil, nil, nil, false
	}
	la.mu.Lock()
	if settled := la.stopGoalCheckLocked(errGoalCheckOutdated); settled != nil {
		// The agent is not done after all, so what the check would find is about work that changes. The goal waits for the end of this turn.
		la.mu.Unlock()
		<-settled
		defer func() {
			if !ok {
				m.continueGoal(sessionID)
			}
		}()
		la.mu.Lock()
	}
	switch la.snap.Status {
	case protocol.SessionStatusRunning, protocol.SessionStatusInitializing, protocol.SessionStatusClosed:
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	// A rewind or a move works on the conversation, which must not go on meanwhile.
	if la.deleted || la.rewinding || movePromptErrLocked(la) != nil {
		la.mu.Unlock()
		return nil, nil, nil, false
	}
	la.beginTurnUsageLocked()
	la.beginGoalTurnLocked(turnID, nil)
	la.snap.Status = protocol.SessionStatusRunning
	la.snap.ActiveTurnID = turnID
	la.snap.WaitingOn = nil
	la.snap.Progress = la.snap.Progress.HeardOfSignIn()
	la.snap.TurnStartedAt = new(time.Now().UTC())
	la.snap.LastError = ""
	ctx, cancel := context.WithCancel(context.Background())
	la.cancelTurn = cancel
	if m.stops.has(sessionID) {
		// What it left running ended, which is no reason to go on with work the user stopped.
		m.markStoppedLocked(la)
		cancel()
	}
	m.swarmTurnBegan(sessionID)
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()

	m.broadcastUpdate(snap)
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTurnStarted,
		SessionID: snap.ID,
		TurnID:    turnID,
		Reason:    "autonomous",
		Timestamp: time.Now().UTC(),
	})
	sink := m.newSink(la, snap, turnID)
	m.watchTurn(la, snap.ID, turnID, nil)
	// The provider's own turns run under the turn limits too, and their cost counts toward the session's cap and budget.
	m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
	return ctx, sink, m.autonomousDone(la, snap, sink, cancel, time.Now()), true
}

// autonomousDone returns the callback that settles a turn the provider harness started on its own.
func (m *Manager) autonomousDone(la *liveSession, snap protocol.SessionSnapshot, sink *managerSink, cancel context.CancelFunc, startedAt time.Time) func(providers.TurnResult, error) {
	var once sync.Once
	return func(res providers.TurnResult, turnErr error) {
		once.Do(func() {
			cancel()
			if m.leaveCutTurn(la, sink, res, turnErr) {
				return
			}
			model := snap.Model
			if model == "" {
				model = snap.Provider
			}
			sink.finalize(time.Since(startedAt).Milliseconds(), model, res.Usage)
			m.finishTurn(la, sink.turnID, &res, turnErr)
			// The provider calls this from the session that is closed then.
			go m.releaseArchived(la)
		})
	}
}

// applyProviderSubagent records a provider subagent descriptor change or child timeline entry.
func (m *Manager) applyProviderSubagent(sessionID, providerID string, ev providers.SubagentEvent) {
	if ev.ID == "" {
		return
	}
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	switch ev.Type {
	case providers.SubagentUpsert:
		m.upsertProviderSubagent(la, providerID, ev)
	case providers.SubagentTimeline:
		if ev.Item == nil {
			return
		}
		// A child can stream frames before its descriptor is announced; give it a running placeholder so the transcript is reachable.
		if !m.upsertProviderSubagent(la, providerID, providers.SubagentEvent{Type: providers.SubagentUpsert, ID: ev.ID}) {
			return
		}
		m.noteSubagentItem(la, ev.ID, *ev.Item)
		row, err := m.store.UpsertProviderSubagentRow(sessionID, ev.ID, *ev.Item)
		if err != nil {
			return
		}
		m.broadcastStream(protocol.SessionStreamEvent{
			Type:       protocol.StreamSubagentTimeline,
			SessionID:  sessionID,
			SubagentID: ev.ID,
			Row:        &row,
			Timestamp:  row.Timestamp,
		})
	}
}

// noteSubagentItem follows what a running subagent does by the entries of its timeline. A call keeps its activity until the next one or until the model writes again, since most calls take a moment. Like the activity of a session it is told to the clients and not saved.
func (m *Manager) noteSubagentItem(la *liveSession, id string, item protocol.TimelineItem) {
	var kind protocol.ActivityKind
	switch item.Type {
	case protocol.TimelineToolCall:
		if item.ToolStatus != protocol.ToolCallRunning && item.ToolStatus != protocol.ToolCallWaiting {
			return
		}
		kind = callActivity(item.ToolName, item.Detail)
	case protocol.TimelineReasoning, protocol.TimelineAssistantMessage:
	default:
		return
	}
	la.mu.Lock()
	i := slices.IndexFunc(la.snap.ProviderSubagents, func(s protocol.ProviderSubagent) bool { return s.ID == id })
	if la.deleted || i < 0 || la.snap.ProviderSubagents[i].Status.Finished() || la.snap.ProviderSubagents[i].Activity == kind {
		la.mu.Unlock()
		return
	}
	// Snapshots handed out before share the list.
	la.snap.ProviderSubagents = slices.Clone(la.snap.ProviderSubagents)
	la.snap.ProviderSubagents[i].Activity = kind
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// upsertProviderSubagent merges a descriptor change and reports whether the parent is still live.
func (m *Manager) upsertProviderSubagent(la *liveSession, providerID string, ev providers.SubagentEvent) bool {
	now := time.Now().UTC()
	la.mu.Lock()
	if la.deleted {
		la.mu.Unlock()
		return false
	}
	idx := -1
	for i := range la.snap.ProviderSubagents {
		if la.snap.ProviderSubagents[i].ID == ev.ID {
			idx = i
			break
		}
	}
	var prev protocol.ProviderSubagent
	if idx >= 0 {
		prev = la.snap.ProviderSubagents[idx]
	} else {
		prev = protocol.ProviderSubagent{
			ID:              ev.ID,
			ParentSessionID: la.snap.ID,
			Provider:        providerID,
			Status:          protocol.ProviderSubagentRunning,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
	}
	next := prev
	sticky := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	sticky(&next.Title, ev.Title)
	sticky(&next.Description, ev.Description)
	sticky(&next.ToolCallID, ev.ToolCallID)
	sticky(&next.Cwd, ev.Cwd)
	sticky(&next.Subtitle, ev.Subtitle)
	sticky(&next.ParentSubagentID, ev.ParentSubagentID)
	if ev.Status != "" {
		next.Status = ev.Status
	}
	next.Background = next.Background || ev.Background
	if next.Status.Finished() {
		next.Activity = ""
	}
	if idx >= 0 && next == prev {
		la.mu.Unlock()
		return true
	}
	next.UpdatedAt = now
	// Snapshots handed out before share the list, so it is replaced, not written to.
	subs := slices.Clone(la.snap.ProviderSubagents)
	if idx >= 0 {
		subs[idx] = next
	} else {
		subs = append(subs, next)
	}
	la.snap.ProviderSubagents = subs
	if next.Background && next.Status.Finished() && !prev.Status.Finished() && !runsSubagents(la.snap) {
		m.awaitOwnTurnLocked(la)
	}
	saved, err := m.saveLocked(la)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
	return true
}

// ListProviderSubagents returns the provider subagents under a parent, oldest first.
func (m *Manager) ListProviderSubagents(req protocol.ProviderSubagentListRequest) ([]protocol.ProviderSubagent, error) {
	snap, ok := m.Get(req.ParentSessionID)
	if !ok {
		return nil, fmt.Errorf("session %q not found", req.ParentSessionID)
	}
	out := make([]protocol.ProviderSubagent, 0, len(snap.ProviderSubagents))
	for _, s := range snap.ProviderSubagents {
		if s.Dismissed && !req.IncludeDismissed {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

// FetchProviderSubagentTimeline pages a provider subagent's own transcript.
func (m *Manager) FetchProviderSubagentTimeline(req protocol.ProviderSubagentTimelineRequest) (protocol.ProviderSubagentTimelineResponse, error) {
	snap, ok := m.Get(req.ParentSessionID)
	if !ok {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("session %q not found", req.ParentSessionID)
	}
	known := false
	for _, s := range snap.ProviderSubagents {
		if s.ID == req.SubagentID {
			known = true
			break
		}
	}
	if !known {
		return protocol.ProviderSubagentTimelineResponse{}, fmt.Errorf("subagent %q not found under session %q", req.SubagentID, req.ParentSessionID)
	}
	rows, hasMore, last, err := m.store.FetchProviderSubagentTimeline(req.ParentSessionID, req.SubagentID, req.AfterSequence, req.Limit)
	if err != nil {
		return protocol.ProviderSubagentTimelineResponse{}, err
	}
	if n := rowsInPage(rows, false); n < len(rows) {
		rows, hasMore = rows[:n], true
	}
	return protocol.ProviderSubagentTimelineResponse{
		ParentSessionID: req.ParentSessionID,
		SubagentID:      req.SubagentID,
		Rows:            rows,
		HasMore:         hasMore,
		LastSequence:    last,
	}, nil
}

// DismissProviderSubagents hides finished provider subagents from the parent's subagent track. A running subagent cannot be dismissed.
func (m *Manager) DismissProviderSubagents(req protocol.ProviderSubagentDismissRequest) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.ParentSessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.ParentSessionID)
	}
	want := make(map[string]bool, len(req.SubagentIDs))
	for _, id := range req.SubagentIDs {
		want[id] = true
	}
	la.mu.Lock()
	changed := false
	// Snapshots handed out before share the list, so a copy takes its place once every ID is found.
	subs := slices.Clone(la.snap.ProviderSubagents)
	for i := range subs {
		s := &subs[i]
		if !want[s.ID] {
			continue
		}
		delete(want, s.ID)
		if !s.Status.Finished() {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, fmt.Errorf("subagent %q is still running", s.ID)
		}
		if !s.Dismissed {
			s.Dismissed = true
			changed = true
		}
	}
	for id := range want {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("subagent %q not found under session %q", id, req.ParentSessionID)
	}
	if changed {
		la.snap.ProviderSubagents = subs
		if saved, err := m.saveLocked(la); err == nil {
			la.snap = saved
		}
	}
	snap := la.snap
	la.mu.Unlock()
	if changed {
		m.broadcastUpdate(snap)
	}
	return snap, nil
}

// Detach turns a Kaji child session or a side chat into a standalone session by clearing its parent link.
func (m *Manager) Detach(sessionID string) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	if la.snap.ParentSessionID == "" {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is not a subagent", sessionID)
	}
	prev := la.snap.ParentSessionID
	la.snap.ParentSessionID = ""
	// The switch that lets a side chat work belongs to side chats, so the session would be held to reading for good.
	la.snap.SideChatOf, la.snap.ReadOnly = "", false
	saved, err := m.saveLocked(la)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if parent, ok := m.Get(prev); ok {
		// Parents render their subagent list from snapshots; nudge subscribers to refresh it.
		m.broadcastUpdate(parent)
	}
	return saved, nil
}

// isFinishedChild reports whether a Kaji child session has no live work left and does not go on by itself later, so archiving it loses nothing.
func isFinishedChild(a protocol.SessionSnapshot) bool {
	switch a.Status {
	case protocol.SessionStatusIdle, protocol.SessionStatusError, protocol.SessionStatusClosed:
	default:
		return false
	}
	return len(a.QueuedMessages) == 0 && len(a.LaterMessages) == 0 && !protocol.SessionWorking(a) && !a.UsageLimit.WaitingForReset() && (a.Goal == nil || a.Goal.Status != protocol.GoalActive) && !backgroundWorkKeepsBusy(a.BackgroundWork)
}

// ArchiveFinishedSubagents archives every finished Kaji child session and dismisses every finished provider subagent of a parent. Side chats are the user's and stay.
func (m *Manager) ArchiveFinishedSubagents(parentSessionID string) (protocol.ArchiveFinishedSubagentsResponse, error) {
	parent, ok := m.Get(parentSessionID)
	if !ok {
		return protocol.ArchiveFinishedSubagentsResponse{}, fmt.Errorf("session %q not found", parentSessionID)
	}
	resp := protocol.ArchiveFinishedSubagentsResponse{ParentSessionID: parentSessionID}
	schedules, err := m.store.ListSchedules()
	if err != nil {
		return resp, err
	}
	// A loop or a heartbeat comes back to its session, also while it is paused.
	awaited := map[string]bool{}
	for _, sc := range schedules {
		if !sc.Completed {
			awaited[sc.SessionInUse()] = true
		}
	}
	children := m.List(parent.WorkspaceID, false)
	sort.Slice(children, func(i, j int) bool { return children[i].CreatedAt.Before(children[j].CreatedAt) })
	for _, child := range children {
		if child.ParentSessionID != parentSessionID || child.SideChatOf != "" || awaited[child.ID] || !isFinishedChild(child) {
			continue
		}
		if _, err := m.Archive(child.ID, true); err != nil {
			resp.Failures = append(resp.Failures, child.ID+": "+err.Error())
			continue
		}
		resp.ArchivedSessionIDs = append(resp.ArchivedSessionIDs, child.ID)
	}
	var finished []string
	for _, s := range parent.ProviderSubagents {
		if s.Status.Finished() && !s.Dismissed {
			finished = append(finished, s.ID)
		}
	}
	if len(finished) > 0 {
		if _, err := m.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentSessionID: parentSessionID, SubagentIDs: finished}); err != nil {
			resp.Failures = append(resp.Failures, err.Error())
		} else {
			resp.DismissedSubagentIDs = finished
		}
	}
	return resp, nil
}

// releaseProviderSession closes the session's long-lived provider session, if the provider keeps one, and drops the provider's background work.
func (m *Manager) releaseProviderSession(sessionID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(sessionID)
		}
	}
	if m.bg.clearProvider(sessionID) {
		m.publishBackgroundWork(sessionID)
	}
}

// noteEndedWork keeps the commands that the session left running and that end now although nobody stopped them, so that its next turn hears of them.
func noteEndedWork(a *protocol.SessionSnapshot) {
	// Snapshots handed out before share the list.
	ended := slices.Clone(a.EndedWork)
	for _, it := range a.BackgroundWork {
		if !it.Idle && !isDaemonBackgroundWorkID(it.ID) {
			ended = append(ended, cmp.Or(it.Command, it.Description, it.Kind))
		}
	}
	a.EndedWork = ended
}

// replaceProviderSession is releaseProviderSession for a session that goes on with its work in another process.
func (m *Manager) replaceProviderSession(sessionID, providerID string) {
	if la, ok := m.lookup(sessionID); ok {
		la.mu.Lock()
		if before := len(la.snap.EndedWork); !la.deleted {
			if noteEndedWork(&la.snap); len(la.snap.EndedWork) != before {
				if saved, err := m.saveLocked(la); err == nil {
					la.snap = saved
				}
			}
		}
		la.mu.Unlock()
	}
	m.releaseProviderSession(sessionID, providerID)
}

// releaseIdleRuntime closes an archived session's provider session unless a turn is still running.
func (m *Manager) releaseIdleRuntime(snap protocol.SessionSnapshot) {
	if !snap.Archived || snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing {
		return
	}
	m.releaseProviderSession(snap.ID, snap.Provider)
}

// releaseArchived closes the provider session of a session that was archived while the turn that just ended was running, unless something goes on in it.
func (m *Manager) releaseArchived(la *liveSession) {
	la.mu.Lock()
	snap, skip := la.snap, la.deleted || la.handover != nil
	la.mu.Unlock()
	if !skip {
		m.releaseIdleRuntime(snap)
	}
}

// forgetSessionRuntime releases everything live about a deleted session, including its provider subagent transcripts.
func (m *Manager) forgetSessionRuntime(sessionID, providerID string) {
	if prov, ok := m.getRegistry().Get(providerID); ok {
		if closer, ok := prov.(providers.SessionCloser); ok {
			closer.CloseSession(sessionID)
		}
	}
	m.bg.forget(sessionID)
	_ = m.store.DeleteProviderSubagentRows(sessionID)
}

// settleRecoveredRuntime clears live state that did not survive a daemon restart: the provider processes are gone, so their background work ended and their running subagents were lost. A session that goes on in a worker (live) keeps its subagents and reports its background work again. It returns whether the snapshot changed.
func settleRecoveredRuntime(a *protocol.SessionSnapshot, live bool) bool {
	changed := len(a.BackgroundWork) > 0
	if !live {
		noteEndedWork(a)
		if runsCommand(a.BackgroundWork) && a.Progress.PendingCode() != "" {
			a.Progress = a.Progress.SignInOver(time.Now().UTC())
		}
	}
	a.BackgroundWork = nil
	if live {
		return changed
	}
	for i := range a.ProviderSubagents {
		if a.ProviderSubagents[i].Status == protocol.ProviderSubagentRunning {
			a.ProviderSubagents[i].Status = protocol.ProviderSubagentFailed
			a.ProviderSubagents[i].Activity = ""
			changed = true
		}
	}
	return changed
}
