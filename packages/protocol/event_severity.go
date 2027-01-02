package protocol

import "slices"

// Severities of an event, as those of a log. Whoever handles events takes the most severe first.
const (
	SeverityDebug    = "debug"    // how work goes in detail: turns, progress
	SeverityInfo     = "info"     // something happened that needs nobody
	SeverityWarning  = "warning"  // somebody should look: a question, a machine short of something, a conflict
	SeverityError    = "error"    // something failed, or a question was not answered in time
	SeverityCritical = "critical" // a whole host is about to stop working
)

// Severities lists them from the least severe on.
var Severities = []string{SeverityDebug, SeverityInfo, SeverityWarning, SeverityError, SeverityCritical}

// SeverityRank orders severities; an unknown one, as of an older Kaji, counts as info.
func SeverityRank(severity string) int {
	if i := slices.Index(Severities, severity); i >= 0 {
		return i
	}
	return slices.Index(Severities, SeverityInfo)
}

// Important reports whether ev is a warning or worse, or tells the end of one (Condition). Such an event is not dropped from a full queue. Its age counts as that of any other (HookEvent.Stale), and a summary of old events is never important, whatever it counts.
func (ev *HookEvent) Important() bool {
	return ev.Type != HookEventsBacklog && (ev.Condition() != "" || SeverityRank(ev.Level()) >= SeverityRank(SeverityWarning))
}

// Condition names what ev tells the beginning, a change or the end of: a session waits, a host is offline or short of something, a pull request has conflicts. Events with the same one keep their order, or what is over would seem to go on. It is empty for an event that stands for itself.
func (ev *HookEvent) Condition() string {
	what, of := "", ""
	switch ev.Type {
	case HookHostOffline, HookHostOnline:
		what = "link"
	case HookHostPressure:
		what = "pressure"
	case HookDaemonConfigError, HookDaemonConfigFixed:
		what = "config"
	case HookProviderLost, HookProviderReady:
		what = "provider"
		if ev.Provider != nil {
			of = ev.Provider.ID
		}
	case HookPRConflict, HookPRConflictSolved, HookPRChecksFailed, HookPRChecksPassed:
		what = "conflict"
		if ev.Type == HookPRChecksFailed || ev.Type == HookPRChecksPassed {
			what = "checks"
		}
		if ev.PullRequest != nil {
			of = ev.PullRequest.URL
		}
	default:
		if !ev.Asks() {
			return ""
		}
		what = "wait"
		if ev.Session != nil {
			of = ev.Session.ID
		}
	}
	return what + " " + ev.ServerID + " " + of
}

// Level is the severity of ev by what it says. Severity has it on events that were sent.
func (ev *HookEvent) Level() string {
	switch ev.Type {
	case HookEventsBacklog:
		if ev.Backlog != nil && SeverityRank(ev.Backlog.Severity) > SeverityRank(SeverityInfo) {
			return ev.Backlog.Severity
		}
		return SeverityInfo
	case HookSessionStarted, HookSessionFinished, HookSessionProgress:
		return SeverityDebug
	case HookSessionState:
		switch ev.State {
		case HookStateFailed:
			return SeverityError
		case HookStateNeedsInput, HookStateBlocked, HookStateWaitingInput, HookStateWaitingReset:
			return SeverityWarning
		}
		return SeverityDebug
	case HookSessionFailed:
		if ev.Turn != nil && ev.Turn.Continues {
			return SeverityWarning
		}
	case HookSessionQuestion, HookSessionPermission:
		return SeverityWarning
	case HookSessionStuck:
		if ev.Stuck != nil && ev.Stuck.Reason != StuckNoAnswer {
			return SeverityWarning
		}
		return SeverityError
	case HookHostPressure:
		switch {
		case ev.Host == nil || ev.Host.Level == PressureNone:
			return SeverityInfo
		case ev.Host.Level != PressureSevere:
			return SeverityWarning
		case ev.Host.Pressure != nil && ev.Host.Pressure.Kind == PressureDisk:
			// Nothing on the host can write any more, and it does not pass by itself.
			return SeverityCritical
		}
		return SeverityError
	case HookCloudBudget:
		if ev.Cloud != nil && ev.Cloud.Percent >= 100 {
			return SeverityError
		}
		return SeverityWarning
	case HookAuthExpired, HookAuthReduced, HookAuthQuotaUsed:
		return SeverityError
	case HookControlMoved, HookHostOffline, HookProviderLost, HookPRConflict, HookSwarmBudgetHit, HookPlacementQueued, HookCloudPaused, HookAuthExpiring, HookAuthQuotaLow, HookBrainPerson:
		return SeverityWarning
	}
	if ev.Failure() {
		return SeverityError
	}
	return SeverityInfo
}
