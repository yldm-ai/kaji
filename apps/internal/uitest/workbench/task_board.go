//go:build !js

package workbench

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskBoard makes a task on the board of Kaji Desktop, edits it, moves it through all five columns, and has Done refused until there is evidence.
func TaskBoard(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app.WaitFor("id:nav-task-board", 10*time.Second)
	app.Press("id:nav-task-board")
	app.WaitFor("id:task-board-new", 10*time.Second)
	for _, c := range protocol.TaskColumns {
		app.Find("id:task-column-" + c)
	}

	app.Press("id:task-board-new")
	app.WaitFor("id:task-title", 5*time.Second)
	app.Press("id:task-save")
	app.WaitFor("id:task-editor-failed", 5*time.Second)
	app.Type("id:task-title", "Ship the task board")
	app.Type("id:task-body", "Five columns in one ledger")
	app.Type("id:task-assignee", "alice")
	app.Type("id:task-due", "2099-12-31")
	app.Type("id:task-labels", "release, core")
	app.Type("id:task-issues", "https://github.com/acme/app/issues/7")
	app.Type("id:task-pull-requests", "https://github.com/acme/app/pull/12")
	app.Post(func() { st.TaskBoard.Form.Priority.Set(protocol.TaskPriorityHigh) })
	app.Settle()
	app.Screenshot("task-board/01-new")
	app.Press("id:task-save")
	app.WaitFor("id:task-column-backlog >> text:Ship the task board", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-editor") })
	board, err := cl.TaskBoard(ctx, protocol.TaskBoardRequest{})
	if err != nil {
		t.Fatal(err)
	}
	task := board.Column(protocol.TaskColumnBacklog).Tasks[0]
	if task.Card.Body != "Five columns in one ledger" || task.Card.Priority != protocol.TaskPriorityHigh || task.Card.Assignee != "alice" || task.Card.DueAt == nil || len(task.Card.Labels) != 2 || len(task.Card.Issues) != 1 || len(task.PullRequests) != 1 {
		t.Fatalf("the host has %+v with %+v", task, task.Card)
	}
	app.WaitFor("id:task-meta-"+task.ID, 5*time.Second)
	card := "id:task-card-" + task.ID
	in := func(column string) {
		t.Helper()
		app.WaitFor("id:task-column-"+column+" >> "+card, 10*time.Second)
	}

	// What somebody else writes shows without a press.
	blocked := "waiting for the signing key"
	if _, err := cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: task.ID, Blocked: &blocked}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:task-waits-"+task.ID, 10*time.Second)
	if got := app.Find("id:task-waits-" + task.ID).Text; got != "Blocked: "+blocked {
		t.Errorf("a blocked task reads %q", got)
	}
	app.Find("id:task-board-count-blocked")
	app.Settle()
	app.Screenshot("task-board/02-blocked")
	app.Press(card)
	app.WaitFor("id:task-blocked", 5*time.Second)
	app.Clear("id:task-blocked")
	app.Press("id:task-save")
	app.WaitUntil(10*time.Second, func() bool { return !app.Exists("id:task-waits-" + task.ID) })

	move := func(column string) {
		t.Helper()
		app.Post(func() {
			if now, ok := st.TaskBoard.Task(task.ID); ok {
				st.TaskBoard.Move(now, column)
			}
		})
	}
	app.DragTo(card, "id:task-column-todo")
	in(protocol.TaskColumnToDo)
	move(protocol.TaskColumnDoing)
	in(protocol.TaskColumnDoing)
	move(protocol.TaskColumnReview)
	in(protocol.TaskColumnReview)

	// Done asks for evidence, and stays closed to a task without.
	move(protocol.TaskColumnDone)
	app.WaitFor("id:task-editor-failed", 5*time.Second)
	app.Press("id:task-accept")
	app.Settle()
	in(protocol.TaskColumnReview)
	app.Screenshot("task-board/03-needs-evidence")
	app.Type("id:task-evidence-text", "Moved a task through all columns")
	app.Press("id:task-accept")
	in(protocol.TaskColumnDone)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-editor") })
	app.Settle()
	app.Screenshot("task-board/04-done")
	got, err := cl.GetTask(ctx, task.ID)
	if err != nil || got.Acceptance == nil || got.Acceptance.Status != protocol.TaskAccepted || !got.HasEvidence() {
		t.Fatalf("the accepted task is %+v, %v", got, err)
	}

	// Reject returns the task to To Do and requires fresh evidence to re-accept.
	app.Press(card)
	app.WaitFor("id:task-reject", 5*time.Second)
	app.Type("id:task-reject-note", "Need mobile check too")
	// A session that the host does not have is refused before the task moves, with all that was typed still there.
	app.Type("id:task-session", "se-nowhere")
	app.Press("id:task-reject")
	app.WaitFor("id:task-editor-failed", 10*time.Second)
	in(protocol.TaskColumnDone)
	if note := app.Find("id:task-reject-note").Text; note != "Need mobile check too" {
		t.Errorf("the note of a refused rejection reads %q", note)
	}
	app.Clear("id:task-session")
	app.Press("id:task-reject")
	in(protocol.TaskColumnToDo)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-editor") })
	app.Press(card)
	app.WaitFor("id:task-accept", 5*time.Second)
	app.Type("id:task-evidence-text", "Checked on mobile too")
	app.Press("id:task-accept")
	in(protocol.TaskColumnDone)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-editor") })

	// A narrow window shows one column at a time.
	app.Resize(760, 900)
	app.WaitFor("id:task-board-tabs", 5*time.Second)
	app.Press("id:task-board-tab-done")
	in(protocol.TaskColumnDone)
	if app.Exists("id:task-column-todo") {
		t.Error("a narrow window shows two columns")
	}
	app.Settle()
	app.Screenshot("task-board/05-narrow")
}

