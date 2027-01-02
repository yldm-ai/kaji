package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestUrgentTasksComeFirst(t *testing.T) {
	task := func(id, column, priority string, order float64) TaskRecord {
		return TaskRecord{ID: id, Status: TaskPlanned, SessionID: "s", Card: &TaskCard{Column: column, Priority: priority, Order: order}}
	}
	for column, want := range map[string]string{TaskColumnToDo: "d b e a c", TaskColumnDone: "b e a c d"} {
		b := NewTaskBoard([]TaskRecord{task("a", column, "", 1), task("b", column, "from a later version", 0.5), task("c", column, TaskPriorityLow, 2), task("d", column, TaskPriorityUrgent, 3), task("e", column, TaskPriorityMedium, 0.7)})
		var got []string
		for _, r := range b.Column(column).Tasks {
			got = append(got, r.ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", column, got, want)
		}
	}
}

// An acceptance without evidence waits in review, and the evidence alone then completes it.
func TestLateEvidenceCompletesAnAcceptance(t *testing.T) {
	at := time.Unix(1000, 0)
	r := boardTask(TaskDone, at)
	proof := TaskUpdateRequest{ID: "tk-1", Evidence: []TaskEvidence{{Text: "It works"}}}
	if err := r.Apply(proof, at); err != nil || r.Card.Column != TaskColumnReview {
		t.Errorf("evidence alone moved it to %s, %v", r.Card.Column, err)
	}
	r = boardTask(TaskDone, at)
	r.Acceptance = &TaskAcceptance{Status: TaskAccepted, By: "QA", At: at}
	if err := r.Apply(proof, at); err != nil || r.Card.Column != TaskColumnDone {
		t.Errorf("accepted and proven is in %s, %v", r.Card.Column, err)
	}

	// A rejected task that is accepted again waits in To Do, unless somebody moves it.
	for _, moved := range []bool{false, true} {
		at := time.Unix(1000, 0)
		next := func() time.Time { at = at.Add(time.Second); return at }
		r := boardTask(TaskDone, at)
		for _, status := range []string{TaskRejected, TaskAccepted} {
			r.SetAcceptance(TaskAcceptance{Status: status, By: "QA", At: next()})
			r.FollowAcceptance(at)
		}
		want := TaskColumnDone
		if moved {
			want = TaskColumnBacklog
			if err := r.Apply(TaskUpdateRequest{ID: "tk-1", Column: want}, next()); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Apply(proof, next()); err != nil || r.Card.Column != want {
			t.Errorf("rejected, accepted and proven, moved %v: in %s, want %s, %v", moved, r.Card.Column, want, err)
		}
	}
}

func TestAHostThatDropsFieldsIsNoticed(t *testing.T) {
	now := time.Unix(1000, 0)
	r := boardTask(TaskRunning, now)
	due := now.Add(time.Hour)
	for name, req := range map[string]TaskUpdateRequest{
		"priority": {Priority: new(TaskPriorityUrgent)},
		"labels":   {Labels: &[]string{"ui"}},
		"assignee": {Assignee: new("Mia")},
		"due":      {DueAt: &due},
		"failure":  {FailureReason: new("the key expired")},
	} {
		if req.CheckKept(r.Card) == nil || req.CheckKept(nil) == nil {
			t.Errorf("%s: a host that dropped it is not noticed", name)
		}
		if err := r.Apply(req, now); err != nil || req.CheckKept(r.Card) != nil {
			t.Errorf("%s: %+v, %v", name, r.Card, err)
		}
	}
	clear := TaskUpdateRequest{Priority: new(""), Labels: &[]string{}, Assignee: new(""), ClearDueAt: true, FailureReason: new("")}
	if err := r.Apply(clear, now); err != nil || clear.CheckKept(r.Card) != nil {
		t.Errorf("cleared: %+v, %v", r.Card, err)
	}
}

// The daemon that gets a request passes it on to the one that has the task, and no labels or links have to arrive there as none, not as no change.
func TestAnEmptyListIsNotSentAsNoChange(t *testing.T) {
	req := TaskUpdateRequest{ID: "tk-1", Labels: &[]string{""}, Issues: &[]string{}}
	if err := req.Normalize(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got TaskUpdateRequest
	if err := json.Unmarshal(b, &got); err != nil || got.Labels == nil || got.Issues == nil || len(*got.Labels)+len(*got.Issues) != 0 {
		t.Errorf("%s arrives as labels %v and issues %v: %v", b, got.Labels, got.Issues, err)
	}
}
