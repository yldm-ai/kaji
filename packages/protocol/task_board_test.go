package protocol

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func boardTask(status string, at time.Time) TaskRecord {
	r := TaskRecord{ID: "tk-1", SessionID: "se-1"}
	r.SetStatus(status, "test", "", at)
	r.PutOnBoard(at)
	return r
}

func TestTaskCardFollowsTheStatus(t *testing.T) {
	now := time.Unix(1000, 0)
	r := TaskRecord{ID: "tk-1", SessionID: "se-1"}
	r.SetStatus(TaskPlanned, TaskEventCreated, "", now)
	r.PutOnBoard(now)
	for _, step := range []struct{ status, column string }{
		{TaskPlanned, TaskColumnBacklog},
		{TaskQueued, TaskColumnToDo},
		{TaskRunning, TaskColumnDoing},
		{TaskNeedsInput, TaskColumnDoing},
		{TaskFailed, TaskColumnReview},
		{TaskRunning, TaskColumnDoing},
		{TaskDone, TaskColumnReview},
		{TaskRunning, TaskColumnDoing},
		{TaskDone, TaskColumnReview},
		{TaskArchived, TaskColumnReview},
		{TaskRunning, TaskColumnDoing},
		{TaskArchived, TaskColumnReview},
	} {
		r.SetStatus(step.status, "test", "", now)
		if r.Card.Column != step.column {
			t.Fatalf("%s is in %s, want %s", step.status, r.Card.Column, step.column)
		}
	}
}

// Doing holds only what a session works on or waits with. What is to be done stays in To Do.
func TestEndedTasksAreNotInDoing(t *testing.T) {
	now := time.Unix(1000, 0)
	unplaced := TaskRecord{ID: "tk-1"}
	unplaced.SetStatus(TaskQueued, "test", "", now)
	unplaced.PutOnBoard(now)
	unplaced.SetStatus(TaskFailed, "test", "", now)
	if unplaced.Card.Column != TaskColumnToDo || unplaced.Attention() != TaskAttentionFailed {
		t.Errorf("failed without a session: %s, %q", unplaced.Card.Column, unplaced.Attention())
	}
	rejected := boardTask(TaskDone, now)
	rejected.Acceptance = &TaskAcceptance{Status: TaskRejected, By: "QA", At: now}
	rejected.FollowAcceptance(now)
	rejected.SetStatus(TaskArchived, "test", "", now)
	if rejected.Card.Column != TaskColumnToDo {
		t.Errorf("rejected and archived is in %s", rejected.Card.Column)
	}
	rejected.PullRequests = []TaskPullRequest{{State: "merged"}}
	if rejected.FollowMerge(now); rejected.Card.Column != TaskColumnToDo {
		t.Errorf("rejected after its merge is in %s", rejected.Card.Column)
	}

	// As the version before left it, and as somebody can put it there.
	old := boardTask(TaskRunning, now)
	old.SetStatus(TaskFailed, "test", "", now.Add(time.Second))
	old.moveCard(TaskColumnDoing, now)
	if !old.LeaveDoing(now) || old.Card.Column != TaskColumnReview || old.LeaveDoing(now) {
		t.Errorf("left in Doing by an older version: %+v", old.Card)
	}
	old.moveCard(TaskColumnDoing, now.Add(time.Minute))
	if old.LeaveDoing(now) {
		t.Error("a task that somebody moved to Doing was moved back")
	}
	if running := boardTask(TaskRunning, now); running.LeaveDoing(now) {
		t.Error("a running task left Doing")
	}
}

