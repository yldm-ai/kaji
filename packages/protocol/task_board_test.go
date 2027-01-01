package protocol

import (
	"errors"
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
	r := boardTask(TaskRunning, at)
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
	if r.Card.Column != TaskColumnDone || r.Attention() != "" {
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
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnDone, Evidence: []TaskEvidence{{URL: "https://example.com/shot.png"}}}, next()); err != nil || r.Acceptance.Status != TaskAccepted {
		t.Errorf("accepted again: %+v, %v", r.Acceptance, err)
	}
	if len(r.Card.Evidence) != 1 || r.Card.Evidence[0].URL == "" {
		t.Errorf("the evidence from before the rejection counts again: %+v", r.Card.Evidence)
	}
	if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: TaskColumnToDo}, next()); err != nil || r.Acceptance != nil {
		t.Errorf("taken out of Done: %+v, %v", r.Acceptance, err)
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
