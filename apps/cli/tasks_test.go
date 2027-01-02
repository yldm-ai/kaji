package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLITasks(t *testing.T) {
	remote := startLoadedCLIDaemon(t, machineAt(10))
	home := t.TempDir()
	writeTestFile(t, home, "config.yaml", "control_center:\n  enabled: true\n")
	d := startCLIDaemonWith(t, server.Options{HomeDir: home, MachineLoad: machineAt(10)})
	addr := d.Addr()
	linkHost(t, d, remote, buildServer)
	start := func(on cliDaemon, prompt string) string {
		t.Helper()
		snap, err := on.cl.CreateSession(on.ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir(), Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return snap.ID
	}
	here, there := start(d, "Say hello"), start(remote, "Say hello over there")
	list := func(args ...string) []string {
		t.Helper()
		res := cliJSON[protocol.TaskListResponse](t, addr, append([]string{"tasks", "list"}, args...)...)
		var ids []string
		for _, r := range res.Tasks {
			ids = append(ids, r.SessionID)
		}
		return ids
	}
	for deadline := time.Now().Add(30 * time.Second); len(list("--status", "done")) < 2; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("done: %v", list())
		}
	}
	// --host after the command names a host, and one that is an address the daemon to ask, as everywhere else.
	if got := list("--host", buildServer, "--since", "1h"); !slices.Equal(got, []string{there}) {
		t.Errorf("of the host: %v", got)
	}
	if out, err := runCLI(t, "tasks", "list", "--host", addr, "--host", buildServer); err != nil || !strings.Contains(out, "Say hello over there") || strings.Contains(out, "No task") {
		t.Errorf("the table is\n%s%v", out, err)
	}
	// The other daemon answers when it is named, before or after the command, and has only its own task.
	for _, args := range [][]string{{"--json", "--host", remote.Addr(), "tasks", "list"}, {"--json", "tasks", "list", "--host", remote.Addr()}} {
		var res protocol.TaskListResponse
		if out, err := runCLI(t, args...); err != nil || json.Unmarshal([]byte(out), &res) != nil || len(res.Tasks) != 1 || res.Tasks[0].SessionID != there {
			t.Errorf("%v is\n%s%v", args, out, err)
		}
	}
	if got := list("--status", "failed,needs_input"); len(got) != 0 {
		t.Errorf("failed: %v", got)
	}
	if got := list("--since", "2999-01-01"); len(got) != 0 {
		t.Errorf("of the future: %v", got)
	}
	cliFails(t, addr, "unknown task status", "tasks", "list", "--status", "idle")
	cliFails(t, addr, "no host", "tasks", "list", "--host", "nosuch")
	cliFails(t, addr, "--since", "tasks", "list", "--since", "soon")
	cliFails(t, addr, "no task", "tasks", "show", "tk-nosuch")

	// The control center says the same of tasks that nobody registered.
	for _, name := range []string{"digest", "status"} {
		out, err := runCLI(t, "--host", addr, "control", name)
		if err != nil || strings.Contains(out, "No tasks") || !strings.Contains(out, "Registered under a key (kaji control register): none. The task ledger has every task") || !strings.Contains(out, "Task ledger, 2 in all: 2 done") || !strings.Contains(out, "tk-"+strings.TrimPrefix(there, "se-")) {
			t.Errorf("control %s is\n%s%v", name, out, err)
		}
	}

	r := cliJSON[protocol.TaskRecord](t, addr, "tasks", "show", there)
	if r.HostName != buildServer || r.Status != protocol.TaskDone || r.Prompt != "Say hello over there" || len(r.History) == 0 {
		t.Fatalf("record %+v", r)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "reject", r.ID, "--by", "QA", "--note", "says bye"); got.Acceptance == nil || got.Acceptance.Status != protocol.TaskRejected {
		t.Errorf("rejected: %+v", got)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "accept", here); got.Acceptance == nil || got.Acceptance.By == "" {
		t.Errorf("accepted: %+v", got)
	}
	out, err := runCLI(t, "--host", remote.Addr(), "tasks", "show", r.ID[:len(r.ID)-1])
	if err != nil || !strings.Contains(out, "rejected by QA") || !strings.Contains(out, "says bye") || !strings.Contains(out, "session.state") {
		t.Errorf("the record is\n%s%v", out, err)
	}
}

