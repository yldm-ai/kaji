package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestControlInboxSaysWhatNeedsSomebody(t *testing.T) {
	now := time.Now()
	in := func(d time.Duration) *time.Time { return new(now.Add(d)) }
	session := func(id, state string) ControlSession {
		return ControlSession{HookSession: HookSession{ID: id}, State: state}
	}
	asks, permits, works, tests := session("asks", HookStateNeedsInput), session("permits", HookStateNeedsInput), session("works", HookStateRunning), session("tests", HookStateRunning)
	asks.NeedsInputSince, permits.NeedsInputSince = in(-time.Hour), in(-time.Hour)
	permits.Requests = []ControlNeed{{SessionNeed: SessionNeed{Kind: "permission", Since: now}, RequestID: "r"}}
	works.Progress = &SessionProgress{Needs: []SessionNeed{{Kind: NeedDecision, Since: now}}}
	tests.Progress = &SessionProgress{Tests: &SessionTestResults{Failed: 2}}
	hosts := []ControlHost{
		{ServerID: "a", Online: true, Sessions: []ControlSession{asks, permits, works, tests, session("fails", HookStateFailed), session("stopped", HookStateWaitingInput), session("quiet", HookStateRunning), session("done", HookStateDone)}},
		{ServerID: "b", Online: true, Sessions: []ControlSession{session("asks", HookStateRunning)}},
		{ServerID: "gone", Sessions: []ControlSession{asks}},
	}
	tasks := []ControlTask{
		{Key: "late", ServerID: "a", SessionID: "asks", State: HookStateNeedsInput, Overdue: true, ETA: in(-time.Minute)},
		{Key: "pending", Pending: true},
		{Key: "soon", State: HookStateRunning, ETA: in(time.Hour)},
		{Key: "later", State: HookStateRunning, ETA: in(61 * time.Minute)},
		{Key: "away", State: HookStateFailed, HostOffline: true},
	}
	ledger := []TaskRecord{
		{ID: "r1", ServerID: "b", SessionID: "asks", Status: TaskRunning, PullRequests: []TaskPullRequest{{Checks: "failed", State: "open"}}},
		{ID: "r2", ServerID: "a", SessionID: "quiet", Status: TaskRunning, PullRequests: []TaskPullRequest{{Checks: "failed", State: "merged"}}},
		{ID: "r3", ServerID: "a", Status: TaskFailed},
		{ID: "r4", ServerID: "a", Status: TaskArchived, PullRequests: []TaskPullRequest{{Checks: "failed"}}},
		{ID: "r5", ServerID: "gone", Status: TaskFailed, HostOffline: true},
	}
	got := NewControlInbox(hosts, tasks, ledger, now)
	var items []string
	for _, i := range got.Items {
		items = append(items, strings.Join([]string{i.ServerID, i.SessionID, i.TaskKey, i.RecordID, strings.Join(i.Reasons, "+")}, "/"))
	}
	want := []string{
		"a/asks///wait+overdue", "a/permits///approval", "a/works///wait", "a/tests///checks", "a/fails///failure", "a/stopped///wait",
		"//pending//wait", "//soon//due", "b/asks///checks", "a///r3/failure",
	}
	if !slices.Equal(items, want) {
		t.Errorf("items\n%s\nwant\n%s", strings.Join(items, "\n"), strings.Join(want, "\n"))
	}
	if got.Total != 10 || got.NeedsInput != 3 || got.Reasons[InboxWait] != 4 || got.Reasons[InboxChecks] != 2 || got.Reasons[InboxFailure] != 2 {
		t.Errorf("counts %+v", got)
	}
}

func TestDigestSummaryHasBothCounts(t *testing.T) {
	d := &ControlDigest{NeedsInput: make([]ControlNeedsInput, 27), Inbox: &ControlInbox{Total: 35, NeedsInput: 25}}
	got := (&HookEvent{Type: HookControlDigest, Digest: d}).Describe()
	if !strings.Contains(got, "27 wait for an answer") || !strings.Contains(got, "The inbox of the control page has 35: 25 of those that wait for an answer and 10 for other reasons.") {
		t.Errorf("summary = %q", got)
	}
}