// A merge or a rollout is no acceptance: only evidence makes a task done.
func TestTaskIsDoneOnlyWithEvidence(t *testing.T) {
	at := time.Unix(1000, 0)
	next := func() time.Time { at = at.Add(time.Second); return at }
	r := boardTask(TaskDone, at)
	r.PullRequests = []TaskPullRequest{{URL: "https://example.com/pull/1", State: "merged", Rollout: &TaskRollout{Version: "1.0"}}}
	r.FollowMerge(next())
	if r.Card.Column != TaskColumnReview {
		t.Fatalf("merged and rolled out is in %s", r.Card.Column)
	}
	done := TaskUpdateRequest{ID: "tk-1", Column: TaskColumnDone, By: "QA"}
	before := r.Card
	if err := r.Apply(done, next()); !errors.Is(err, ErrTaskEvidence) {
		t.Fatalf("done without evidence: %v", err)
	}
	if before.Column != TaskColumnReview || before.EditedAt != nil {
		t.Errorf("the card was changed in place: %+v", before)
	}
	// An acceptance that says nothing of what was seen leaves it in review.
	r.Acceptance = &TaskAcceptance{Status: TaskAccepted, By: "QA", At: next()}
	r.FollowAcceptance(at)
	if r.Card.Column != TaskColumnReview {
		t.Errorf("accepted without evidence is in %s", r.Card.Column)
	}
	done.Evidence = []TaskEvidence{{Text: "The page loads"}}
	if err := r.Apply(done, next()); err != nil || r.Card.Column != TaskColumnDone {
		t.Fatalf("done with evidence: %s, %v", r.Card.Column, err)
	}
	r.SetStatus(TaskNeedsInput, "test", "", next())
	if r.Card.Column != TaskColumnDone || r.Attention() != TaskAttentionNeedsInput {
		t.Errorf("a done task moved to %s: %s", r.Card.Column, r.Attention())
	}

	// What was seen before a rejection proves nothing afterwards.
	r.Acceptance = &TaskAcceptance{Status: TaskRejected, By: "QA", At: next()}
	r.FollowAcceptance(at)
	if r.Card.Column != TaskColumnToDo {
		t.Errorf("rejected is in %s", r.Card.Column)
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnDone}, next()); !errors.Is(err, ErrTaskEvidence) {
		t.Errorf("done with the evidence of before: %v", err)
	}
	for range 2 {
		r.SetAcceptance(TaskAcceptance{Status: TaskAccepted, By: "QA", At: next()})
		r.FollowAcceptance(at)
		if r.Card.Column != TaskColumnToDo || r.HasEvidence() {
			t.Errorf("accepted with the evidence of before is in %s", r.Card.Column)
		}
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnDone, Evidence: []TaskEvidence{{URL: "https://example.com/shot.png"}}}, next()); err != nil || r.Acceptance.Status != TaskAccepted {
		t.Errorf("accepted again: %+v, %v", r.Acceptance, err)
	}
	if valid := r.ValidEvidence(); len(valid) != 1 || valid[0].URL == "" {
		t.Errorf("after the rejection count %+v", valid)
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnToDo}, next()); err != nil || r.Acceptance != nil {
		t.Errorf("taken out of Done: %+v, %v", r.Acceptance, err)
	}
	if valid := r.ValidEvidence(); len(valid) != 1 || valid[0].URL == "" {
		t.Errorf("taken out of Done count %+v", valid)
	}
	r.SetAcceptance(TaskAcceptance{Status: TaskAccepted, By: "QA", At: next()})
	if valid := r.ValidEvidence(); len(valid) != 1 || valid[0].URL == "" {
		t.Errorf("accepted once more count %+v", valid)
	}
}

func TestTaskAttention(t *testing.T) {
	now := time.Unix(1000, 0)
	failed := boardTask(TaskFailed, now)
	failed.Failure = "no host had room"
	asks := boardTask(TaskNeedsInput, now)
	asks.Needs = []TaskNeed{{Text: "Which color?"}}
	blocked := boardTask(TaskRunning, now)
	blocked.Blocked = "no access"
	for want, r := range map[string]TaskRecord{"failed no host had room": failed, "needs-input Which color?": asks, "blocked no access": blocked, "": boardTask(TaskRunning, now)} {
		if got := strings.TrimSpace(r.Attention() + " " + r.AttentionText()); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if err := blocked.Apply(TaskUpdateRequest{ID: "tk-1", Blocked: new("waits for the key")}, now); err != nil || blocked.AttentionText() != "waits for the key" {
		t.Errorf("%q, %v", blocked.AttentionText(), err)
	}
}

func TestTaskOnBoard(t *testing.T) {
	now := time.Unix(1000, 0)
	chat := boardTask(TaskDone, now)
	chat.SetStatus(TaskArchived, "test", "", now)
	if chat.OnBoard() {
		t.Error("a conversation that was put away is on the board")
	}
	merged := chat
	merged.PullRequests = []TaskPullRequest{{State: "merged"}}
	if !merged.OnBoard() {
		t.Error("archived work with a pull request was never accepted, and is not on the board")
	}
	off := boardTask(TaskRunning, now)
	if err := off.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnNone}, now); err != nil || off.OnBoard() {
		t.Errorf("taken off: %v", err)
	}
	b := NewTaskBoard([]TaskRecord{chat, merged, off, boardTask(TaskFailed, now)})
	if len(b.Columns) != len(TaskColumns) || b.Column(TaskColumnReview).Total != 2 || b.Column(TaskColumnDoing).Total != 0 || b.Attention[TaskAttentionFailed] != 1 {
		t.Errorf("board %+v", b)
	}
	s := NewTaskBoardSummary([]TaskRecord{merged, boardTask(TaskFailed, now)})
	if got := s.describe(); got != ` Task board: In Review 2. "tk-1" is failed in In Review.` {
		t.Errorf("summary %q", got)
	}
}