// A task is written, started, moved and accepted from the command line, and Done takes evidence.
func TestCLITaskBoard(t *testing.T) {
	d := startLoadedCLIDaemon(t, machineAt(10))
	addr := d.Addr()
	task := cliJSON[protocol.TaskRecord](t, addr, "tasks", "create", "Say hello", "--body", "Politely", "--key", "HELLO", "--provider", "demo", "--issue", "https://github.com/yldm-ai/kaji/issues/7")
	if task.Card == nil || task.Card.Column != protocol.TaskColumnBacklog || task.Card.Body != "Politely" {
		t.Fatalf("created %+v", task)
	}
	if again := cliJSON[protocol.TaskRecord](t, addr, "tasks", "create", "Say hello", "--key", "HELLO"); again.ID != task.ID {
		t.Errorf("created again as %s", again.ID)
	}
	if note := captureStderr(t, func() {
		runCLICapture(t, addr, "tasks", "create", "Say goodbye", "--key", "HELLO", "-o", "table")
	}); !strings.Contains(note, "already on the board; nothing was changed") {
		t.Errorf("a key that is taken says %q", note)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "edit", "HELLO", "--blocked", "nobody is there", "--pr", "https://github.com/yldm-ai/kaji/pull/9"); got.Attention() != protocol.TaskAttentionBlocked || got.Card.Body != "Politely" || len(got.PullRequests) != 1 {
		t.Errorf("edited %+v", got)
	}
	if out, err := runCLI(t, "--host", addr, "tasks", "board"); err != nil || !strings.Contains(out, "Backlog (1)") || !strings.Contains(out, "In Review (0)") || !strings.Contains(out, "BLOCKED: nobody is there") || strings.Contains(out, "ASSIGNEE") || strings.Contains(out, "SESSION") {
		t.Errorf("the board is\n%s%v", out, err)
	}
	found := func(filter ...string) int {
		return cliJSON[protocol.TaskBoard](t, addr, append([]string{"tasks", "board", "--column", "backlog"}, filter...)...).Columns[0].Total
	}
	if found("--search", "politely hello") != 1 || found("--search", "#9") != 1 || found("--search", "goodbye") != 0 || found("--repo", "yldm-ai/kaji") != 1 || found("--repo", "acme/app") != 0 || found("--attention", "blocked") != 1 || found("--attention", "failed") != 0 {
		t.Error("the filters of the board do not find the task")
	}
	cliFails(t, addr, "unknown attention", "tasks", "board", "--attention", "tired")
	cliJSON[protocol.TaskRecord](t, addr, "tasks", "edit", task.ID, "--blocked", "")
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "move", task.ID, "to-do"); got.Card.Column != protocol.TaskColumnToDo {
		t.Errorf("moved to %s", got.Card.Column)
	}
	cliFails(t, addr, "unknown column", "tasks", "move", task.ID, "later")
	cliFails(t, addr, "say what to change", "tasks", "edit", task.ID)
	cliFails(t, addr, "no task", "run", "--task", "tk-nosuch", "hello")

	if out, err := runCLI(t, "--host", addr, "run", "--task", "HELLO", "--provider", "demo", "--cwd", t.TempDir(), "hello"); err != nil {
		t.Fatalf("%s%v", out, err)
	}
	review := func() protocol.TaskColumn {
		return cliJSON[protocol.TaskBoard](t, addr, "tasks", "board", "--column", "review").Columns[0]
	}
	for deadline := time.Now().Add(30 * time.Second); review().Total != 1; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("in review: %+v", review())
		}
	}
	if got := review().Tasks[0]; got.ID != task.ID || got.SessionID == "" || got.Title != "Say hello" {
		t.Errorf("in review %+v", got)
	}
	// Rejected, it goes to another session with the words and the provider of the task.
	first := review().Tasks[0].SessionID
	cliJSON[protocol.TaskRecord](t, addr, "tasks", "reject", "HELLO", "--note", "too quiet", "--by", "QA")
	if out, err := runCLI(t, "--host", addr, "tasks", "board", "--column", "todo"); err != nil || !strings.Contains(out, "REJECTED: too quiet") {
		t.Errorf("the rejected task is\n%s%v", out, err)
	}
	if note := captureStderr(t, func() {
		runCLICapture(t, addr, "run", "--task", "HELLO", "--cwd", t.TempDir(), "-o", "table")
	}); !strings.Contains(note, "From the task "+task.ID+": the prompt, provider demo") {
		t.Errorf("the task started again says %q", note)
	}
	for deadline := time.Now().Add(30 * time.Second); review().Total != 1; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("in review again: %+v", review())
		}
	}
	if got := review().Tasks[0]; got.ID != task.ID || got.SessionID == first || got.SessionID == "" {
		t.Errorf("in review again %+v", got)
	}
	cliFails(t, addr, "evidence", "tasks", "move", task.ID, "done")
	cliFails(t, addr, "not a web address", "tasks", "move", task.ID, "done", "--evidence-url", "shot.png")
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "accept", task.ID, "--evidence", "It said hello", "--by", "QA"); got.Card.Column != protocol.TaskColumnDone || got.Card.Evidence[0].By != "QA" {
		t.Errorf("accepted %+v", got.Card)
	}
	// Without --json too, as nothing but a program reads it.
	out, err := runCLI(t, "--host", addr, "tasks", "export")
	if err != nil {
		t.Fatalf("%s%v", out, err)
	}
	var export protocol.TaskExport
	if err := json.Unmarshal([]byte(out), &export); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	if export.Schema != protocol.TaskExportSchema || len(export.Tasks) != 1 || export.Tasks[0].ID != task.ID || export.Tasks[0].State != protocol.TaskStateDone || len(export.Tasks[0].Evidence) != 1 {
		t.Errorf("exported %+v", export)
	}
	if again := cliJSON[protocol.TaskExport](t, addr, "tasks", "export"); again.Revision != export.Revision {
		t.Errorf("--json exports another revision")
	}
	if out, err := runCLI(t, "--host", addr, "tasks", "show", task.ID); err != nil || !strings.Contains(out, "It said hello") || !strings.Contains(out, "Column:") {
		t.Errorf("the record is\n%s%v", out, err)
	}

	// Priority, labels, assignee, due date, failure reason, filters, paired evidence and stale-evidence markers.
	overdue := cliJSON[protocol.TaskRecord](t, addr, "tasks", "create", "Rotate cert",
		"--column", "todo",
		"--priority", "urgent",
		"--label", "ops,security",
		"--assignee", "alice",
		"--due", "2020-01-01",
		"--failure", "certbot timeout")
	if overdue.Card == nil || overdue.Card.Priority != protocol.TaskPriorityUrgent || overdue.Card.Assignee != "alice" || !slices.Equal(overdue.Card.Labels, []string{"ops", "security"}) || overdue.Card.DueAt == nil || overdue.Card.FailureReason != "certbot timeout" {
		t.Fatalf("created overdue task: %+v card=%+v", overdue, overdue.Card)
	}
	if b := cliJSON[protocol.TaskBoard](t, addr, "tasks", "board", "--priority", "urgent", "--label", "security", "--assignee", "alice", "--overdue"); b.Column(protocol.TaskColumnToDo).Total != 1 || b.Column(protocol.TaskColumnDone).Total != 0 || b.Overdue != 1 {
		t.Fatalf("filtered board: %+v", b)
	}
	if out, err := runCLI(t, "--host", addr, "tasks", "board", "--overdue"); err != nil || !strings.Contains(out, "Urgent") || !strings.Contains(out, "alice") || !strings.Contains(out, "(overdue)") || !strings.Contains(out, "FAILED: certbot timeout") {
		t.Errorf("overdue board output:\n%s%v", out, err)
	}
	// Paired --evidence + --evidence-url in tasks edit zips into one TaskEvidence item.
	edited := cliJSON[protocol.TaskRecord](t, addr, "tasks", "edit", overdue.ID,
		"--priority", "high",
		"--assignee", "bob",
		"--failure", "",
		"--evidence", "Cert rotated on edge",
		"--evidence-url", "https://example.com/cert.png",
		"--by", "Ops")
	if edited.Card.Priority != protocol.TaskPriorityHigh || edited.Card.Assignee != "bob" || edited.Card.FailureReason != "" || len(edited.Card.Evidence) != 1 || edited.Card.Evidence[0].Text != "Cert rotated on edge" || edited.Card.Evidence[0].URL != "https://example.com/cert.png" {
		t.Fatalf("edited overdue task: %+v", edited.Card)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "move", overdue.ID, "done", "--by", "Ops"); got.Card.Column != protocol.TaskColumnDone {
		t.Fatalf("moved to done with existing evidence: %+v", got.Card)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "reject", overdue.ID, "--by", "QA", "--note", "Staging still old"); got.Card.Column != protocol.TaskColumnToDo {
		t.Fatalf("rejected task: %+v", got.Card)
	}
	if out, err := runCLI(t, "--host", addr, "tasks", "show", overdue.ID); err != nil || !strings.Contains(out, "Priority:") || !strings.Contains(out, "Assignee:") || !strings.Contains(out, "Due:") || !strings.Contains(out, "Labels:") || !strings.Contains(out, "[before rejection]") {
		t.Errorf("show after rejection:\n%s%v", out, err)
	}
	// Re-accept without fresh evidence is refused; with fresh evidence succeeds.
	cliFails(t, addr, "evidence", "tasks", "move", overdue.ID, "done")
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "accept", overdue.ID, "--evidence", "Staging updated", "--evidence-url", "https://example.com/staging.png", "--by", "QA"); got.Card.Column != protocol.TaskColumnDone || len(got.Card.Evidence) != 2 {
		t.Fatalf("re-accepted: %+v", got.Card)
	}
	// Clearing due date, labels, priority and assignee.
	cleared := cliJSON[protocol.TaskRecord](t, addr, "tasks", "edit", overdue.ID, "--priority", "", "--assignee", "", "--due", "", "--label", "")
	if cleared.Card.Priority != "" || cleared.Card.Assignee != "" || cleared.Card.DueAt != nil || len(cleared.Card.Labels) != 0 {
		t.Fatalf("cleared fields: %+v", cleared.Card)
	}
}

