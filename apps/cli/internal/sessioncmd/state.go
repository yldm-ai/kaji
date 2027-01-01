//go:build !js

package sessioncmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionStates are the states a list shows, in its order: what may need someone first and what is over last.
var sessionStates = []string{
	protocol.HookStateRunning, protocol.HookStateNeedsInput, protocol.HookStateBlocked, protocol.HookStateWaitingInput, protocol.HookStateFailed, protocol.HookStateWaiting,
	protocol.HookStateWaitingReset, protocol.HookStateDone, protocol.HookStateClosed, protocol.HookStateArchived,
}

// sessionState is the session's state in the words the control center uses too.
func sessionState(a protocol.SessionSnapshot) string { return protocol.SessionHookState(a) }

func sessionStateRank(state string) int {
	switch state {
	case protocol.HookStateRunning:
		return 0
	case protocol.HookStateNeedsInput:
		return 1
	case protocol.HookStateBlocked:
		return 2
	case protocol.HookStateWaitingInput:
		return 3
	case protocol.HookStateFailed:
		return 4
	case protocol.HookStateWaiting:
		return 5
	case protocol.HookStateWaitingReset:
		return 6
	case protocol.HookStateDone:
		return 7
	case protocol.HookStateClosed:
		return 8
	case protocol.HookStateArchived:
		return 9
	default:
		return -1
	}
}

// stateLabel is sessionState with the reason a finished session is kept or was archived, as in "done, kept: uncommitted changes", and how often one that waits was asked whether it still has to.
func stateLabel(a protocol.SessionSnapshot) string {
	state := sessionState(a)
	if a.Finish != nil && a.Finish.Kept != nil && !a.Archived {
		state += ", kept: " + a.Finish.Kept.Text()
	}
	if why := a.Finish.ArchivedText(); why != "" && a.Archived {
		if a.Status == protocol.SessionStatusError && a.Finish.MergedPR == 0 {
			why = "it failed"
		}
		state += ": " + why
	}
	if p := a.Progress; state == protocol.HookStateBlocked && p != nil && p.Recheck != nil {
		state += fmt.Sprintf(", checked again %d of %d times", p.Recheck.Times, protocol.MaxSessionRechecks)
	}
	return state
}

// activityLabels name what a session does, and nothing between turns, as its state says more; a kind without one, from a newer daemon, does not get here as protocol.SessionActivity reads it as working.
var activityLabels = map[protocol.ActivityKind]string{
	protocol.ActivityWorking:  "working",
	protocol.ActivityWriting:  "writing code",
	protocol.ActivityTesting:  "running tests",
	protocol.ActivityBuilding: "compiling",
	protocol.ActivityReading:  "reading",
	protocol.ActivityCommand:  "running command",
	protocol.ActivityWaiting:  "waiting",
	protocol.ActivityQuiet:    "quiet",
}

// activityLabel is what the session does, and for a quiet one also how long nothing has come from it.
func activityLabel(a protocol.SessionSnapshot) string {
	kind := protocol.SessionActivity(a)
	if kind == protocol.ActivityQuiet {
		return "quiet for " + max(time.Since(*a.QuietSince), 0).Truncate(time.Minute).String()
	}
	return activityLabels[kind]
}

// waitingLabel says what a session that ended its turn waits for, "" when it does not wait.
func waitingLabel(w *protocol.SessionWaitingOn) string {
	if w == nil {
		return ""
	}
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	count(len(w.SessionIDs), "session", "sessions")
	count(w.Subagents, "background subagent", "background subagents")
	if w.Lock != "" {
		parts = append(parts, "lock "+w.Lock)
	}
	if len(parts) == 0 {
		return "move to another host"
	}
	return strings.Join(parts, ", ")
}

// turnElapsed is how long the running turn has taken, "" between turns.
func turnElapsed(a protocol.SessionSnapshot) string {
	if a.TurnStartedAt == nil {
		return ""
	}
	return max(time.Since(*a.TurnStartedAt), 0).Truncate(time.Second).String()
}

// failureReason says in one line why a session's last turn failed, "" when it did not.
func failureReason(a protocol.SessionSnapshot) string {
	if a.Status != protocol.SessionStatusError {
		return ""
	}
	return cmdutil.OneLine(a.LastError, 120)
}