// What was given out as work stays on the board after its session is put away while it failed, was stopped or was rejected. A conversation does not.
func TestUnfinishedWorkStaysOnTheBoard(t *testing.T) {
	now := time.Unix(1000, 0)
	put := func(kind, status string, set func(*TaskRecord)) TaskRecord {
		r := boardTask(status, now)
		r.DispatchedBy.Kind = kind
		if set != nil {
			set(&r)
		}
		r.SetStatus(TaskArchived, "test", "", now)
		return r
	}
	blocked := func(r *TaskRecord) { r.Blocked = "no access" }
	merged := func(r *TaskRecord) { r.PullRequests = []TaskPullRequest{{State: "merged"}} }
	for name, c := range map[string]struct {
		r    TaskRecord
		want bool
	}{
		"failed":                     {put("cli", TaskFailed, nil), true},
		"failed for another session": {put(TaskBySession, TaskFailed, nil), true},
		"failed before it had a session": {put("cli", TaskFailed, func(r *TaskRecord) {
			r.SessionID = ""
		}), true},
		"stopped":               {put(TaskByBoard, TaskNeedsInput, blocked), true},
		"ended well":            {put("cli", TaskDone, nil), false},
		"failed, but merged":    {put("cli", TaskFailed, func(r *TaskRecord) { merged(r); r.SessionID = "" }), false},
		"a failed conversation": {put("user", TaskFailed, nil), false},
		"a stopped one":         {put("", TaskNeedsInput, blocked), false},
		"a failed run":          {put("schedule", TaskFailed, nil), false},
		"a failed canary":       {put(TaskByCanary, TaskFailed, nil), false},
		"rejected": {put("user", TaskDone, func(r *TaskRecord) {
			r.SetAcceptance(TaskAcceptance{Status: TaskRejected, By: "QA", At: now})
			r.FollowAcceptance(now)
		}), true},
	} {
		if c.r.OnBoard() != c.want {
			t.Errorf("%s: on the board is %t", name, !c.want)
		}
	}
	failed := put("cli", TaskFailed, nil)
	if err := failed.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnNone}, now); err != nil || failed.OnBoard() {
		t.Errorf("taken off: %v", err)
	}
}

// A merge says that a task can be checked once nothing works on it any more, and does not undo what somebody decided after that.
func TestAMergeMovesOnlyWhatEnded(t *testing.T) {
	at := time.Unix(1000, 0)
	next := func() time.Time { at = at.Add(time.Second); return at }
	merged := []TaskPullRequest{{URL: "https://example.com/pull/1", State: "merged"}}
	for _, status := range []string{TaskQueued, TaskRunning, TaskNeedsInput} {
		r := boardTask(status, next())
		column := r.Card.Column
		r.PullRequests = merged
		if r.FollowMerge(next()); r.Card.Column != column {
			t.Errorf("%s went from %s to %s", status, column, r.Card.Column)
		}
		if r.FollowBoard(next()); r.Card.Column != column {
			t.Errorf("%s follows the board to %s", status, r.Card.Column)
		}
	}
	r := boardTask(TaskRunning, next())
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Title: new("While it runs")}, next()); err != nil {
		t.Fatal(err)
	}
	r.PullRequests = merged
	r.SetStatus(TaskDone, "test", "", next())
	if r.FollowMerge(next()); r.Card.Column != TaskColumnReview {
		t.Fatalf("ended and merged is in %s", r.Card.Column)
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnToDo}, next()); err != nil {
		t.Fatal(err)
	}
	if r.FollowMerge(next()); r.Card.Column != TaskColumnToDo {
		t.Errorf("put back into To Do, it went to %s", r.Card.Column)
	}
	planned := TaskRecord{ID: "tk-2"}
	planned.SetStatus(TaskPlanned, "test", "", next())
	planned.PutOnBoard(next())
	planned.PullRequests = merged
	if planned.FollowMerge(next()); planned.Card.Column != TaskColumnReview {
		t.Errorf("merged without a session is in %s", planned.Card.Column)
	}
}

