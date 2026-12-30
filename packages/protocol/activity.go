package protocol

import "time"

// ActivityKind is what a session does at the moment, finer than its SessionStatus. It is an open string: a client reads a kind it does not know as ActivityWorking.
type ActivityKind string

const (
	// ActivityWorking is a running turn that does nothing more specific: the model thinks or writes its reply, or a tool runs that has no kind of its own.
	ActivityWorking ActivityKind = "working"
	// ActivityWriting changes files.
	ActivityWriting ActivityKind = "writing"
	// ActivityTesting runs tests.
	ActivityTesting ActivityKind = "testing"
	// ActivityBuilding compiles or bundles.
	ActivityBuilding ActivityKind = "building"
	// ActivityReading reads or searches files or pages.
	ActivityReading ActivityKind = "reading"
	// ActivityCommand runs any other command.
	ActivityCommand ActivityKind = "command"
	// ActivityWaiting goes on once something else happens: the user answers, another session or a subagent ends, a lock is free, a usage limit resets, or a command that only waits returns.
	ActivityWaiting ActivityKind = "waiting"
	// ActivityQuiet is a running turn that has given no sign of life for QuietAfter: the model does not answer, or a tool runs without a word. It may still go on. It is read from SessionSnapshot.QuietSince and never sent as SessionSnapshot.Activity.
	ActivityQuiet ActivityKind = "quiet"
	// ActivityIdle does nothing.
	ActivityIdle ActivityKind = "idle"
)

// QuietAfter is how long a running turn gives no sign of life before it counts as quiet. Long builds and tests without output stay below it mostly, and it is well before the stall watchdog ends the turn (DefaultTurnStallMinutes).
const QuietAfter = 10 * time.Minute

// activityRank orders kinds by how much they say about work that does several things at once, the most telling highest. Unknown kinds rank lowest.
var activityRank = map[ActivityKind]int{
	ActivityTesting:  9,
	ActivityBuilding: 8,
	ActivityWriting:  7,
	ActivityWaiting:  6,
	ActivityCommand:  5,
	ActivityReading:  4,
	ActivityWorking:  3,
	ActivityQuiet:    2,
	ActivityIdle:     1,
}

// MoreTelling returns the kind that says more about work that does both a and b.
func MoreTelling(a, b ActivityKind) ActivityKind {
	if activityRank[b] > activityRank[a] {
		return b
	}
	return a
}

// SessionActivity is what a session does at the moment. Its snapshot's Activity only tells what a running turn does, so waiting and idle are read from the rest of the snapshot, and a daemon that does not send Activity still gives working, waiting or idle.
func SessionActivity(a SessionSnapshot) ActivityKind {
	switch {
	case a.Archived || a.Status == SessionStatusClosed:
		return ActivityIdle
	case SessionNeedsInput(a), a.WaitingOn != nil, a.UsageLimit.WaitingForReset() && a.Status == SessionStatusError:
		return ActivityWaiting
	case inTurn(a) && a.QuietSince != nil:
		return ActivityQuiet
	case inTurn(a):
		if activityRank[a.Activity] > 0 {
			return a.Activity
		}
		return ActivityWorking
	case hasRunningSubagent(a):
		return ActivityWaiting
	}
	return ActivityIdle
}
