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
	if got := cliJSON[protocol.TaskRecord](t, addr, "tasks", "edit", "HELLO", "--blocked", "nobody is there", "--pr", "https://github.com/yldm-ai/kaji/pull/9"); got.Attention() != protocol.TaskAttentionBlocked || got.Card.Body != "Politely" || len(got.PullRequests) != 1 {
		t.Errorf("edited %+v", got)
	}
	if out, err := runCLI(t, "--host", addr, "tasks", "board"); err != nil || !strings.Contains(out, "Backlog (1)") || !strings.Contains(out, "In Review (0)") || !strings.Contains(out, "BLOCKED: nobody is there") {
		t.Errorf("the board is\n%s%v", out, err)
	}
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
	cliFails(t, addr, "works on the task", "run", "--task", "HELLO", "hello")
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
}