// Nobody can answer a session that ended, so what it left open is said and not counted.
func TestWhatASessionLeftOpenIsNotCounted(t *testing.T) {
	now := time.Unix(1000, 0)
	r := boardTask(TaskNeedsInput, now)
	r.DispatchedBy.Kind, r.Blocked = "cli", "waits for write access"
	if r.Attention() != TaskAttentionBlocked || r.LeftOpen() != "" {
		t.Errorf("while it can be answered: %q, %q", r.Attention(), r.LeftOpen())
	}
	r.SetStatus(TaskArchived, "test", "", now)
	b := NewTaskBoard([]TaskRecord{r})
	if b.Column(TaskColumnReview).Total != 1 || len(b.Attention) != 0 || r.LeftOpen() != "waits for write access" {
		t.Errorf("after it ended: %+v, left open %q", b, r.LeftOpen())
	}
	// What a person wrote is still true.
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Blocked: new("ask Alex")}, now); err != nil || r.Attention() != TaskAttentionBlocked {
		t.Errorf("blocked by hand: %q, %v", r.Attention(), err)
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Blocked: new("")}, now); err != nil || r.Attention() != "" || r.LeftOpen() != "" {
		t.Errorf("settled: %q, %q, %v", r.Attention(), r.LeftOpen(), err)
	}
}

// An accepted task whose session goes on and then fails or asks needs somebody again. It stays in Done.
func TestAnAcceptedTaskThatGoesOnNeedsSomebodyAgain(t *testing.T) {
	at := time.Unix(1000, 0)
	next := func() time.Time { at = at.Add(time.Second); return at }
	accept := func(r *TaskRecord) {
		t.Helper()
		if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnDone, Evidence: []TaskEvidence{{Text: "It works"}}}, next()); err != nil {
			t.Fatal(err)
		}
	}
	for status, want := range map[string]string{TaskFailed: TaskAttentionFailed, TaskNeedsInput: TaskAttentionNeedsInput, TaskDone: ""} {
		before := boardTask(TaskRunning, next())
		before.SetStatus(status, "test", "", next())
		if accept(&before); before.Attention() != "" {
			t.Errorf("accepted while it was %s: %q", status, before.Attention())
		}
		before.SetStatus(TaskArchived, "test", "", next())
		if before.Attention() != "" {
			t.Errorf("accepted while it was %s, then archived: %q", status, before.Attention())
		}
		r := boardTask(TaskDone, next())
		accept(&r)
		r.SetStatus(TaskRunning, "test", "", next())
		if r.Attention() != "" {
			t.Errorf("while it goes on: %q", r.Attention())
		}
		r.SetStatus(status, "test", "", next())
		if r.Attention() != want || r.Card.Column != TaskColumnDone {
			t.Errorf("then %s: %q in %s, want %q", status, r.Attention(), r.Card.Column, want)
		}
		r.SetStatus(TaskRunning, "test", "", next())
		if r.Attention() != "" {
			t.Errorf("once it goes on again: %q", r.Attention())
		}
	}
}

// Work that was put away before it had a session can be planned again.
func TestAnArchivedTaskIsPlannedAgain(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, column := range []string{TaskColumnToDo, TaskColumnBacklog} {
		r := TaskRecord{ID: "tk-1", DispatchedBy: TaskDispatcher{Kind: "cli"}, Failure: "no host had room"}
		r.SetStatus(TaskQueued, "test", "", now)
		r.PutOnBoard(now)
		r.SetStatus(TaskFailed, "test", "", now)
		r.SetStatus(TaskArchived, "test", "", now)
		if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: column, By: "me"}, now); err != nil {
			t.Fatal(err)
		}
		if r.Status != TaskPlanned || r.Card.Column != column || !r.OnBoard() || r.Attention() != "" || r.FinishedAt != nil {
			t.Errorf("moved to %s: %+v %+v", column, r, r.Card)
		}
	}
	r := boardTask(TaskDone, now)
	r.SetStatus(TaskArchived, "test", "", now)
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnToDo}, now); err != nil || r.Status != TaskArchived || !r.OnBoard() {
		t.Errorf("one with a session is %s, %v", r.Status, err)
	}
}

