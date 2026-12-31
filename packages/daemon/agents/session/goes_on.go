//go:build !js

package session

import (
	"context"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Work that goes on by itself: a session that stopped at its usage limit continues at the reset, one that waits for its subagents continues with their results, and one whose turn a closing daemon ended continues in the next daemon. Whoever started that work, a schedule or a workflow, follows it here until it is really over.

// continuation is the turn a session gets because the previous daemon ended the one it had. done is closed once that turn was started, or could not be, which is err.
type continuation struct {
	done chan struct{}
	err  error
}

func (c *continuation) pending() bool {
	if c == nil {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// GoesOn reports whether the session is at work, or goes on by itself with the work it was given last: at the reset of its usage limit, with the results of the sessions it waits for, or after a restart of the daemon.
func (m *Manager) GoesOn(sessionID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.snap.Archived {
		return false
	}
	return la.snap.Status == protocol.SessionStatusRunning || la.snap.Status == protocol.SessionStatusInitializing || la.snap.UsageLimit.WaitingForReset() || la.snap.WaitingOn != nil || la.continues.pending()
}

// WaitForRestart blocks until a session whose turn the previous daemon ended got its next one, and returns at once for any other. The error says why the session does not go on, or is that of ctx.
func (m *Manager) WaitForRestart(ctx context.Context, sessionID string) error {
	la, ok := m.lookup(sessionID)
	if !ok || la.continues == nil {
		return nil
	}
	select {
	case <-la.continues.done:
		return la.continues.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitForWork is WaitForFinish for whoever made the session for a piece of work: it also waits while the session goes on by itself. It returns the error of a session that was to go on after a restart and could not. A session that is stopped while it waits for its subagents counts as canceled.
func (m *Manager) WaitForWork(ctx context.Context, sessionID string) (protocol.WaitForFinishResponse, error) {
	for {
		res, err := m.WaitForTurn(ctx, sessionID)
		if err != nil || res.TimedOut || res.Canceled || res.Session.WaitingOn == nil {
			return res, err
		}
		turnID, stopped := m.waitWhileWaiting(ctx, sessionID)
		if ctx.Err() != nil {
			res.TimedOut = true
			return res, nil
		}
		if stopped && turnID == res.TurnID {
			res.Canceled = true
			return res, nil
		}
	}
}

// WaitForTurn is WaitForWork for whoever sent a message into a session that also does other work: it does not wait for the subagents, which may be about that.
func (m *Manager) WaitForTurn(ctx context.Context, sessionID string) (protocol.WaitForFinishResponse, error) {
	if err := m.WaitForRestart(ctx, sessionID); err != nil {
		snap, _ := m.Get(sessionID)
		if ctx.Err() != nil {
			return protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, nil
		}
		return protocol.WaitForFinishResponse{Session: snap}, err
	}
	for {
		res, err := m.WaitForFinish(ctx, sessionID)
		if err != nil || res.TimedOut || res.Session.Status != protocol.SessionStatusError {
			return res, err
		}
		if !m.WaitForResume(ctx, sessionID) {
			res.TimedOut = ctx.Err() != nil
			return res, nil
		}
	}
}

// waitWhileWaiting blocks while the session has no turn because it waits for its subagents or a lock. It returns the session's last turn then, and whether somebody stopped the work it was about.
func (m *Manager) waitWhileWaiting(ctx context.Context, sessionID string) (lastTurnID string, stopped bool) {
	t := time.NewTicker(m.orch.waitCheckInterval / 10)
	defer t.Stop()
	for {
		la, ok := m.lookup(sessionID)
		if !ok {
			return "", false
		}
		la.mu.Lock()
		waits := la.snap.WaitingOn != nil && la.snap.ActiveTurnID == ""
		lastTurnID, operation := la.lastTurnID, la.snap.Labels[operationLabel]
		la.mu.Unlock()
		if stopped = m.stops.has(sessionID) || m.stops.hasEnded(operation); stopped || !waits {
			return lastTurnID, stopped
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return lastTurnID, false
		}
	}
}

// StopWork ends the work of a session and what the session started: its turn, or its wait for a usage limit to reset.
func (m *Manager) StopWork(sessionID string) {
	m.dropUsageWait(sessionID)
	_ = m.Stop(sessionID)
}

// dropUsageWait keeps a session from going on by itself once its usage limit resets.
func (m *Manager) dropUsageWait(sessionID string) {
	if _, waiting := m.PendingResume(sessionID); waiting {
		off := false
		_, _ = m.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: sessionID, AutoResume: &off})
	}
}

// releaseContinuations lets everybody go on who waits for a session of the previous daemon. failed has the sessions whose next turn could not start.
func (m *Manager) releaseContinuations(failed map[string]error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, la := range m.sessions {
		if !la.continues.pending() {
			continue
		}
		if err := failed[id]; err != nil {
			la.continues.err = fmt.Errorf("the session could not go on after the daemon restarted: %w", err)
		}
		close(la.continues.done)
	}
}
