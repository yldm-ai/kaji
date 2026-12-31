//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reattaching: a provider session that runs in a worker process outlives the daemon. The next daemon finds the worker, keeps the session running and applies the turn's events from the start. The rows those events already produced are used again, so the timeline shows every message once. Until everything that happened in between is applied, prompts wait in the session's queue.

// resumeOnStartupLabel marks a session whose turn a closing daemon ended; the next one asks the session to continue.
const resumeOnStartupLabel = "resume_on_startup"

// dropResumeMarkLocked takes the mark off a session whose turn ended well after the closing daemon marked it. The caller holds la.mu and saves la.snap.
func (la *liveSession) dropResumeMarkLocked() {
	if la.snap.Labels[resumeOnStartupLabel] != "" {
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{resumeOnStartupLabel: ""})
	}
}

// leaveCutTurn leaves a turn that ended with err because its daemon closes, and reports whether it did. The session stays at work, and the next daemon ends the turn and goes on with it (see ResumeRecoveredSessions), so nobody hears of a failure that is none: no schedule, workflow, board, goal, parent or phone.
func (m *Manager) leaveCutTurn(la *liveSession, sink *managerSink, res providers.TurnResult, err error) bool {
	if err == nil || errors.Is(err, providers.ErrTurnDetached) || !m.closing.Load() {
		return false
	}
	turnID := sink.turnID
	la.mu.Lock()
	if la.snap.ActiveTurnID != turnID || la.snap.Labels[resumeOnStartupLabel] != "true" || la.stoppedTurnID == turnID || la.stalledTurnID == turnID {
		la.mu.Unlock()
		return false
	}
	la.mu.Unlock()
	sink.leave()
	m.leaveEndedTurn(la, turnID, &res, err)
	return true
}

// leaveEndedTurn keeps what a turn that ended with err brought, and leaves the session at work for the next daemon.
func (m *Manager) leaveEndedTurn(la *liveSession, turnID string, res *providers.TurnResult, err error) {
	la.mu.Lock()
	m.recordUsageLocked(la, turnID, res, TurnInterrupted)
	if res.Persistence != nil {
		la.snap.Persistence = res.Persistence
	}
	if res.Usage != nil {
		la.snap.Usage = res.Usage
	}
	m.settleHandoffLocked(la, res, err)
	m.requeueSteersLocked(la, append(res.Undelivered, la.closeSteeringLocked()...))
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	id := la.snap.ID
	la.mu.Unlock()
	m.leaveTurn(id, turnID)
}

// survivingSession reports whether the provider session of a session loaded at daemon start goes on in a worker (live), and whether its active turn does too (resumes).
func (m *Manager) survivingSession(a *protocol.SessionSnapshot) (live, resumes bool) {
	if m.registry == nil || m.registry.SessionHost() == nil {
		return false, false
	}
	turns, ok := m.registry.SessionHost().LiveTurns(a.ID)
	if !ok {
		return false, false
	}
	if a.Status != protocol.SessionStatusRunning || a.ActiveTurnID == "" {
		return true, false
	}
	for _, t := range turns {
		if t.ID == a.ActiveTurnID {
			delete(a.Labels, resumeOnStartupLabel)
			return true, true
		}
	}
	return true, false
}

// ReattachSessions takes up the sessions that outlived the previous daemon. Call it once, when everything a turn needs is set up.
func (m *Manager) ReattachSessions() {
	reg := m.getRegistry()
	if reg == nil || reg.SessionHost() == nil {
		return
	}
	host := reg.SessionHost()
	host.Prune(func(sessionID string) bool { return !m.Gone(sessionID) })
	m.mu.RLock()
	var live []*liveSession
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.reattaching {
			live = append(live, la)
		}
		la.mu.Unlock()
	}
	m.mu.RUnlock()
	for _, la := range live {
		m.reattach(la, host)
	}
}