func TestTaskRequestsAreChecked(t *testing.T) {
	for want, r := range map[string]TaskCreateRequest{
		"needs a title":     {Title: "  "},
		"starts in":         {Title: "x", Column: "done"},
		"unknown column":    {Title: "x", Column: "later"},
		"not a web address": {Title: "x", Issues: []string{"javascript:alert(1)"}},
	} {
		if err := r.Normalize(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	r := TaskCreateRequest{Title: " Fix\nit ", Column: "To Do", Issues: []string{"https://a.b/issues/7", "https://a.b/issues/7"}}
	if err := r.Normalize(); err != nil || r.Title != "Fix it" || r.Column != TaskColumnToDo || len(r.Issues) != 1 || TaskLinkNumber(r.Issues[0]) != 7 {
		t.Errorf("%+v, %v", r, err)
	}
	u := TaskUpdateRequest{ID: "tk-1", Evidence: []TaskEvidence{{Text: "  "}}}
	if err := u.Normalize(); !errors.Is(err, ErrTaskEvidence) {
		t.Errorf("empty evidence: %v", err)
	}
}

func TestTaskBoardFieldsAndAtomicApply(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	if p, err := ParseTaskPriority("P0"); err != nil || p != TaskPriorityUrgent {
		t.Fatalf("ParseTaskPriority(P0) = %q, %v", p, err)
	}
	if p, err := ParseTaskPriority("none"); err != nil || p != "" {
		t.Fatalf("ParseTaskPriority(none) = %q, %v", p, err)
	}
	if _, err := ParseTaskPriority("blocker"); err == nil {
		t.Fatal("expected invalid priority error")
	}
	labels, err := NormalizeTaskLabels([]string{" Bug ", "bug", "Frontend", ""})
	if err != nil || len(labels) != 2 || labels[0] != "Bug" || labels[1] != "Frontend" {
		t.Fatalf("NormalizeTaskLabels = %v, %v", labels, err)
	}
	due, err := ParseTaskDueAt("2027-01-10", now, time.UTC)
	if err != nil || due == nil || due.Hour() != 23 || due.Minute() != 59 {
		t.Fatalf("ParseTaskDueAt(date) = %v, %v", due, err)
	}
	rel, err := ParseTaskDueAt("2h", now, time.UTC)
	if err != nil || rel == nil || !rel.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("ParseTaskDueAt(2h) = %v, %v", rel, err)
	}
	if _, err := ParseTaskDueAt("yesterday", now, time.UTC); err == nil {
		t.Fatal("expected invalid due time error")
	}

	past := now.Add(-time.Hour)
	r := TaskRecord{ID: "tk-meta", Title: "Original", Status: TaskPlanned}
	r.PutOnBoard(now)
	req := TaskUpdateRequest{
		ID:            "tk-meta",
		Priority:      new("p1"),
		Labels:        &[]string{"ops", "OPS", "release"},
		Assignee:      new("Alice"),
		DueAt:         &past,
		FailureReason: new("build broke on arm64"),
	}
	if err := req.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(req, now); err != nil {
		t.Fatal(err)
	}
	if r.Card.Priority != TaskPriorityHigh || r.Card.Assignee != "Alice" || len(r.Card.Labels) != 2 || !r.IsOverdue(now) {
		t.Fatalf("applied metadata = %+v", r.Card)
	}
	if r.Attention() != TaskAttentionFailed || r.AttentionText() != "build broke on arm64" || r.FailureText() != "build broke on arm64" {
		t.Fatalf("attention = %q %q", r.Attention(), r.AttentionText())
	}

	// Failed Apply to Done without evidence must NOT mutate Title, Assignee, or EditedAt.
	prevTitle := r.Title
	prevAssignee := r.Card.Assignee
	prevEdited := *r.Card.EditedAt
	bad := TaskUpdateRequest{ID: "tk-meta", Title: new("Mutated"), Assignee: new("Bob"), Column: TaskColumnDone}
	if err := bad.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(bad, now.Add(time.Minute)); !errors.Is(err, ErrTaskEvidence) {
		t.Fatalf("expected ErrTaskEvidence, got %v", err)
	}
	if r.Title != prevTitle || r.Card.Assignee != prevAssignee || !r.Card.EditedAt.Equal(prevEdited) {
		t.Fatalf("failed Apply mutated record: title=%q assignee=%q edited=%v", r.Title, r.Card.Assignee, r.Card.EditedAt)
	}

	// Board filtering and overdue counting.
	b := NewTaskBoardAt([]TaskRecord{r}, now, nil)
	if b.Overdue != 1 {
		t.Fatalf("board overdue = %d, want 1", b.Overdue)
	}
	filter := TaskBoardRequest{Priorities: []string{"high"}, Labels: []string{"RELEASE"}, Assignee: "alice", Overdue: true}
	if err := filter.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !filter.MatchesCard(&r, now) {
		t.Fatal("expected filter to match task")
	}
	filter.Assignee = "bob"
	if filter.MatchesCard(&r, now) {
		t.Fatal("expected wrong assignee filter not to match")
	}

	// Summary includes overdue count.
	sum := NewTaskBoardSummaryAt([]TaskRecord{r}, now)
	if sum.Overdue != 1 || !strings.Contains(sum.describe(), "1 overdue.") {
		t.Fatalf("summary = %+v, describe = %q", sum, sum.describe())
	}

	// Clearing due date and failure reason.
	clearReq := TaskUpdateRequest{ID: "tk-meta", ClearDueAt: true, FailureReason: new(""), Priority: new("none")}
	if err := clearReq.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(clearReq, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if r.Card.DueAt != nil || r.IsOverdue(now) || r.Card.FailureReason != "" || r.Card.Priority != "" || r.Attention() != "" {
		t.Fatalf("cleared card = %+v, attention=%q", r.Card, r.Attention())
	}

	// MergeTaskEvidence deduplicates and preserves both lists.
	e1 := TaskEvidence{Text: "check 1", By: "A", At: now}
	e2 := TaskEvidence{Text: "check 2", By: "B", At: now.Add(time.Second)}
	merged := MergeTaskEvidence([]TaskEvidence{e1}, []TaskEvidence{e1, e2})
	if len(merged) != 2 || merged[0].Text != "check 1" || merged[1].Text != "check 2" {
		t.Fatalf("MergeTaskEvidence = %+v", merged)
	}
}

// TestTaskBoardFinds has the board narrowed by what a person knows a task by: words, a number, a repository, and why it needs somebody.
func TestTaskBoardFinds(t *testing.T) {
	now := time.Now()
	login := TaskRecord{
		ID: "tk-login", Title: "Fix the login redirect", Prompt: "It loops on Safari", Status: TaskFailed, SessionID: "se-1", Failure: "no key",
		PullRequests: []TaskPullRequest{{URL: "https://github.com/acme/app/pull/12"}}, // linked by hand, so without a number
		Card:         &TaskCard{Column: TaskColumnReview},
	}
	docs := TaskRecord{
		ID: "tk-docs", Title: "Write the guide", Status: TaskPlanned,
		Card: &TaskCard{Column: TaskColumnBacklog, Body: "Cover Safari too", Issues: []string{"https://gitlab.com/acme/web/docs/-/issues/7"}},
	}
	for name, tc := range map[string]struct {
		req         TaskBoardRequest
		login, docs bool
	}{
		"title":            {TaskBoardRequest{Search: "LOGIN"}, true, false},
		"prompt and body":  {TaskBoardRequest{Search: "safari"}, true, true},
		"every word":       {TaskBoardRequest{Search: "safari guide"}, false, true},
		"pull request":     {TaskBoardRequest{Search: "#12"}, true, false},
		"issue":            {TaskBoardRequest{Search: "#7"}, false, true},
		"id":               {TaskBoardRequest{Search: " tk-docs "}, false, true},
		"repository":       {TaskBoardRequest{Repos: []string{"Acme/App"}}, true, false},
		"nested groups":    {TaskBoardRequest{Repos: []string{"acme/web/docs"}}, false, true},
		"failed":           {TaskBoardRequest{Attention: []string{"Failed"}}, true, false},
		"blocked or asked": {TaskBoardRequest{Attention: []string{"blocked", "needs_input"}}, false, false},
	} {
		if err := tc.req.Normalize(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !tc.req.Filters() {
			t.Errorf("%s does not count as a filter", name)
		}
		if a, b := tc.req.MatchesCard(&login, now), tc.req.MatchesCard(&docs, now); a != tc.login || b != tc.docs {
			t.Errorf("%s: login %v, docs %v", name, a, b)
		}
	}
	for _, bad := range []TaskBoardRequest{{Attention: []string{"tired"}}, {Limits: map[string]int{"later": 1}}, {Limits: map[string]int{TaskColumnDone: -1}}} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	for link, want := range map[string]string{
		"https://github.com/acme/app/pull/12": "acme/app", "https://gitlab.com/a/b/c/-/merge_requests/3": "a/b/c", "https://git.test/acme/app/pulls/4": "acme/app", "https://example.com/report": "", "https://github.com/acme/app": "",
	} {
		if got := TaskLinkRepo(link); got != want {
			t.Errorf("the repository of %s is %q", link, got)
		}
	}
}

// TestTaskBoardLimits has a column give more tasks than usual, while the others stay as they are.
func TestTaskBoardLimits(t *testing.T) {
	var records []TaskRecord
	for i := range MaxTaskColumn + 50 {
		records = append(records, TaskRecord{ID: fmt.Sprintf("d%03d", i), Status: TaskDone, SessionID: "se", Card: &TaskCard{Column: TaskColumnDone}}, TaskRecord{ID: fmt.Sprintf("r%03d", i), Status: TaskDone, SessionID: "se", Card: &TaskCard{Column: TaskColumnReview}})
	}
	b := NewTaskBoardAt(records, time.Now(), map[string]int{TaskColumnDone: 2 * MaxTaskColumn})
	if done, review := b.Column(TaskColumnDone), b.Column(TaskColumnReview); len(done.Tasks) != MaxTaskColumn+50 || len(review.Tasks) != MaxTaskColumn || review.Total != MaxTaskColumn+50 {
		t.Errorf("done %d of %d, in review %d of %d", len(done.Tasks), done.Total, len(review.Tasks), review.Total)
	}
}

// TestTaskEditsAreNoted has one event name what changed, and none when nothing did.
func TestTaskEditsAreNoted(t *testing.T) {
	at := time.Now()
	r := TaskRecord{ID: "tk-1", Status: TaskPlanned}
	r.PutOnBoard(at)
	for range 2 {
		if err := r.Apply(TaskUpdateRequest{ID: r.ID, Title: new("Fix the login"), Labels: &[]string{"web"}, By: "Evan"}, at); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.History) != 1 || r.History[0].Type != TaskEventEdited || r.History[0].Detail != "title, labels by Evan" {
		t.Errorf("the history is %+v", r.History)
	}
}

func TestTaskStartPrompt(t *testing.T) {
	for name, tc := range map[string]struct {
		task TaskRecord
		want string
	}{
		"only a title":      {TaskRecord{Title: "Fix the login"}, "Fix the login"},
		"from a session":    {TaskRecord{Title: "Login", Prompt: "The login loops", Card: &TaskCard{}}, "The login loops"},
		"written by hand":   {TaskRecord{Title: "Fix the login", Prompt: "It", Card: &TaskCard{Title: "Fix the login", Body: "It loops"}}, "Fix the login\n\nIt loops"},
		"title in the text": {TaskRecord{Card: &TaskCard{Title: "Fix the login", Body: "Fix the login, it loops"}}, "Fix the login, it loops"},
		"rejected": {TaskRecord{Card: &TaskCard{Title: "Fix it", Issues: []string{"https://x.test/a/b/issues/1"}}, PullRequests: []TaskPullRequest{{URL: "https://x.test/a/b/pull/2", State: "merged"}}, Acceptance: &TaskAcceptance{Status: TaskRejected, Note: "still loops"}},
			"Fix it\n\nIssue: https://x.test/a/b/issues/1\nPull request: https://x.test/a/b/pull/2 (merged)\n\nThe work so far was rejected: still loops"},
	} {
		if got := tc.task.StartPrompt(); got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
