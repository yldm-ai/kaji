//go:build !js

package session

import (
	"log"
	"log/slog"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Restart hold: while the daemon settles for an update restart (the server's daemon.prepare_restart), no new turn starts. A prompt that arrives meanwhile waits in its session's queue, as it does behind a running turn, and a turn that ends leaves the rest of its queue waiting. The sessions holding prompts are recorded in the store, so the end of the hold, or the daemon that comes up after the restart, starts them.

// HoldTurns switches the restart hold. Releasing it starts the first waiting prompt of every session that held one.
func (m *Manager) HoldTurns(hold bool) {
	if hold {
		m.turnHold.Store(true)
		return
	}
	if m.turnHold.Swap(false) {
		m.ResumeHeldTurns()
	}
}

// closeStartWait bounds how long HoldTurnsForClose waits for prompts that are being started.
const closeStartWait = 5 * time.Second

// HoldTurnsForClose keeps turns from starting in a daemon that closes: they would end with it. It returns once every prompt that was just being started is either in the queue or on the timeline, so the next daemon finds it. Call it before CaptureRunningForRestart.
func (m *Manager) HoldTurnsForClose() {
	m.closing.Store(true)
	for deadline := time.Now().Add(closeStartWait); m.promptsMoving() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.sessions {
		la.mu.Lock()
		if la.reattachHeld {
			// Only this daemon knew that the session holds prompts.
			m.noteHeld(la.snap.ID)
		}
		la.mu.Unlock()
	}
}

// beginStart marks a prompt as on its way to a turn or into the queue until the returned func is called.
func (m *Manager) beginStart() func() {
	m.starting.Add(1)
	return func() { m.starting.Add(-1) }
}

// promptsMoving reports whether a prompt is neither in a queue nor on a timeline.
func (m *Manager) promptsMoving() bool {
	if m.starting.Load() > 0 {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.sessions {
		la.mu.Lock()
		moving := la.handover != nil
		la.mu.Unlock()
		if moving {
			return true
		}
	}
	return false
}

// closeTurnWait bounds how long WaitForCutTurns waits. Whoever replaces the daemon or stops it waits only for so long as well.
const closeTurnWait = 3 * time.Second

// beginRun marks a turn or a compaction as at work in this daemon until the returned func is called, after its end was written down.
func (m *Manager) beginRun() func() {
	m.running.Add(1)
	return func() { m.running.Add(-1) }
}

// CutTurnsForClose ends the turns that would otherwise end only with the process, which tells nobody what they used or where their agent was. Those are the turns whose agent runs in the daemon, because no worker could be started, and does not end with its provider. A turn whose agent has not got its prompt yet is left alone: the next daemon sends the prompt again. Call it after CaptureRunningForRestart and after the workers were let go, whose turns go on.
func (m *Manager) CutTurnsForClose() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.sessions {
		la.mu.Lock()
		if id := la.snap.ActiveTurnID; id != "" && la.promptedTurnID == id && la.cancelTurn != nil && la.snap.Labels[resumeOnStartupLabel] == "true" {
			la.cancelTurn()
		}
		la.mu.Unlock()
	}
}

// WaitForCutTurns returns once every turn that ended with the closing daemon wrote down what it used and left behind, or after closeTurnWait. Call it before the store closes.
func (m *Manager) WaitForCutTurns() {
	for deadline := time.Now().Add(closeTurnWait); m.running.Load() > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			slog.Warn("turns did not end with the daemon, so what they used is not known", "turns", m.running.Load())
			return
		}
	}
}

// TurnsHeld reports whether a restart hold is in effect or the daemon closes.
func (m *Manager) TurnsHeld() bool { return m.turnHold.Load() || m.closing.Load() }

// noteHeld records that sessionID holds prompts for the end of the restart hold.
func (m *Manager) noteHeld(sessionID string) {
	if err := m.store.AddRestartHeldSession(sessionID); err != nil {
		log.Printf("session %s: record prompt held for restart: %v", sessionID, err)
	}
}