func (m *Manager) reattach(la *liveSession, host providers.SessionHost) {
	la.mu.Lock()
	snap := la.snap
	sysPrompt := la.systemPrompt
	env := la.env
	la.mu.Unlock()
	// What the agent asks for is answered by the mode it works in and the one the session has now (see requestPermission).
	snap.Mode = cmp.Or(host.ModeOf(snap.ID), snap.Mode)
	turns, _ := host.LiveTurns(snap.ID)
	active := ""
	for _, t := range turns {
		switch {
		case t.Autonomous:
			// The session announces it (see resumeAutonomousTurn).
		case t.ID == snap.ActiveTurnID:
			active = t.ID
		default:
			// Its outcome was stored, but the daemon ended before it could say so.
			host.DiscardTurn(snap.ID, t.ID)
		}
	}
	if active != "" {
		m.resumeTurn(la, snap, sysPrompt, env, active, host)
		if m.stops.has(snap.ID) {
			// The daemon ended before the stop reached the worker.
			_ = m.Abort(snap.ID)
		}
	}
	// Work that outlived its turn asks for permissions through a request of its own.
	host.ResumeSession(m.turnRequest(la, snap, sysPrompt, env, "", m.newSink(la, snap, "")), func() { m.reattached(la) })
}

// reattached ends the hold on la's prompts once its worker's past events are applied.
func (m *Manager) reattached(la *liveSession) {
	la.mu.Lock()
	la.reattaching = false
	held := la.reattachHeld
	la.reattachHeld = false
	id := la.snap.ID
	la.mu.Unlock()
	if held {
		if m.TurnsHeld() {
			m.noteHeld(id)
			return
		}
		go m.resumeHeld(id)
		return
	}
	go m.reportCutChild(id)
}

// resumeTurn takes up a turn the daemon had started before it went away.
func (m *Manager) resumeTurn(la *liveSession, snap protocol.SessionSnapshot, sysPrompt string, env map[string]string, turnID string, host providers.SessionHost) {
	ctx, sink, rows, startedAt := m.adoptTurn(la, snap, turnID)
	req := m.turnRequest(la, snap, sysPrompt, env, turnID, sink)
	if strings.HasPrefix(turnID, compactTurnPrefix) {
		for _, row := range rows {
			if row.Item.Type == protocol.TimelineCompaction && row.Item.Compaction != nil {
				m.watchCompaction(la, snap.ID, turnID, row, startedAt)
				over := m.beginRun()
				go func() {
					defer over()
					res, err := host.ResumeTurn(ctx, req, sink)
					m.endCompaction(la, snap, sink, row, startedAt, res, err)
				}()
				return
			}
		}
	}
	m.watchTurn(la, snap.ID, turnID, snap.TurnStallMinutes)
	m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
	steerCh, stopSteering := m.openSteering(la, snap.Provider, rows)
	req.SteerCh = steerCh
	over := m.beginRun()
	go func() {
		defer over()
		defer stopSteering()
		res, err := host.ResumeTurn(ctx, req, sink)
		m.endTurn(ctx, la, snap, sink, startedAt, res, err, m.lifecycleHooks())
	}()
}

