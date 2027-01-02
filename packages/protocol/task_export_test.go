package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Programs outside Kaji read this format. A change of what is here breaks them and needs a new TaskExportSchema; a new field does not.
const taskExportV1 = `{
  "schema": "kaji.tasks/v1",
  "source": "srv-1",
  "exported_at": "2026-12-30T10:00:00Z",
  "revision": "REVISION",
  "tasks": [
    {
      "id": "tk-plan",
      "key": "",
      "title": "Plan it",
      "state": "Backlog",
      "status": "planned",
      "priority": "",
      "labels": [],
      "assignee": "",
      "due_at": null,
      "attention": "",
      "attention_reason": "",
      "question": "",
      "failure_reason": "",
      "session": "",
      "host": "studio",
      "host_offline": false,
      "provider": "",
      "pull_requests": [],
      "issues": [],
      "acceptance": null,
      "evidence": [],
      "created_at": "2026-12-30T08:00:00Z",
      "updated_at": "2026-12-30T08:00:00Z"
    },
    {
      "id": "tk-login",
      "key": "LOGIN",
      "title": "Fix the login",
      "state": "Doing",
      "status": "needs-input",
      "priority": "high",
      "labels": [
        "auth",
        "safari"
      ],
      "assignee": "Evan",
      "due_at": "2026-12-31T18:00:00Z",
      "attention": "needs-input",
      "attention_reason": "Which browser?",
      "question": "Which browser?",
      "failure_reason": "",
      "session": "se-1",
      "host": "air",
      "host_offline": true,
      "provider": "claude",
      "pull_requests": [
        {
          "url": "https://github.com/acme/app/pull/8",
          "number": 8,
          "state": "open"
        }
      ],
      "issues": [
        {
          "url": "https://github.com/acme/app/issues/7",
          "number": 7
        }
      ],
      "acceptance": {
        "status": "rejected",
        "by": "Evan",
        "note": "Still loops",
        "at": "2026-12-30T09:00:00Z"
      },
      "evidence": [
        {
          "text": "Signed in",
          "url": "https://example.com/new.png",
          "by": "QA",
          "at": "2026-12-30T09:30:00Z"
        }
      ],
      "created_at": "2026-12-30T08:00:00Z",
      "updated_at": "2026-12-30T09:40:00Z"
    }
  ]
}`

