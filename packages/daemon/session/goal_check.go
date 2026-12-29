//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// goalCheckTries is how many checks of a goal may fail one after another before it waits for a person.
const goalCheckTries = 3

var (
	errGoalCheckOutdated = errors.New("the agent went on")
	errGoalCheckChanged  = errors.New("the goal changed")
	errGoalCheckLeft     = errors.New("the daemon closes")
)

// GoalCheckResult is how the check command of a goal ended.
type GoalCheckResult struct {
	ExitCode int
	// Output is the end of what it printed.
	Output string
	// Unfinished is protocol.ArenaCheckTimedOut or protocol.ArenaCheckNotStarted for a check without a verdict.
	Unfinished string
}

// GoalCheckRunner runs the check command of a goal in the folder of its session until it ends or ctx does.
type GoalCheckRunner func(ctx context.Context, session protocol.SessionSnapshot, command string) GoalCheckResult

// SetGoalCheckRunner registers how the checks of goals run.
func (m *Manager) SetGoalCheckRunner(fn GoalCheckRunner) { m.goalCheck.Store(&fn) }

// goalCheckRun is the check that ran at the end of a goal turn.
type goalCheckRun struct {
	turnID  string
	command string
	res     GoalCheckResult
	// canceled means that the turn was stopped during the check, outdated that the agent began to work again by itself, and changed that the goal is another one now.
	canceled, outdated, changed bool
}

// verdict says what the check found: whether it passed, and otherwise why not and whether that is for a person to solve and not for the agent.
func (r goalCheckRun) verdict() (passed, needsPerson bool, reason string) {
	switch {
	case r.res.Unfinished == protocol.ArenaCheckTimedOut:
		return false, true, "The goal's check ran out of time."
	case r.res.Unfinished != "":
		return false, true, "The goal's check could not start."
	case r.res.ExitCode == 0:
		return true, false, ""
	case r.res.ExitCode == 126, r.res.ExitCode == 127:
		// What the shell answers for a command it cannot run or find.
		return false, true, fmt.Sprintf("The goal's check could not run its command (exit code %d).", r.res.ExitCode)
	case r.res.ExitCode < 0:
		return false, false, "The goal's check failed: it was ended by a signal."
	}
	return false, false, fmt.Sprintf("The goal's check failed with exit code %d.", r.res.ExitCode)
}

// checkGoal runs the check of the session's goal when the goal turn that just ended says that the goal is complete. It runs as the last part of the turn, so the session still reads as at work: prompts wait in the queue, a stop ends it and an update of the daemon waits for it. It reports whether the turn was left to the next daemon because this one closes.
func (m *Manager) checkGoal(ctx context.Context, la *liveSession, turnID string, res *providers.TurnResult) (left bool) {
	la.mu.Lock()
	wanted := la.goalCheckWantedLocked(turnID)
	id := la.snap.ID
	la.mu.Unlock()
	if !wanted {
		return false
	}
	if v, ok := parseGoalVerdict(m.turnReplyText(id, turnID)); !ok || v.status != protocol.GoalVerdictComplete {
		return false
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	la.mu.Lock()
	if !la.goalCheckWantedLocked(turnID) {
		la.mu.Unlock()
		return false
	}
	la.goal.stopCheck = cancel
	run := goalCheckRun{turnID: turnID, command: la.snap.Goal.Check}
	unread := la.closeSteeringLocked()
	snap := la.snap
	la.mu.Unlock()
	if m.closing.Load() {
		// CaptureRunningForRestart may have been here already.
		cancel(errGoalCheckLeft)
	}
	m.requeueLateSteers(la, unread)
	m.setActivity(la, turnID, commandActivity(run.command))
	if fn := m.goalCheck.Load(); fn != nil {
		run.res = (*fn)(ctx, snap, run.command)
	} else {
		run.res = GoalCheckResult{ExitCode: -1, Unfinished: protocol.ArenaCheckNotStarted}
	}
	run.res.Output = strings.TrimSpace(m.redactorFor(snap.WorkspaceID).Redact(run.res.Output))

	la.mu.Lock()
	la.goal.stopCheck = nil
	cause := context.Cause(ctx)
	if errors.Is(cause, errGoalCheckLeft) && la.stoppedTurnID != turnID {
		la.mu.Unlock()
		m.leaveCheckedTurn(la, turnID, res)
		return true
	}
	run.outdated = errors.Is(cause, errGoalCheckOutdated)
	run.changed = errors.Is(cause, errGoalCheckChanged)
	run.canceled = cause != nil && !run.outdated && !run.changed
	la.goal.checked = &run
	la.mu.Unlock()
	return false
}

// goalCheckWantedLocked reports whether turnID is a goal turn whose completion the goal's check has to confirm. Caller holds la.mu.
func (la *liveSession) goalCheckWantedLocked(turnID string) bool {
	g := la.snap.Goal
	return g != nil && g.Check != "" && g.RunID == turnID && la.snap.ActiveTurnID == turnID && la.goal.toolUse && la.abortedTurnID != turnID
}

// leaveCheckedTurn leaves a turn whose check the end of the daemon cut short. The next daemon ends a turn that lives on in a worker once more, which starts the check over, and goes on with any other like with a turn that was cut.
func (m *Manager) leaveCheckedTurn(la *liveSession, turnID string, res *providers.TurnResult) {
	if res.Settle == nil {
		m.leaveEndedTurn(la, turnID, res, nil)
		return
	}
	// The worker keeps the outcome until it hears that it is stored, so the next daemon counts its usage.
	m.requeueLateSteers(la, res.Undelivered)
	la.mu.Lock()
	id := la.snap.ID
	la.mu.Unlock()
	m.leaveTurn(id, turnID)
}

// stopGoalCheckLocked ends the check that runs for la's goal, if any, because of cause, and returns a channel that closes once its turn is settled. Caller holds la.mu.
func (la *liveSession) stopGoalCheckLocked(cause error) <-chan struct{} {
	if la.goal.stopCheck == nil {
		return nil
	}
	settled := make(chan struct{})
	la.finishChans = append(la.finishChans, settled)
	la.goal.stopCheck(cause)
	return settled
}

// forgiveGoalChecksLocked starts the count of failed checks over, for a person who took part. Caller holds la.mu.
func (la *liveSession) forgiveGoalChecksLocked() {
	if g := la.snap.Goal; g != nil && g.CheckFailures > 0 {
		next := *g
		next.CheckFailures = 0
		la.snap.Goal = &next
	}
}