// adoptTurn restores what the manager keeps in memory about the running turn turnID. The returned sink continues with the rows the turn already has.
func (m *Manager) adoptTurn(la *liveSession, snap protocol.SessionSnapshot, turnID string) (context.Context, *managerSink, []protocol.TimelineRow, time.Time) {
	rows, err := m.store.TurnRows(snap.ID, turnID)
	if err != nil {
		log.Printf("session %s: read the rows of turn %s: %v", snap.ID, turnID, err)
	}
	startedAt := time.Now()
	var cp *turnCheckpoint
	if len(rows) > 0 {
		startedAt = rows[0].Timestamp
		if ref := rows[0].Item.CheckpointRef; ref != "" {
			cp = &turnCheckpoint{turnID: turnID, startRef: ref, promptRow: &rows[0]}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	la.mu.Lock()
	la.cancelTurn = cancel
	la.turnStartedAt = startedAt
	if la.snap.TurnStartedAt == nil {
		// An older daemon started the turn without saying when.
		la.snap.TurnStartedAt = &startedAt
	}
	la.turnCP = cp
	before := la.snap.CostBeforeTurn
	la.beginTurnUsageLocked()
	// A saved value that is still the one from before the turn has nothing of the turn in it, and a counter that starts again with its process may stay below it.
	if u := la.snap.Usage; u != nil && (before == nil || u.TotalCostUSD != *before) {
		la.limits.counted = u.TotalCostUSD
	}
	la.mu.Unlock()
	if cp != nil {
		m.markSharedCheckout(la, cp, snap.ID, snap.Cwd)
	}
	sink := m.newSink(la, snap, turnID)
	for i := range rows {
		if rows[i].Item.Type == protocol.TimelineToolCall {
			sink.calls.Add(1)
		}
	}
	sink.resume(rowsOfLastTry(rows))
	return ctx, sink, rows, startedAt
}

// resumeAutonomousTurn accepts a turn the harness started on its own under turnID. While the session reattaches, the turn may have started, or even ended, before this daemon did.
func (m *Manager) resumeAutonomousTurn(sessionID, turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return nil, nil, nil, false
	}
	for {
		la.mu.Lock()
		if !la.reattaching {
			la.mu.Unlock()
			return m.startAutonomousTurn(sessionID, turnID)
		}
		if la.snap.Status != protocol.SessionStatusRunning {
			la.mu.Unlock()
			break
		}
		if la.snap.ActiveTurnID == turnID {
			snap := la.snap
			la.mu.Unlock()
			ctx, sink, _, startedAt := m.adoptTurn(la, snap, turnID)
			m.watchTurn(la, sessionID, turnID, nil)
			m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
			la.mu.Lock()
			cancel := la.cancelTurn
			la.mu.Unlock()
			return ctx, sink, m.autonomousDone(la, snap, sink, cancel, startedAt), true
		}
		// The turn before it is still being settled.
		settled := make(chan struct{})
		la.finishChans = append(la.finishChans, settled)
		la.mu.Unlock()
		<-settled
	}
	if rows, err := m.store.TurnRows(sessionID, turnID); err != nil || len(rows) > 0 {
		// The previous daemon settled it.
		return nil, nil, nil, false
	}
	return m.startAutonomousTurn(sessionID, turnID)
}

// leaveTurn stops watching a turn that goes on without this daemon.
func (m *Manager) leaveTurn(sessionID, turnID string) {
	m.settleTurnWatch(sessionID, turnID)
	m.turnLimitsReturned(sessionID, turnID)
}

type notifRowKey struct {
	severity string
	text     string
}

type earlierQueue struct {
	idxs []int
	head int
}

func (q *earlierQueue) push(idx int) {
	q.idxs = append(q.idxs, idx)
}

func (q *earlierQueue) pop() (int, bool) {
	if q == nil || q.head >= len(q.idxs) {
		return 0, false
	}
	idx := q.idxs[q.head]
	q.head++
	if q.head == len(q.idxs) {
		q.idxs = nil
		q.head = 0
	}
	return idx, true
}

// earlierRows indexes previously stored rows of a resumed turn by event key for O(1) FIFO matching.
// Reattach replays events in chronological order in the common case, so take() checks rows[cursor]
// first with zero map allocations and builds the hash indices lazily only on the first out-of-order event.
type earlierRows struct {
	rows            []protocol.TimelineRow
	cursor          int
	indexed         bool
	byToolCall      map[string]int
	byToolCallExtra map[string]*earlierQueue
	byNotif         map[notifRowKey]*earlierQueue
	byType          map[protocol.TimelineItemType]*earlierQueue
}

func newEarlierRows(rows []protocol.TimelineRow) *earlierRows {
	if len(rows) == 0 {
		return nil
	}
	return &earlierRows{rows: rows}
}

func earlierRowMatches(row *protocol.TimelineRow, item *protocol.TimelineItem) bool {
	if row.Item.Type != item.Type {
		return false
	}
	switch item.Type {
	case protocol.TimelineToolCall:
		return row.Item.CallID == item.CallID
	case protocol.TimelineNotification:
		return row.Item.Severity == item.Severity && row.Item.Text == item.Text
	default:
		return true
	}
}

func (er *earlierRows) buildIndex() {
	er.indexed = true
	rem := len(er.rows) - er.cursor
	if rem <= 0 {
		return
	}
	for i := er.cursor; i < len(er.rows); i++ {
		r := &er.rows[i]
		switch r.Item.Type {
		case protocol.TimelineToolCall:
			if er.byToolCall == nil {
				er.byToolCall = make(map[string]int, rem)
			}
			if _, exists := er.byToolCall[r.Item.CallID]; !exists {
				er.byToolCall[r.Item.CallID] = i
				continue
			}
			if er.byToolCallExtra == nil {
				er.byToolCallExtra = make(map[string]*earlierQueue)
			}
			q := er.byToolCallExtra[r.Item.CallID]
			if q == nil {
				q = &earlierQueue{}
				er.byToolCallExtra[r.Item.CallID] = q
			}
			q.push(i)
		case protocol.TimelineNotification:
			if er.byNotif == nil {
				er.byNotif = make(map[notifRowKey]*earlierQueue)
			}
			k := notifRowKey{severity: r.Item.Severity, text: r.Item.Text}
			q := er.byNotif[k]
			if q == nil {
				q = &earlierQueue{}
				er.byNotif[k] = q
			}
			q.push(i)
		default:
			if er.byType == nil {
				er.byType = make(map[protocol.TimelineItemType]*earlierQueue)
			}
			q := er.byType[r.Item.Type]
			if q == nil {
				q = &earlierQueue{}
				er.byType[r.Item.Type] = q
			}
			q.push(i)
		}
	}
}

func (er *earlierRows) take(item protocol.TimelineItem) (protocol.TimelineRow, bool) {
	if er == nil {
		return protocol.TimelineRow{}, false
	}
	if !er.indexed {
		if er.cursor >= len(er.rows) {
			return protocol.TimelineRow{}, false
		}
		if earlierRowMatches(&er.rows[er.cursor], &item) {
			row := er.rows[er.cursor]
			er.cursor++
			return row, true
		}
		er.buildIndex()
	}
	switch item.Type {
	case protocol.TimelineToolCall:
		idx, ok := er.byToolCall[item.CallID]
		if !ok {
			return protocol.TimelineRow{}, false
		}
		row := er.rows[idx]
		if er.byToolCallExtra != nil {
			if q := er.byToolCallExtra[item.CallID]; q != nil {
				if next, hasNext := q.pop(); hasNext {
					er.byToolCall[item.CallID] = next
					if q.idxs == nil {
						delete(er.byToolCallExtra, item.CallID)
					}
					return row, true
				}
				delete(er.byToolCallExtra, item.CallID)
			}
		}
		delete(er.byToolCall, item.CallID)
		return row, true
	case protocol.TimelineNotification:
		k := notifRowKey{severity: item.Severity, text: item.Text}
		idx, ok := er.byNotif[k].pop()
		if !ok {
			return protocol.TimelineRow{}, false
		}
		if er.byNotif[k].idxs == nil {
			delete(er.byNotif, k)
		}
		return er.rows[idx], true
	default:
		idx, ok := er.byType[item.Type].pop()
		if !ok {
			return protocol.TimelineRow{}, false
		}
		if er.byType[item.Type].idxs == nil {
			delete(er.byType, item.Type)
		}
		return er.rows[idx], true
	}
}

// resume makes the sink continue with the rows its turn already has.
func (s *managerSink) resume(rows []protocol.TimelineRow) {
	s.earlier = newEarlierRows(rows)
	s.shownLen = nil
	for i := range rows {
		if n := len(rows[i].Item.Text); n > 0 {
			if s.shownLen == nil {
				s.shownLen = make(map[int64]int, 8)
			}
			s.shownLen[rows[i].Sequence] = n
		}
	}
}

// addRowLocked stores a row of the turn, or takes the row over that the same event produced before a daemon restart.
func (s *managerSink) addRowLocked(item protocol.TimelineItem) (protocol.TimelineRow, error) {
	if s.turnCut() {
		// Nothing settles the rows a turn that was cut short still gets.
		settleOpenRow(&item)
	}
	if row, ok := s.earlier.take(item); ok {
		if item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning {
			row.Item.Text = item.Text
			row.Item.Streaming = item.Streaming
			err := s.mgr.store.UpdateTimelineRow(row)
			s.mgr.invalidateTimelineView(s.sessionID)
			return row, err
		}
		return row, nil
	}
	if item.Type == protocol.TimelineToolCall {
		s.calls.Add(1)
	}
	return s.mgr.store.AppendTimelineRow(s.sessionID, s.epoch, item)
}

// newTextLocked returns the part of text, just added to row, that clients have not received before a restart.
func (s *managerSink) newTextLocked(row *protocol.TimelineRow, text string) string {
	known := s.shownLen[row.Sequence]
	total := len(row.Item.Text)
	switch {
	case known >= total:
		return ""
	case total-len(text) >= known:
		return text
	}
	return row.Item.Text[known:]
}

var _ providers.AutonomousTurnResumer = (*sessionReporter)(nil)