// ManyTasks looks for tasks on the board of Kaji Desktop, and accepts, rejects and takes away several at once.
func ManyTasks(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	put := func(title, column, repo, blocked string) string {
		t.Helper()
		task, err := cl.CreateTask(ctx, protocol.TaskCreateRequest{Title: title, Body: "Asked for in the weekly plan", PullRequests: []string{"https://github.com/" + repo}, By: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: task.ID, Column: column, Blocked: &blocked, By: "test"}); err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	login := put("Fix the login redirect", protocol.TaskColumnReview, "acme/app/pull/12", "")
	icons := put("Draw the new icons", protocol.TaskColumnReview, "acme/app/pull/14", "")
	guide := put("Write the setup guide", protocol.TaskColumnReview, "acme/docs/pull/3", "")
	calendar := put("Sync the calendar", protocol.TaskColumnToDo, "acme/app/pull/15", "waiting for the API key")
	app.WaitFor("id:nav-task-board", 10*time.Second)
	app.Press("id:nav-task-board")
	app.WaitFor("id:task-card-"+calendar, 10*time.Second)
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("many-tasks/01-board")
	count := func(column, want string) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool { return app.Find("id:task-count-"+column).Text == want })
	}

	// What a person knows a task by finds it, and the numbers of the columns follow.
	app.Type("id:task-filter-search", "#3")
	count(protocol.TaskColumnReview, "1")
	app.Find("id:task-card-" + guide)
	app.Find("id:task-empty-" + protocol.TaskColumnToDo)
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("many-tasks/02-search")
	app.Press("id:task-filter-clear")
	app.Press("id:task-board-count-blocked")
	count(protocol.TaskColumnReview, "0")
	count(protocol.TaskColumnToDo, "1")
	app.Press("id:task-board-count-blocked")
	app.Post(func() { st.TaskBoard.FilterRepo.Set("acme/app") })
	count(protocol.TaskColumnReview, "2")

	// A press picks a card while tasks are selected, and both are accepted with one text.
	app.Press("id:task-board-select")
	app.Press("id:task-card-" + login)
	app.Press("id:task-card-" + icons)
	if app.Exists("id:task-editor") {
		t.Error("a press on a card opened it while tasks were selected")
	}
	app.Press("id:task-selection-accept")
	app.WaitFor("id:task-selection-failed", 5*time.Second)
	app.Type("id:task-selection-note", "Tried both on a phone and a laptop")
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-selection-failed") })
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("many-tasks/03-selected")
	app.Press("id:task-selection-accept")
	app.WaitFor("id:task-column-done >> id:task-card-"+login, 10*time.Second)
	app.WaitFor("id:task-column-done >> id:task-card-"+icons, 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:task-selection") })
	for _, id := range []string{login, icons} {
		if got, err := cl.GetTask(ctx, id); err != nil || got.Acceptance == nil || got.Acceptance.Status != protocol.TaskAccepted || !got.HasEvidence() {
			t.Errorf("the accepted task is %+v, %v", got, err)
		}
	}

	// A whole column is picked at once, and what leaves the board comes back with Undo.
	app.Post(st.TaskBoard.ClearFilters)
	app.Settle()
	app.Press("id:task-board-select")
	app.Press("id:task-pick-all-done")
	app.Post(func() { st.TaskBoard.MovePicked(protocol.TaskColumnNone) })
	count(protocol.TaskColumnDone, "0")
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("many-tasks/04-off-the-board")
	app.Post(func() { st.Shell.UndoLast() })
	count(protocol.TaskColumnDone, "2")
}