func TestTaskExportFormat(t *testing.T) {
	at := func(clock string) time.Time {
		v, err := time.Parse(time.RFC3339, "2026-12-30T"+clock+":00Z")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	edited := at("09:40")
	due := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	records := []TaskRecord{
		{
			ID: "tk-login", Key: "LOGIN", Title: "Fix the login", ServerID: "srv-2", HostName: "air", HostOffline: true, Provider: "claude", SessionID: "se-1", Status: TaskNeedsInput,
			Needs: []TaskNeed{{Kind: "question", Text: "Which browser?"}}, PullRequests: []TaskPullRequest{{URL: "https://github.com/acme/app/pull/8", Number: 8, State: "open"}},
			Acceptance: &TaskAcceptance{Status: TaskRejected, By: "Evan", Note: "Still loops", At: at("09:00")}, CreatedAt: at("08:00"), UpdatedAt: at("09:10"),
			Card: &TaskCard{Column: TaskColumnDoing, Priority: TaskPriorityHigh, Labels: []string{"auth", "safari"}, Assignee: "Evan", DueAt: &due, Issues: []string{"https://github.com/acme/app/issues/7"}, MovedAt: at("09:10"), EditedAt: &edited, Evidence: []TaskEvidence{
				{Text: "Before it was rejected", By: "QA", At: at("08:30")}, {Text: "Signed in", URL: "https://example.com/new.png", By: "QA", At: at("09:30")},
			}},
		},
		{ID: "tk-plan", Title: "Plan it", ServerID: "srv-1", HostName: "here", Status: TaskPlanned, CreatedAt: at("08:00"), UpdatedAt: at("08:00"), Card: &TaskCard{Column: TaskColumnBacklog, Host: "studio", MovedAt: at("08:00")}},
		{ID: "tk-off", Status: TaskPlanned, Card: &TaskCard{Column: TaskColumnNone}},
	}
	first, err := NewTaskExport("srv-1", records, at("10:00"))
	if err != nil {
		t.Fatal(err)
	}
	later, err := NewTaskExport("srv-1", records, at("11:00"))
	if err != nil || later.Revision != first.Revision || first.Revision == "" {
		t.Errorf("the revision went from %q to %q without a change, %v", first.Revision, later.Revision, err)
	}
	records[1].Title = "Plan it well"
	if changed, _ := NewTaskExport("srv-1", records, at("11:00")); changed.Revision == first.Revision {
		t.Error("a new title kept the revision")
	}
	first.Revision = "REVISION"
	b, err := json.MarshalIndent(first, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != taskExportV1 {
		t.Errorf("the export is\n%s", b)
	}

	// A link to the pages reads what a task waits for and why it failed, masked, and none of the notes.
	records[0].Card.FailureReason = "secret stack trace"
	page, err := NewTaskExport("srv-1", records, at("10:00"))
	if err != nil {
		t.Fatal(err)
	}
	if err := page.ForPages(func(s string) string { return strings.ReplaceAll(s, "secret", "***") }); err != nil {
		t.Fatal(err)
	}
	got := page.Tasks[1]
	if got.FailureReason != "*** stack trace" || got.AttentionReason != "*** stack trace" || got.Question != "Which browser?" {
		t.Errorf("the reasons for the pages: %+v", got)
	}
	if got.Acceptance.Note != "" || got.Evidence[0].Text != "" {
		t.Errorf("the pages show private text: %+v", got)
	}
	if got.Priority != TaskPriorityHigh || got.Assignee != "Evan" || len(got.Labels) != 2 || got.DueAt == nil {
		t.Errorf("the pages lost metadata: %+v", got)
	}
}

func TestExportedQuestion(t *testing.T) {
	ask, permit := TaskNeed{Kind: "question", Text: "Which browser?"}, TaskNeed{Kind: TaskNeedPermission, Text: "make deploy"}
	for name, c := range map[string]struct {
		status           string
		needs            []TaskNeed
		reason, question string
	}{
		"a question":                    {TaskNeedsInput, []TaskNeed{ask}, ask.Text, ask.Text},
		"a question after a permission": {TaskNeedsInput, []TaskNeed{permit, ask}, permit.Text, ask.Text},
		"a permission":                  {TaskNeedsInput, []TaskNeed{permit}, permit.Text, ""},
		"nothing asked":                 {TaskNeedsInput, nil, taskWaits, ""},
		"answered":                      {TaskRunning, []TaskNeed{ask}, "", ""},
	} {
		e, err := NewTaskExport("srv-1", []TaskRecord{{ID: "tk-1", Status: c.status, Needs: c.needs, Card: &TaskCard{Column: TaskColumnDoing}}}, time.Now())
		if err != nil || len(e.Tasks) != 1 || e.Tasks[0].AttentionReason != c.reason || e.Tasks[0].Question != c.question {
			t.Errorf("%s: %+v, %v", name, e.Tasks, err)
		}
	}
}

// The board shows the top of a long column; a copy that missed the rest would take those tasks for gone.
func TestTaskExportIsWhole(t *testing.T) {
	var records []TaskRecord
	for _, column := range TaskColumns {
		for i := range MaxTaskColumn + 1 {
			records = append(records, TaskRecord{ID: fmt.Sprintf("tk-%s-%d", column, i), Status: TaskDone, Card: &TaskCard{Column: column}})
		}
	}
	e, err := NewTaskExport("srv-1", records, time.Now())
	if err != nil || len(e.Tasks) != len(records) {
		t.Fatalf("%d of %d tasks, %v", len(e.Tasks), len(records), err)
	}
	states := map[string]int{}
	for _, task := range e.Tasks {
		states[task.State]++
	}
	for _, state := range []string{TaskStateBacklog, TaskStateToDo, TaskStateDoing, TaskStateInReview, TaskStateDone} {
		if states[state] != MaxTaskColumn+1 {
			t.Errorf("%d tasks in %s", states[state], state)
		}
	}
	if empty, err := NewTaskExport("srv-1", nil, time.Now()); err != nil || empty.Tasks == nil {
		t.Errorf("an empty board exports %+v, %v", empty, err)
	}
}