// Several tasks are checked and moved at once, a pull request stands for its tasks, and one that is refused does not stop the others.
func TestCLITasksAtOnce(t *testing.T) {
	d := startLoadedCLIDaemon(t, machineAt(10))
	addr := d.Addr()
	const pull = "https://github.com/acme/app/pull/7"
	create := func(title string, args ...string) string {
		t.Helper()
		return cliJSON[protocol.TaskRecord](t, addr, append([]string{"tasks", "create", title}, args...)...).ID
	}
	first, second := create("First", "--pr", pull), create("Second", "--pr", "https://github.com/Acme/App/pull/7/files", "--pr", "https://github.com/acme/app/pull/8")
	other := create("Other", "--pr", "https://github.com/acme/app/pull/70")
	columns := func(want string) {
		t.Helper()
		got := ""
		for _, id := range []string{first, second, other} {
			got += cliJSON[protocol.TaskRecord](t, addr, "tasks", "show", id).Card.Column + " "
		}
		if strings.TrimSpace(got) != want {
			t.Errorf("the tasks are in %s, want %s", got, want)
		}
	}
	columns("backlog backlog backlog")

	if got := cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "move", first, second, other, "review"); len(got) != 3 {
		t.Errorf("moved %+v", got)
	}
	columns("review review review")
	out, err := runCLI(t, "--host", addr, "tasks", "move", first, "tk-nosuch", other, "todo")
	if err == nil || !strings.Contains(err.Error(), "tk-nosuch: no task") || !strings.Contains(out, first) || !strings.Contains(out, other) {
		t.Errorf("with one that is not there: %v\n%s", err, out)
	}
	columns("todo review todo")
	// Done takes evidence of every one.
	if out, err := runCLI(t, "--host", addr, "tasks", "move", first, second, "done"); err == nil || !strings.Contains(err.Error(), first+": ") || !strings.Contains(err.Error(), second+": ") {
		t.Errorf("done without evidence: %v\n%s", err, out)
	}
	columns("todo review todo")

	if got := cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "accept", pull, "--by", "QA"); len(got) != 2 || got[0].Acceptance == nil || got[1].Acceptance == nil {
		t.Errorf("accepted without evidence %+v", got)
	}
	columns("todo review todo")
	if got := cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "accept", first, pull, "--by", "QA", "--evidence", "It works"); len(got) != 2 {
		t.Errorf("accepted %+v", got)
	}
	columns("done done todo")
	at := cliJSON[protocol.TaskRecord](t, addr, "tasks", "show", first).Acceptance.At
	if got := cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "accept", pull, "--by", "Somebody", "--evidence", "Again"); len(got) != 0 {
		t.Errorf("accepted what is done: %+v", got)
	}
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "show", first).Acceptance; got.By != "QA" || !got.At.Equal(at) {
		t.Errorf("the acceptance became %+v", got)
	}
	out, err = runCLI(t, "--host", addr, "tasks", "reject", pull, "https://github.com/acme/app/pull/99", "--by", "QA")
	if err == nil || !strings.Contains(err.Error(), "pull/99: no task on the board links it") || strings.Count(out, "is rejected by QA") != 2 {
		t.Errorf("rejected: %v\n%s", err, out)
	}
	columns("todo todo todo")
	cliFails(t, addr, "not the address of a pull request", "tasks", "accept", "https://github.com/acme/app/issues/7")
}