// StartTaskAgain reads what a session was told on its card, rejects its work, and gives the task to a new session from there.
func StartTaskAgain(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	cwd := openDemo(t, app, d)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const prompt = "Describe the setup in the README\nSay which ports the demo listens on, and how to change them"
	first, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	var task protocol.TaskRecord
	app.WaitUntil(20*time.Second, func() bool {
		task, err = cl.GetTask(ctx, first.ID)
		return err == nil && task.Status == protocol.TaskDone
	})
	app.Press("id:nav-task-board")
	card := "id:task-card-" + task.ID
	app.WaitFor("id:task-column-review >> "+card, 10*time.Second)
	app.Press(card)
	app.WaitFor("id:task-editor-prompt", 5*time.Second)
	if got := app.Find("id:task-editor-prompt").Text; got != strings.ReplaceAll(prompt, "\n", " ") {
		t.Errorf("the card says that the session was told %q", got)
	}
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("task-again/01-card")
	app.Type("id:task-reject-note", "The ports are missing")
	app.Press("id:task-reject")
	app.WaitFor("id:task-column-todo >> "+card, 10*time.Second)
	if got := app.Find("id:task-waits-" + task.ID).Text; got != "Rejected: The ports are missing" {
		t.Errorf("the rejected card says %q", got)
	}
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("task-again/02-rejected")
	app.Press(card)
	app.WaitFor("id:task-start", 5*time.Second)
	app.Press("id:task-start")
	app.WaitFor("id:home-task", 10*time.Second)
	if got := app.Find("id:home-dispatch-input").Text; !strings.HasPrefix(got, prompt) || !strings.Contains(got, "The ports are missing") {
		t.Errorf("the new conversation begins with %q", got)
	}
	app.Settle()
	app.Advance(time.Second)
	app.WaitForGone("text:Rejected 1 task", 5*time.Second) // Its offer to start the task again is done.
	app.Screenshot("task-again/03-composer")
	app.Press("id:home-dispatch >> role:button >> text:Dispatch")
	app.WaitUntil(30*time.Second, func() bool {
		got, err := cl.GetTask(ctx, task.ID)
		return err == nil && got.SessionID != "" && got.SessionID != first.ID
	})

	// What is known of its pull requests, and of a computer that is gone.
	app.Press("id:nav-task-board")
	app.WaitFor("id:task-board-new", 10*time.Second)
	app.Post(func() {
		st.TaskBoard.Show(protocol.TaskRecord{ID: "tk-gone", Title: "Fix the login redirect", Prompt: "The login page loops after a session ended. Keep the address that was asked for.", ServerID: "gone", HostName: "build-3", HostOffline: true, Provider: "demo", SessionID: "se-gone", Status: protocol.TaskArchived, Outcome: protocol.TaskDone,
			Card: &protocol.TaskCard{Column: protocol.TaskColumnReview}, PullRequests: []protocol.TaskPullRequest{
				{URL: "https://github.com/acme/app/pull/12", Number: 12, State: "merged"},
				{URL: "https://github.com/acme/app/pull/14", Number: 14, State: "open", Checks: "failed"},
				{URL: "https://github.com/acme/app/pull/15", Number: 15, Failure: protocol.ForgeFailureNotFound},
			}})
	})
	app.WaitFor("id:task-editor-host-gone", 5*time.Second)
	app.Find("id:task-pr-0 >> text:PR #12 · Merged")
	app.Find("id:task-pr-1 >> text:PR #14 · Open · Checks failed")
	if got := app.Find("id:task-editor-host-gone").Text; got != "build-3 is no longer connected" {
		t.Errorf("the computer that is gone reads %q", got)
	}
	app.Find("id:task-pr-failure-15")
	if app.Exists("id:task-open-session") {
		t.Error("a session on a computer that is gone can be opened")
	}
	app.Settle()
	app.Advance(time.Second)
	app.Settle()
	app.Advance(time.Second)
	app.Screenshot("task-again/04-gone")
}
