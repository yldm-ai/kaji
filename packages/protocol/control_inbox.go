package protocol

import (
	"slices"
	"time"
)

// Reasons why something is in the inbox of the control center.
const (
	InboxApproval = "approval" // asks to be allowed something
	InboxWait     = "wait"     // waits for an answer, or goes on only when someone says so
	InboxOverdue  = "overdue"  // its ETA has passed
	InboxFailure  = "failure"  // its last turn failed
	InboxChecks   = "checks"   // its tests, or the checks of its open pull request, failed
	InboxDue      = "due"      // its ETA is within InboxDueWithin
)

// InboxReasons lists the reasons in the order that they are shown.
var InboxReasons = []string{InboxApproval, InboxWait, InboxOverdue, InboxFailure, InboxChecks, InboxDue}

// InboxDueWithin is how long before its ETA a task enters the inbox.
const InboxDueWithin = time.Hour

// ControlInbox is what somebody should look at on the hosts that are online: more than ControlDigest.NeedsInput, which has only the sessions that wait for an answer, but those of offline hosts too.
type ControlInbox struct {
	Total int `json:"total"`
	// NeedsInput is how many of the items are sessions in the list needsInput beside it.
	NeedsInput int `json:"needsInput"`
	// Reasons counts the items by reason. One with several counts under each, so the sum can exceed Total.
	Reasons map[string]int     `json:"reasons"`
	Items   []ControlInboxItem `json:"items"`
}

// ControlInboxItem is a session with its registered tasks and ledger records, or one of these without a session.
type ControlInboxItem struct {
	ServerID  string `json:"serverId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	// TaskKey or RecordID name a registered task or a ledger record without a session.
	TaskKey  string `json:"taskKey,omitempty"`
	RecordID string `json:"recordId,omitempty"`
	// Reasons are in the order of InboxReasons.
	Reasons []string `json:"reasons"`
}

type inboxID struct{ server, session, task, record string }

// NewControlInbox collects the inbox from what the control center knows. The control page and the digest both show its result, so that they agree.
func NewControlInbox(hosts []ControlHost, tasks []ControlTask, ledger []TaskRecord, now time.Time) *ControlInbox {
	found := map[inboxID]map[string]bool{}
	var order []inboxID
	add := func(id inboxID, reasons ...string) {
		if len(reasons) == 0 {
			return
		}
		if id.session != "" {
			id.task, id.record = "", ""
		}
		if found[id] == nil {
			found[id] = map[string]bool{}
			order = append(order, id)
		}
		for _, r := range reasons {
			found[id][r] = true
		}
	}
	out := &ControlInbox{Reasons: map[string]int{}, Items: []ControlInboxItem{}}
	for _, h := range hosts {
		if !h.Online {
			continue
		}
		for _, s := range h.Sessions {
			if SessionStateFinished(s.State) {
				continue
			}
			waits := s.WaitingSince() != nil
			if waits {
				out.NeedsInput++
			}
			add(inboxID{server: h.ServerID, session: s.ID}, sessionInboxReasons(s, waits)...)
		}
	}
	for _, t := range tasks {
		if !t.HostOffline && (t.Pending || !SessionStateFinished(t.State)) {
			add(inboxID{server: t.ServerID, session: t.SessionID, task: t.Key}, taskInboxReasons(t, now)...)
		}
	}
	for _, r := range ledger {
		if !r.HostOffline && r.Status != TaskDone && r.Status != TaskArchived {
			add(inboxID{server: r.ServerID, session: r.SessionID, record: r.ID}, recordInboxReasons(r)...)
		}
	}
	for _, id := range order {
		has := found[id]
		if has[InboxApproval] {
			delete(has, InboxWait)
		}
		if has[InboxOverdue] {
			delete(has, InboxDue)
		}
		item := ControlInboxItem{ServerID: id.server, SessionID: id.session, TaskKey: id.task, RecordID: id.record}
		for _, r := range InboxReasons {
			if has[r] {
				item.Reasons = append(item.Reasons, r)
				out.Reasons[r]++
			}
		}
		out.Items = append(out.Items, item)
	}
	out.Total = len(out.Items)
	return out
}

func sessionInboxReasons(s ControlSession, waits bool) (reasons []string) {
	switch {
	case slices.ContainsFunc(s.AllNeeds(), func(n ControlNeed) bool { return approvalNeed(n.Kind) }):
		reasons = append(reasons, InboxApproval)
	case waits:
		reasons = append(reasons, InboxWait)
	}
	reasons = append(reasons, stateInboxReasons(s.State)...)
	if p := s.Progress; p != nil && p.Tests != nil && p.Tests.Failed > 0 {
		reasons = append(reasons, InboxChecks)
	}
	return reasons
}

func stateInboxReasons(state string) []string {
	switch state {
	case HookStateNeedsInput, HookStateWaitingInput:
		return []string{InboxWait}
	case HookStateFailed:
		return []string{InboxFailure}
	}
	return nil
}

func taskInboxReasons(t ControlTask, now time.Time) []string {
	reasons := stateInboxReasons(t.State)
	if t.Pending {
		// Its start is unfinished until someone registers it again.
		reasons = []string{InboxWait}
	}
	if t.Overdue {
		return append(reasons, InboxOverdue)
	}
	if t.ETA != nil && !t.ETA.Before(now) && t.ETA.Sub(now) <= InboxDueWithin {
		reasons = append(reasons, InboxDue)
	}
	return reasons
}

func recordInboxReasons(r TaskRecord) (reasons []string) {
	switch {
	case slices.ContainsFunc(r.Needs, func(n TaskNeed) bool { return approvalNeed(n.Kind) }):
		reasons = append(reasons, InboxApproval)
	case len(r.Needs) > 0, r.Status == TaskNeedsInput:
		reasons = append(reasons, InboxWait)
	}
	if r.Status == TaskFailed {
		reasons = append(reasons, InboxFailure)
	}
	if slices.ContainsFunc(r.PullRequests, func(p TaskPullRequest) bool {
		return p.Checks == "failed" && p.State != "closed" && p.State != "merged"
	}) {
		reasons = append(reasons, InboxChecks)
	}
	return reasons
}

// approvalNeed reports whether a need of this kind asks to be allowed something, whether the session says so or a permission request does.
func approvalNeed(kind string) bool { return kind == NeedApproval || kind == "permission" }
