//go:build !js

package session

import (
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// recheckRestarted is the event of a recheck that restarted the agent first.
const recheckRestarted = "agent-restarted"

// StaleWaitingInputAfter is how long an idle waiting_input session with no open question, permission or reported need may sit before reconciliation settles it to done or archived.
const StaleWaitingInputAfter = 24 * time.Hour

var errNothingToRecheck = errors.New("the session does not wait for an answer that can be checked again")

// signInRefused reports whether the last turn failed because the agent's sign-in was refused.
func signInRefused(a protocol.SessionSnapshot) bool {
	return a.Status == protocol.SessionStatusError && a.LastError != "" && providers.IsSignInError(errors.New(a.LastError))
}

// SignInRecheckPending reports whether a failed session with a refused sign-in still has automatic rechecks remaining while recheck_needs_after is enabled.
func SignInRecheckPending(a protocol.SessionSnapshot, delay time.Duration) bool {
	if delay <= 0 || !signInRefused(a) {
		return false
	}
	return a.Progress == nil || a.Progress.Recheck == nil || a.Progress.Recheck.Times < protocol.MaxSessionRechecks
}

// recheckSinceLocked is since when the session waits for something that it said itself or that a sign-in would solve, nil when it does not or something else holds it. An open question or permission is a real one and is never checked again. Caller holds la.mu.
func (la *liveSession) recheckSinceLocked() *time.Time {
	a := la.snap
	if !la.checksReadyLocked() || a.WaitingOn != nil || len(a.LaterMessages) > 0 || protocol.SessionNeedsInput(a) {
		return nil
	}
	switch {
	case signInRefused(a):
		since := a.UpdatedAt
		if a.AttentionTimestamp != nil {
			since = *a.AttentionTimestamp
		}
		return &since
	case a.Status == protocol.SessionStatusError:
		return nil
	}
	return a.Progress.NeedsSince()
}

// Recheck asks a session that has waited for an answer for delay whether it still needs one, and reports whether it did. An agent that lacks credentials is restarted first, as it may hold on to those it started with. merged are the session's pull requests that were merged.
//
// Note: why the session is asked rather than closed, see .agents/notes/implemented/feature/2026-12-29-old-waits-are-checked-again.md.
func (m *Manager) Recheck(sessionID string, now time.Time, delay time.Duration, merged []string) (bool, error) {
	la, ok := m.lookup(sessionID)
	if !ok || !m.ReadyForChecks(sessionID) {
		return false, nil
	}
	la.mu.Lock()
	since, a := la.recheckSinceLocked(), la.snap
	la.mu.Unlock()
	if since == nil || !a.Progress.RecheckDue(*since, now, delay) {
		return false, nil
	}
	signIn := signInRefused(a)
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindRecheck, Title: "Still needed?"}
	// Something it left running would end with the agent.
	restart := (signIn || a.Progress.NeedsCredentials()) && len(a.BackgroundWork) == 0
	if restart {
		m.releaseProviderSession(a.ID, a.Provider)
		src.Event = recheckRestarted
	}
	_, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: protocol.RecheckPrompt(a.Progress, *since, now, signIn, restart, merged)}, src)
	if errors.Is(err, errNothingToRecheck) || errors.Is(err, ErrStopped) {
		return false, nil
	}
	return err == nil, err
}

// ExpireRequest takes back the mark that a session waits for a permission when no permission or question is open any more, and reports whether it did.
func (m *Manager) ExpireRequest(sessionID string) (bool, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false, nil
	}
	la.mu.Lock()
	a := la.snap
	if la.deleted || a.Archived || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing ||
		len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 || !protocol.SessionNeedsInput(a) {
		la.mu.Unlock()
		return false, nil
	}
	a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = false, "", nil
	saved, err := m.store.SaveSession(a)
	if err != nil {
		la.mu.Unlock()
		return false, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return true, nil
}

// ReconcileStaleWaitingInput settles an idle waiting_input session with no open question, permission, reported need, proposal, queued message or unfinished goal after it has sat unchanged for after.
// Sessions with a stale cut-turn error or limit stop reconcile to done; unused sessions without a message (LastSequence == 0) archive when archiveUnused is true. Nobody used the session, so its UpdatedAt stays.
func (m *Manager) ReconcileStaleWaitingInput(sessionID string, now time.Time, after time.Duration, archiveUnused bool) (bool, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false, nil
	}
	la.mu.Lock()
	a := la.snap
	if la.deleted || la.rewinding || a.Archived || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing ||
		protocol.SessionNeedsInput(a) || a.Progress.NeedsSince() != nil || protocol.SessionWorking(a) || len(a.LaterMessages) > 0 ||
		a.MoveProposal != nil || a.SkillProposal != nil || len(a.RuleProposals) > 0 || len(a.QueuedMessages) > 0 ||
		// An active goal that a limit holds goes on once the limit is raised, which only its stop tells.
		(a.Goal != nil && a.Goal.Status != protocol.GoalComplete) ||
		protocol.SessionHookState(a) != protocol.HookStateWaitingInput {
		la.mu.Unlock()
		return false, nil
	}
	ref := a.UpdatedAt
	if ref.IsZero() {
		ref = a.CreatedAt
	}
	if after > 0 && (ref.IsZero() || now.Sub(ref) < after) {
		la.mu.Unlock()
		return false, nil
	}
	if ref.IsZero() {
		ref = now.UTC()
	}
	archived := false
	switch {
	case a.LastError != "" || (a.Limits != nil && a.Limits.Stop != nil):
		a.LastError = ""
		if a.Limits != nil && a.Limits.Stop != nil {
			lim := *a.Limits
			lim.Stop = nil
			a.Limits = &lim
		}
		if a.AttentionRequired && a.AttentionReason == protocol.AttentionError {
			a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = false, "", nil
		}
		if a.Finish == nil && a.LastSequence > 0 && protocol.SessionOver(a) {
			a.Finish = &protocol.SessionFinish{At: ref}
		}
	case a.LastSequence == 0 && archiveUnused:
		a.Archived = true
		a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = false, "", nil
		a.Finish = &protocol.SessionFinish{At: ref, AutoArchived: true}
		archived = true
	default:
		la.mu.Unlock()
		return false, nil
	}
	saved, err := m.store.SaveFinishedSession(a)
	if err != nil {
		la.mu.Unlock()
		return false, err
	}
	la.snap = saved
	if archived {
		la.parked = true
	}
	la.mu.Unlock()
	if archived {
		m.afterArchiveChange(saved)
	} else {
		m.broadcastUpdate(saved)
	}
	return true, nil
}