// turnsHeldLocked reports whether la may not start a turn now: a restart hold is in effect, the daemon closes, or the work its worker did while no daemon ran is still being applied. Caller holds la.mu.
func (m *Manager) turnsHeldLocked(la *liveSession) bool { return m.TurnsHeld() || la.reattaching }

// queueParkedLocked reports whether the queue of la waits until the session comes back from the archive (resumeUnarchived), because nobody has spoken to it since it was archived. Its worktree may be gone. Caller holds la.mu.
func (la *liveSession) queueParkedLocked() bool { return la.snap.Archived && la.parked }

// noteHeldLocked records that la holds prompts for the end of what holds them. Caller holds la.mu.
func (m *Manager) noteHeldLocked(la *liveSession) {
	if la.reattaching {
		la.reattachHeld = true
		if !m.closing.Load() {
			return
		}
	}
	m.noteHeld(la.snap.ID)
}

// ResumeHeldTurns starts the first waiting prompt, or the next goal turn, of every session recorded as held by a restart hold. It does nothing while a hold is in effect. The daemon calls it at start for the prompts the previous daemon held for its restart.
func (m *Manager) ResumeHeldTurns() {
	defer m.beginStart()()
	if m.TurnsHeld() {
		return
	}
	ids, err := m.store.TakeRestartHeldSessions()
	if err != nil {
		log.Printf("sessions: read prompts held for restart: %v", err)
		return
	}
	for _, id := range ids {
		m.resumeHeld(id)
	}
}

// resumeUnarchived starts what waited in a session for the end of a restart hold or for the budget of the day, when that came while the session was archived.
func (m *Manager) resumeUnarchived(sessionID string) {
	defer m.beginStart()()
	if !m.TurnsHeld() {
		held, err := m.store.TakeRestartHeldSession(sessionID)
		if err != nil {
			log.Printf("session %s: read prompts held for restart: %v", sessionID, err)
		}
		if held {
			m.resumeHeld(sessionID)
		}
	}
	if la, ok := m.lookup(sessionID); ok && m.AutomationsStoppedUntil().IsZero() {
		m.resumeAutomation(la)
	}
}

func (m *Manager) resumeHeld(sessionID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	la.mu.Lock()
	st := la.snap.Status
	if la.reattaching {
		// The end of the reattachment starts the prompts instead.
		m.noteHeldLocked(la)
		la.mu.Unlock()
		return
	}
	if la.snap.Archived {
		// Nothing starts in an archived session, whose worktree may be gone. The record stays for when it comes back (resumeUnarchived).
		m.noteHeld(sessionID)
		la.mu.Unlock()
		return
	}
	if la.rewinding || st == protocol.SessionStatusRunning || st == protocol.SessionStatusInitializing || st == protocol.SessionStatusClosed {
		la.mu.Unlock()
		return
	}
	if len(la.snap.QueuedMessages) == 0 {
		la.mu.Unlock()
		// A held goal turn was dropped rather than queued; the goal continues if it is still active.
		m.continueGoal(sessionID)
		return
	}
	next := la.takeQueuedLocked()
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	defer la.beginHandoverLocked()()
	la.mu.Unlock()
	// The queued prompt already holds its delivery receipt, so dispatch it directly, as the end of a turn does.
	if _, err := m.deliverPrompt(protocol.SendSessionMessageRequest{
		SessionID:        sessionID,
		Text:             next.Text,
		Attachments:      next.Attachments,
		TurnStallMinutes: next.TurnStallMinutes,
		Spoken:           next.Spoken,
		SentFor:          next.SentFor,
		GoOn:             next.GoOn,
		Automation:       next.Automation,
	}, next.ClientMessageID, next.Source, true); err != nil {
		log.Printf("session %s: send prompt held for restart: %v", sessionID, err)
	}
}
