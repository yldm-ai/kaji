//go:build !js

package phone

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileTaskBoard makes a task on the phone, moves it, has Done refused until there is evidence, and opens the session of another.
func MobileTaskBoard(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Release notes", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Write the release notes"})
	if err != nil || res.Session == nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitFor("id:team-surface", 10*time.Second)
	fixture.PressMobileTab(app, "tab-control")
	app.WaitFor("id:control-tasks", 10*time.Second)
	app.Settle()
	app.Screenshot("task-board/01-activity")
	app.Press("id:control-tasks")
	app.WaitFor("id:task-new", 10*time.Second)

	app.Press("id:task-new")
	app.WaitFor("id:task-title", 5*time.Second)
	app.Type("id:task-title", "Check the phone board")
	app.ScrollIntoView("id:task-assignee")
	app.Type("id:task-assignee", "bob")
	app.ScrollIntoView("id:task-labels")
	app.Type("id:task-labels", "mobile")
	app.Post(func() { st.TaskBoard.Form.Priority.Set(protocol.TaskPriorityUrgent) })
	app.Settle()
	app.Screenshot("task-board/02-new")
	app.ScrollIntoView("id:task-save")
	app.Press("id:task-save")
	app.WaitFor("id:tasks-card >> text:Check the phone board", 10*time.Second)
	board, err := cl.TaskBoard(ctx, protocol.TaskBoardRequest{})
	if err != nil {
		t.Fatal(err)
	}
	task := board.Column(protocol.TaskColumnBacklog).Tasks[0]
	if task.Card.Priority != protocol.TaskPriorityUrgent || task.Card.Assignee != "bob" || len(task.Card.Labels) != 1 {
		t.Fatalf("phone task metadata: %+v", task.Card)
	}
	row := "id:task-row-" + task.ID
	blocked := "the simulator is away"
	if _, err := cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: task.ID, Blocked: &blocked}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:task-waits-"+task.ID, 10*time.Second)
	app.Settle()
	app.Screenshot("task-board/03-blocked")

	column := func() string {
		got, err := cl.GetTask(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Card.Column
	}
	for _, to := range []string{protocol.TaskColumnToDo, protocol.TaskColumnDoing, protocol.TaskColumnReview} {
		app.WaitFor(row, 10*time.Second)
		app.Press(row)
		app.WaitFor("id:task-column", 5*time.Second)
		app.Post(func() { st.TaskBoard.MoveCurrent(to) })
		// The page follows the task into its new column.
		app.WaitUntil(10*time.Second, func() bool { return st.TaskBoard.Column.GetUntracked() == to && !st.TaskBoard.Form.Open.GetUntracked() })
		if got := column(); got != to {
			t.Fatalf("the task is in %s, want %s", got, to)
		}
	}
	app.WaitFor(row, 10*time.Second)
	app.Press(row)
	app.WaitFor("id:task-accept", 5*time.Second)
	app.ScrollIntoView("id:task-accept")
	app.Press("id:task-accept")
	app.WaitFor("id:task-refused", 5*time.Second)
	app.Settle()
	app.Screenshot("task-board/04-needs-evidence")
	if got := column(); got != protocol.TaskColumnReview {
		t.Fatalf("without evidence the task went to %s", got)
	}
	app.Type("id:task-evidence-text", "Pressed through it on a phone")
	app.ScrollIntoView("id:task-accept")
	app.Press("id:task-accept")
	app.WaitUntil(10*time.Second, func() bool { return st.TaskBoard.Column.GetUntracked() == protocol.TaskColumnDone })
	app.WaitFor(row, 10*time.Second)
	app.Settle()
	app.Screenshot("task-board/05-done")

	// The session that ran before is on the board by itself, and opens from there.
	app.Press("id:task-columns-review")
	app.WaitFor("id:tasks-card", 10*time.Second)
	own, err := cl.GetTask(ctx, res.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:task-row-" + own.ID)
	app.WaitFor("id:task-open-session", 5*time.Second)
	app.Settle()
	app.Screenshot("task-board/06-session")
	app.Press("id:task-open-session")
	app.WaitFor("id:user-message >> text:Write the release notes", 10*time.Second)
}
