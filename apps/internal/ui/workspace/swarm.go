package workspace

import (
	"cmp"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwarmsMemo is the swarms at work that the session sessionID names started. It changes only when one of them did.
func SwarmsMemo(cx *core.Scope, app *state.AppState, sessionID func() string) func() []protocol.SwarmInfo {
	return core.NewMemoFunc(cx, func() []protocol.SwarmInfo { return app.SwarmsOf(sessionID()) }, func(a, b []protocol.SwarmInfo) bool { return slices.EqualFunc(a, b, EqualSwarm) }).Get
}

func equalSwarmBudget(a, b protocol.SwarmBudget) bool {
	return a.CostUSD == b.CostUSD &&
		a.MaxCostUSD == b.MaxCostUSD &&
		a.CostUnknown == b.CostUnknown &&
		a.Minutes == b.Minutes &&
		a.MaxMinutes == b.MaxMinutes &&
		reviewdata.EqualPtr(a.Stop, b.Stop)
}

func EqualSwarm(a, b protocol.SwarmInfo) bool {
	return a.ID == b.ID &&
		a.CallerSessionID == b.CallerSessionID &&
		a.MaxWorkers == b.MaxWorkers &&
		equalSwarmBudget(a.Budget, b.Budget) &&
		slices.EqualFunc(a.Tasks, b.Tasks, EqualSwarmTask) &&
		slices.EqualFunc(a.Messages, b.Messages, equalSwarmMessage)
}

func equalSwarmMessage(a, b protocol.SwarmMessage) bool {
	return a.ID == b.ID &&
		reviewdata.EqualTime(a.At, b.At) &&
		a.From == b.From &&
		slices.Equal(a.To, b.To) &&
		a.Text == b.Text
}

// SwarmProgress says how many tasks of the swarms are done, of how many.
func SwarmProgress(cx *core.Scope, swarms []protocol.SwarmInfo) string {
	done, all := 0, 0
	for _, sw := range swarms {
		all += len(sw.Tasks)
		done += countTasks(sw, protocol.SwarmStateDone)
	}
	return locales.SwarmProgress(cx, strconv.Itoa(done), strconv.Itoa(all))
}

func countTasks(sw protocol.SwarmInfo, taskState string) (n int) {
	for _, t := range sw.Tasks {
		if t.State == taskState {
			n++
		}
	}
	return n
}

// SwarmBudgetText says what a swarm used of its money and its time, and of a swarm that ends early why.
func SwarmBudgetText(cx *core.Scope, sw protocol.SwarmInfo) string {
	b := sw.Budget
	if b.Stop != nil && b.Stop.Kind != protocol.LimitSwarmEnded {
		return TurnLimitText(cx, *b.Stop)
	}
	cost := formatUSD(b.CostUSD)
	if b.CostUnknown {
		cost = locales.CostAtLeast(cx, cost)
	}
	return locales.SwarmBudget(cx, cost, formatUSD(b.MaxCostUSD), strconv.Itoa(int(math.Round(b.Minutes))), strconv.Itoa(b.MaxMinutes))
}

// SwarmCounts says how many tasks of a swarm run and wait.
func SwarmCounts(cx *core.Scope, sw protocol.SwarmInfo) string {
	return locales.SwarmCounts(cx, strconv.Itoa(countTasks(sw, protocol.SwarmStateRunning)), strconv.Itoa(countTasks(sw, protocol.SwarmStateWaiting)))
}

func swarmStateRank(s string) int {
	switch s {
	case protocol.SwarmStateRunning:
		return 0
	case protocol.SwarmStateWaiting:
		return 1
	case protocol.SwarmStateDone:
		return 2
	}
	return 0
}

// SwarmTasks are the tasks of a swarm as a reader looks for them: at work, waiting in the order they get their turn, done.
func SwarmTasks(sw protocol.SwarmInfo) []protocol.SwarmTaskState {
	n := len(sw.Tasks)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return []protocol.SwarmTaskState{sw.Tasks[0]}
	}
	var nRun, nWait int
	for i := range sw.Tasks {
		switch sw.Tasks[i].State {
		case protocol.SwarmStateWaiting:
			nWait++
		case protocol.SwarmStateDone:
		default:
			nRun++
		}
	}
	out := make([]protocol.SwarmTaskState, n)
	pRun, pWait, pDone := 0, nRun, nRun+nWait
	for i := range sw.Tasks {
		t := sw.Tasks[i]
		switch t.State {
		case protocol.SwarmStateWaiting:
			out[pWait] = t
			pWait++
		case protocol.SwarmStateDone:
			out[pDone] = t
			pDone++
		default:
			out[pRun] = t
			pRun++
		}
	}
	if nWait > 1 {
		slices.SortStableFunc(out[nRun:nRun+nWait], func(a, b protocol.SwarmTaskState) int {
			return cmp.Compare(b.Priority, a.Priority)
		})
	}
	return out
}

func EqualSwarmTask(a, b protocol.SwarmTaskState) bool {
	return a.TaskID == b.TaskID &&
		a.Title == b.Title &&
		a.SessionID == b.SessionID &&
		a.Host == b.Host &&
		a.Priority == b.Priority &&
		a.State == b.State &&
		a.Reason == b.Reason &&
		a.Cause == b.Cause &&
		a.Retries == b.Retries &&
		equalTimePtr(a.NotBefore, b.NotBefore)
}

func SwarmTaskIcon(t protocol.SwarmTaskState) *core.SVG {
	switch t.State {
	case protocol.SwarmStateRunning:
		return lucide.CircleDot()
	case protocol.SwarmStateDone:
		return lucide.CircleCheck()
	}
	return lucide.Clock()
}

func SwarmTaskLabel(cx *core.Scope, t protocol.SwarmTaskState) string {
	switch t.State {
	case protocol.SwarmStateRunning:
		return locales.SwarmTaskRunning(cx)
	case protocol.SwarmStateDone:
		return locales.SwarmTaskDone(cx)
	}
	return locales.SwarmTaskWaiting(cx)
}

// SwarmTaskDetail says why a task waits, on which computer it is and how often it was tried again.
func SwarmTaskDetail(cx *core.Scope, t protocol.SwarmTaskState) string {
	text := ""
	add := func(s string) {
		if s != "" && text != "" {
			text += " · "
		}
		text += s
	}
	if t.State == protocol.SwarmStateWaiting {
		add(swarmWait(cx, t))
	}
	add(t.Host)
	if t.Retries > 0 {
		add(locales.SwarmTaskRetries(cx, t.Retries))
	}
	return text
}

func swarmWait(cx *core.Scope, t protocol.SwarmTaskState) string {
	switch t.Cause {
	case protocol.SwarmWaitLimit:
		return locales.SwarmWaitLimit(cx)
	case protocol.SwarmWaitRoom:
		return locales.SwarmWaitRoom(cx)
	case protocol.SwarmWaitRetry:
		if t.NotBefore != nil {
			return locales.SwarmWaitRetryAt(cx, MessageClock(*t.NotBefore))
		}
		return locales.SwarmWaitRetry(cx)
	case protocol.SwarmWaitHost:
		// Which computer and what it lacks is only in the daemon's words.
		return locales.SwarmWaitHost(cx) + "\n" + t.Reason
	}
	return t.Reason
}

// SwarmTaskSession is the session of a task's worker, or "" while it has none or when it is on another computer.
func SwarmTaskSession(app *state.AppState, t protocol.SwarmTaskState) string {
	if app.Session(t.SessionID) == nil {
		return ""
	}
	return t.SessionID
}