// Tasks that are checked at once make room under the limit of a project at once, so new work is no longer held.
func TestCLITasksAtOnceMakeRoomForNewWork(t *testing.T) {
	d := startLoadedCLIDaemon(t, machineAt(10))
	addr := d.Addr()
	repo, _ := newGitRepo(t)
	writeRepoFile(t, repo, "kaji.yaml", "acceptance:\n  reviewLimit: 1\n")
	const pull = "https://github.com/acme/app/pull/7"
	var ids []string
	for _, args := range [][]string{{"First", "--pr", pull}, {"Second", "--pr", pull}, {"Third"}} {
		ids = append(ids, cliJSON[protocol.TaskRecord](t, addr, append([]string{"tasks", "create"}, args...)...).ID)
	}
	held := func(when string, want bool) {
		t.Helper()
		_, err := d.cl.CreateWorkspace(d.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, FromSession: "se-agent"})
		if want && (err == nil || !strings.Contains(err.Error(), "new work is paused")) || !want && err != nil {
			t.Errorf("%s: %v", when, err)
		}
	}
	held("nothing is In Review", false)
	cliJSON[[]protocol.TaskRecord](t, addr, append(append([]string{"tasks", "move"}, ids...), "review")...)
	held("three are In Review", true)
	cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "accept", pull, "--by", "QA")
	held("accepted without evidence", true)
	cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "accept", pull, "--by", "QA", "--evidence", "It works")
	held("accepted", false)
	cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "move", ids[0], ids[1], "review")
	held("taken out of Done", true)
	cliJSON[[]protocol.TaskRecord](t, addr, "tasks", "reject", pull, "--by", "QA")
	held("rejected", false)
}
