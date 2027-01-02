//go:build !js

package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func inColumn(column string) func(protocol.TaskRecord) bool {
	return func(r protocol.TaskRecord) bool { return r.OnBoard() && r.Card.Column == column }
}

// A task goes from the backlog to Done, which needs evidence, and stands where it was after a restart of the daemon.
func TestTaskBoardFromBacklogToDone(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	changed := make(chan struct{}, 100)
	dial := func() *client.Client {
		return dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgTasksChangedEvent {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		}})
	}
	cl := dial()
	at := func(id, column string) protocol.TaskRecord {
		t.Helper()
		b, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{})
		if err != nil {
			t.Fatal(err)
		}
		tasks := b.Column(column).Tasks
		i := slices.IndexFunc(tasks, func(r protocol.TaskRecord) bool { return r.ID == id })
		if i < 0 {
			t.Fatalf("%s is not in %s: %+v", id, column, b)
		}
		return tasks[i]
	}
	export := func() (protocol.TaskExport, protocol.ExportedTask) {
		t.Helper()
		e, err := cl.ExportTasks(t.Context())
		if err != nil || len(e.Tasks) != 1 {
			t.Fatalf("exported %+v, %v", e, err)
		}
		return e, e.Tasks[0]
	}
	restart := func() {
		t.Helper()
		d.Close()
		d = startMockDaemon(t, home, "127.0.0.1:0")
		cl = dial()
	}
	if _, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{}); err != nil {
		t.Fatal(err)
	}
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Fix the login", Body: "It loops.\n\nOnly on Safari.", Key: "LOGIN", Issues: []string{"https://github.com/yldm-ai/kaji/issues/7"}, Provider: "demo", By: "Evan"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Error("nobody was told that the board changed")
	}
	if again, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Fix the login", Key: "LOGIN"}); err != nil || again.ID != task.ID {
		t.Errorf("the same key made %s, %v", again.ID, err)
	}
	before, _ := export()
	restart()
	if e, x := export(); e.Revision != before.Revision || e.Source != before.Source || e.Source == "" || x.ID != task.ID || x.State != protocol.TaskStateBacklog || x.Session != "" || len(x.Issues) != 1 {
		t.Errorf("exported %+v before the restart and %+v after it", before, e)
	}
	if r := at(task.ID, protocol.TaskColumnBacklog); r.Status != protocol.TaskPlanned || r.Card.Body != "It loops.\n\nOnly on Safari." || len(r.Card.Issues) != 1 {
		t.Errorf("after the restart %+v, %+v", r, r.Card)
	}

	move := func(column string, evidence ...protocol.TaskEvidence) error {
		_, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: column, By: "Evan", Evidence: evidence})
		return err
	}
	if err := move(protocol.TaskColumnToDo); err != nil {
		t.Fatal(err)
	}
	at(task.ID, protocol.TaskColumnToDo)
	// The session that is given the task takes its record over.
	snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Session title", Labels: map[string]string{protocol.LabelTaskID: task.ID}}, Prompt: "ask me a question"})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, task.ID, "the question", func(r protocol.TaskRecord) bool {
		return inColumn(protocol.TaskColumnDoing)(r) && r.Attention() == protocol.TaskAttentionNeedsInput && r.AttentionText() != ""
	})
	if r := ledgerTask(t, d, task.ID); slices.ContainsFunc(r.History[:slices.IndexFunc(r.History, func(ev protocol.TaskEvent) bool { return ev.Status == protocol.TaskRunning })], func(ev protocol.TaskEvent) bool { return ev.Status == protocol.TaskNeedsInput }) {
		t.Errorf("it needed input before it began: %v", taskEvents(r))
	}
	if r := at(task.ID, protocol.TaskColumnDoing); r.SessionID != snap.ID || r.Title != "Fix the login" || r.Key != "LOGIN" || r.HostName == "" {
		t.Errorf("doing %+v", r)
	}
	if e, x := export(); e.Revision == before.Revision || x.ID != task.ID || x.State != protocol.TaskStateDoing || x.Session != snap.ID || x.Provider != "demo" || x.Host == "" || x.Attention != protocol.TaskAttentionNeedsInput {
		t.Errorf("exported while it waits: %+v", e)
	}
	if err := d.sessions.Abort(snap.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, task.ID, "the review", inColumn(protocol.TaskColumnReview))
	if err := move(protocol.TaskColumnDone); err == nil || !strings.Contains(err.Error(), "evidence") {
		t.Fatalf("done without evidence: %v", err)
	}
	at(task.ID, protocol.TaskColumnReview)
	if r, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: task.ID, Status: protocol.TaskAccepted, By: "Evan"}); err != nil || r.Card.Column != protocol.TaskColumnReview {
		t.Errorf("accepted without evidence: %+v, %v", r.Card, err)
	}
	if err := move(protocol.TaskColumnDone, protocol.TaskEvidence{Text: "Signed in on Safari 27"}); err != nil {
		t.Fatal(err)
	}
	restart()
	if r := at(task.ID, protocol.TaskColumnDone); len(r.Card.Evidence) != 1 || r.Card.Evidence[0].By != "Evan" || r.Acceptance == nil {
		t.Errorf("done after the restart %+v", r)
	}
	if e, x := export(); x.State != protocol.TaskStateDone || len(x.Evidence) != 1 || x.Evidence[0].Text != "Signed in on Safari 27" || x.Acceptance == nil || x.Acceptance.Status != protocol.TaskAccepted {
		t.Errorf("exported when done: %+v", e)
	}
	r, err := cl.GetTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{protocol.TaskEventCreated, protocol.TaskEventMoved, protocol.TaskEventEvidence} {
		if !slices.ContainsFunc(r.History, func(ev protocol.TaskEvent) bool { return ev.Type == want }) {
			t.Errorf("no %s in %v", want, taskEvents(r))
		}
	}
}

// What runs or waits when the daemon is updated is on the board at once, and what ended before is not.
func TestTaskBoardTakesInWhatIsOpen(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	start := func(prompt, status string) string {
		t.Helper()
		snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		waitTask(t, d, snap.ID, status, hasStatus(status))
		return snap.ID
	}
	waits, ended := start("ask me a question", protocol.TaskNeedsInput), start("hello", protocol.TaskDone)
	if r := ledgerTask(t, d, ended); !inColumn(protocol.TaskColumnReview)(r) {
		t.Errorf("a new task that ended is not in review: %+v", r.Card)
	}
	// As a version without a board left them.
	for _, id := range []string{waits, ended} {
		if _, err := d.tasks.update(ledgerTask(t, d, id).ID, func(r *protocol.TaskRecord, _ time.Time) error { r.Card = nil; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	d.tasks.reconcile(nil)
	if r, _, err := d.store.TaskRecordOfSession(d.ServerID(), waits); err != nil || !inColumn(protocol.TaskColumnDoing)(r) || r.Attention() != protocol.TaskAttentionNeedsInput {
		t.Errorf("waiting %+v, %v", r.Card, err)
	}
	if r := ledgerTask(t, d, ended); r.Card != nil {
		t.Errorf("ended %+v", r.Card)
	}
	// As a version left it that kept failed tasks in Doing.
	if _, err := d.tasks.update(ledgerTask(t, d, ended).ID, func(r *protocol.TaskRecord, _ time.Time) error {
		r.Card = &protocol.TaskCard{Column: protocol.TaskColumnDoing, MovedAt: r.CreatedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d.tasks.reconcile(nil)
	if r := ledgerTask(t, d, ended); !inColumn(protocol.TaskColumnReview)(r) {
		t.Errorf("an ended task stays in %+v", r.Card)
	}
}

// The work of another host is on the board of the control computer, and what is done to it there reaches that host.
func TestTaskBoardAcrossHosts(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	a := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", a)
	there := dialTestClient(t, t.Context(), client.Options{URL: a.WSURL()}, client.EventHandlers{})
	snap, err := there.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	old := waitTask(t, center, snap.ID, "the work of alpha", inColumn(protocol.TaskColumnReview))

	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Say hello", Body: "Politely", PullRequests: []string{"https://github.com/yldm-ai/kaji/pull/9"}})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := cl.LinkTask(t.Context(), protocol.TaskLinkRequest{ID: task.ID, SessionID: snap.ID, By: "Evan"}); err != nil || r.ID != task.ID || r.SessionID != snap.ID {
		t.Fatalf("linked %+v, %v", r, err)
	}
	r := waitTask(t, center, task.ID, "the link", func(r protocol.TaskRecord) bool { return r.SessionID == snap.ID })
	if r.ServerID != a.ServerID() || r.HostName != "alpha" || r.Title != "Say hello" || r.Card.Body != "Politely" || r.Card.Column != protocol.TaskColumnReview || len(r.PullRequests) != 1 {
		t.Errorf("linked %+v, %+v", r, r.Card)
	}
	waitTask(t, center, old.ID, "the old ID to lead to the task", func(r protocol.TaskRecord) bool { return r.ID == task.ID })
	b, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Hosts: []string{"alpha"}})
	if err != nil || b.Column(protocol.TaskColumnReview).Total != 1 {
		t.Errorf("the board of alpha %+v, %v", b, err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnDone}); err == nil || !strings.Contains(err.Error(), "evidence") {
		t.Errorf("done without evidence on alpha: %v", err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnDone, Evidence: []protocol.TaskEvidence{{URL: "https://example.com/hello.png"}}}); err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, a, task.ID); r.Card.Column != protocol.TaskColumnDone || r.Card.Body != "Politely" {
		t.Errorf("alpha has %+v", r.Card)
	}
	// What is taken off the task is gone on alpha too.
	due := time.Now().Add(time.Hour)
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Labels: &[]string{"api"}, Issues: &[]string{"https://github.com/yldm-ai/kaji/issues/9"}, DueAt: &due}); err != nil {
		t.Fatal(err)
	}
	if c := ledgerTask(t, a, task.ID).Card; len(c.Labels) != 1 || len(c.Issues) != 1 || c.DueAt == nil {
		t.Fatalf("alpha has labels %v, issues %v, due %v", c.Labels, c.Issues, c.DueAt)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Labels: &[]string{}, Issues: &[]string{}, ClearDueAt: true}); err != nil {
		t.Fatal(err)
	}
	if c := ledgerTask(t, a, task.ID).Card; len(c.Labels) != 0 || len(c.Issues) != 0 || c.DueAt != nil {
		t.Errorf("alpha still has labels %v, issues %v, due %v", c.Labels, c.Issues, c.DueAt)
	}
	// The copy of a task here is a moment behind, and a change here leaves alone what it does not name.
	if _, err := there.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Title: new("Say good morning"), Labels: &[]string{"web"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Assignee: new("Evan")}); err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, a, task.ID); r.Title != "Say good morning" || !slices.Equal(r.Card.Labels, []string{"web"}) || r.Card.Assignee != "Evan" {
		t.Errorf("alpha has %q with labels %v of %q, and not what was written there", r.Title, r.Card.Labels, r.Card.Assignee)
	}
	// A turn after that, and a restart, leave the record of the session as the task's.
	a.tasks.reconcile(nil)
	if n, err := a.store.OwnTaskRecords(a.ServerID()); err != nil || len(n) != 2 {
		t.Errorf("%d records, %v", len(n), err)
	}
	if got, _ := a.sessions.Get(snap.ID); protocol.TaskIDOf(got) != task.ID {
		t.Errorf("the session is labelled %v", got.Labels)
	}
}

// A task that was written under a key is the one that starts when the key is registered, and the digest tells how the board stands.
func TestTaskBoardOfRegisteredTasks(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Written first", Key: "PROJ-1", Column: "todo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Blocked: new("the secret plan is missing")}); err != nil {
		t.Fatal(err)
	}
	digest, err := cl.ControlDigest(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	board := digest.TaskLedger.Board
	if board == nil || board.Counts[protocol.TaskColumnToDo] != 1 || board.AttentionTotal != 1 || board.Attention[0].Reason != protocol.TaskAttentionBlocked {
		t.Fatalf("the digest has %+v", board)
	}
	if text, err := marshalSessionEvent("x", digest); err != nil || strings.Contains(string(text), "secret plan") {
		t.Error("the digest says what somebody wrote")
	}
	news := func(digest protocol.ControlDigest) string {
		d.control.mu.Lock()
		defer d.control.mu.Unlock()
		return d.control.digestKeyLocked(digest)
	}
	before := news(digest)
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnBacklog, Blocked: new("")}); err != nil {
		t.Fatal(err)
	}
	if digest, err = cl.ControlDigest(t.Context(), false); err != nil || news(digest) == before {
		t.Errorf("a move is no news, %v", err)
	}

	res, err := cl.RegisterControlTask(t.Context(), taskRequest(t, "PROJ-1", "demo"))
	if err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, d, "PROJ-1", "the end", inColumn(protocol.TaskColumnReview))
	if r.ID != task.ID || r.SessionID != res.Task.SessionID || r.Title != "Written first" {
		t.Errorf("record %+v", r)
	}
	// A task that nobody started can be put away.
	other, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Not needed"})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := cl.ArchiveTask(t.Context(), other.ID); err != nil || r.OnBoard() {
		t.Errorf("put away %+v, %v", r, err)
	}
}

// boardTotals are the numbers of tasks in To Do and In Review.
func boardTotals(t *testing.T, cl *client.Client) [2]int {
	t.Helper()
	b, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return [2]int{b.Column(protocol.TaskColumnToDo).Total, b.Column(protocol.TaskColumnReview).Total}
}

// What is still to be done stays on the board when its session is archived: a rejected task, and one that was stopped. Putting it away by hand takes it off.
func TestUnfinishedTasksOutliveTheirSession(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	start := func() string {
		t.Helper()
		snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		waitTask(t, d, snap.ID, "the end", func(r protocol.TaskRecord) bool {
			return inColumn(protocol.TaskColumnReview)(r) && r.DispatchedBy.Kind == string(protocol.ProvenanceCLI)
		})
		return snap.ID
	}
	rejected, stopped, written, fine := start(), start(), start(), start()
	if r, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: rejected, Status: protocol.TaskRejected, By: "QA"}); err != nil || r.Card.Column != protocol.TaskColumnToDo {
		t.Fatalf("rejected %+v, %v", r.Card, err)
	}
	if _, err := d.sessions.ReportProgress(protocol.SessionProgressReport{SessionID: stopped, Phase: protocol.PhaseTesting, Needs: []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "a key for staging"}}}); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, stopped, "the need", func(r protocol.TaskRecord) bool { return r.Attention() == protocol.TaskAttentionBlocked })
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: written, Title: new("Say hello")}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{rejected, stopped, written, fine} {
		if _, err := d.sessions.Archive(id, true); err != nil {
			t.Fatal(err)
		}
		waitTask(t, d, id, "the archive", hasStatus(protocol.TaskArchived))
	}
	if got := boardTotals(t, cl); got != [2]int{1, 2} {
		t.Errorf("To Do and In Review have %v, want the rejected one, and the stopped and the written one", got)
	}
	if r := ledgerTask(t, d, stopped); r.Attention() != "" || r.LeftOpen() != "a key for staging" {
		t.Errorf("the stopped one needs %q and left open %q", r.Attention(), r.LeftOpen())
	}
	for _, id := range []string{rejected, stopped, written, fine} {
		if r, err := cl.ArchiveTask(t.Context(), id); err != nil || r.Status != protocol.TaskArchived || r.OnBoard() {
			t.Errorf("put away %+v, %v", r.Card, err)
		}
	}
	if got := boardTotals(t, cl); got != [2]int{} {
		t.Errorf("after they were put away: %v", got)
	}
}

// What somebody wrote stays when no host had room for it, and a task that was put away comes back when it is moved.
func TestWrittenTasksAreNotPutAwayByTheClock(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	fail := func(labels map[string]string) string {
		t.Helper()
		req := protocol.CreateWorkspaceRequest{InitialSession: &protocol.SessionConfig{Provider: "demo", Labels: labels}, InitialPrompt: "Build it", CreatedBy: protocol.ProvenanceCLI}
		labelTask(&req, map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: string(protocol.ProvenanceCLI)}.Label()})
		id := d.tasks.dispatch(req)
		d.tasks.settle(id, protocol.CreateWorkspaceResponse{}, errors.New("no host has room for new work"))
		return id
	}
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Write the release plan", Body: "All of it", Column: protocol.TaskColumnToDo})
	if err != nil {
		t.Fatal(err)
	}
	if id := fail(map[string]string{protocol.LabelTaskID: task.ID}); id != task.ID {
		t.Fatalf("dispatched as %s", id)
	}
	given := fail(map[string]string{protocol.LabelTaskID: "tk-given"})
	if err := d.tasks.archiveFailedTasks(time.Now().Add(48*time.Hour), time.Hour); err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, d, task.ID); r.Status != protocol.TaskFailed || !inColumn(protocol.TaskColumnToDo)(r) {
		t.Errorf("the written one is %+v, %+v", r, r.Card)
	}
	if r := ledgerTask(t, d, given); r.Status != protocol.TaskArchived || !inColumn(protocol.TaskColumnToDo)(r) {
		t.Errorf("the other one is %+v, %+v", r, r.Card)
	}
	for _, id := range []string{task.ID, given} {
		if r, err := cl.ArchiveTask(t.Context(), id); err != nil || r.OnBoard() {
			t.Errorf("put away %+v, %v", r.Card, err)
		}
		if r, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: id, Column: protocol.TaskColumnToDo}); err != nil || r.Status != protocol.TaskPlanned || !inColumn(protocol.TaskColumnToDo)(r) {
			t.Errorf("wanted after all: %+v, %+v, %v", r, r.Card, err)
		}
	}
	if got := boardTotals(t, cl); got != [2]int{2, 0} {
		t.Errorf("To Do and In Review have %v", got)
	}
	if _, err := cl.ArchiveTask(t.Context(), given); err != nil {
		t.Fatal(err)
	}
	fail(map[string]string{protocol.LabelTaskID: given})
	if r := ledgerTask(t, d, given); r.Status != protocol.TaskFailed || !inColumn(protocol.TaskColumnToDo)(r) {
		t.Errorf("put away and given out again: %+v, %+v", r, r.Card)
	}
}

// The sessions in which a rollout tries a version are no work, so they stay off the board like the runs of a clock.
func TestCanarySessionsStayOffTheBoard(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Labels: map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByCanary}.Label()}}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if r := waitTask(t, d, snap.ID, "the end", hasStatus(protocol.TaskDone)); r.OnBoard() || r.DispatchedBy.Kind != protocol.TaskByCanary {
		t.Errorf("the record is %+v, %+v", r.DispatchedBy, r.Card)
	}
}

// A chat with a bot is a conversation that nobody accepts. What the bot works on is a task.
func TestChatsWithBotsStayOffTheBoard(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	for _, c := range []struct {
		name   string
		labels map[string]string
		board  bool
	}{
		{"a chat", map[string]string{"kaji.bot_role": "home"}, false},
		{"a group", map[string]string{"kaji.bot_role": "group"}, false},
		{"a look around", map[string]string{"kaji.bot_role": "look_around"}, false},
		{"a chat about an item", map[string]string{"kaji.bot_role": "home", "kaji.bot_item_id": "item-1"}, true},
		{"a worker", map[string]string{"kaji.bot_role": "worker", "kaji.bot_item_id": "item-2"}, true},
	} {
		snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Labels: c.labels}, Prompt: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		if r := waitTask(t, d, snap.ID, "the end", hasStatus(protocol.TaskDone)); r.OnBoard() != c.board {
			t.Errorf("%s is on the board: %v (%+v)", c.name, r.OnBoard(), r.DispatchedBy)
		}
	}
}

// A task is worked on until its session ends, whatever was merged before.
func TestTaskBoardMergeInTheMiddle(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	id := runTurn(t, d, "ask me a question")
	waitTask(t, d, id, "the question", hasStatus(protocol.TaskNeedsInput))
	link := "https://github.com/acme/widgets/pull/2"
	ref, _ := protocol.ParseChangeRequestURL(link)
	if err := d.store.SaveSessionPRRef(protocol.SessionPRRef{SessionID: id, Origin: protocol.SessionPRRefCreated, FirstSeenAt: time.Now(), ChangeRequestRef: ref, Status: &protocol.ChangeRequestStatus{State: protocol.PRChangeMerged}}); err != nil {
		t.Fatal(err)
	}
	d.tasks.touch(id)
	d.tasks.flush()
	if r := waitTask(t, d, id, "the merge", func(r protocol.TaskRecord) bool { return r.Merged() }); !inColumn(protocol.TaskColumnDoing)(r) {
		t.Errorf("merged while it asks, it is in %s", r.Card.Column)
	}
	if err := d.sessions.Abort(id); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, id, "the end", inColumn(protocol.TaskColumnReview))
}

// What a session reported is cleared with an empty text, and an edit of something else does not do that.
func TestTaskBoardClearsWhatASessionReported(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	a := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", a)
	id := runTurn(t, a, "hello")
	waitTask(t, center, id, "the end", hasStatus(protocol.TaskDone))
	if _, err := a.sessions.ReportProgress(protocol.SessionProgressReport{SessionID: id, Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "a key for staging"}}}); err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, center, id, "the need", func(r protocol.TaskRecord) bool { return r.Blocked != "" })
	// The daemon that gave it out has words of its own, which go along with the next edit.
	if err := center.tasks.save(protocol.TaskRecord{ID: r.ID, ContinuedOn: a.ServerID(), SessionID: "se-far", Status: protocol.TaskRunning, Card: &protocol.TaskCard{Column: protocol.TaskColumnDoing, Body: "Politely", EditedAt: new(time.Now().UTC())}}); err != nil {
		t.Fatal(err)
	}
	if r, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: r.ID, Priority: new("high")}); err != nil || r.Blocked == "" || r.Card.Body != "Politely" {
		t.Errorf("another edit: %q, %+v, %v", r.Blocked, r.Card, err)
	}
	if r, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: r.ID, Blocked: new("")}); err != nil || r.Blocked != "" || r.Attention() == protocol.TaskAttentionBlocked {
		t.Errorf("settled: %q, %v", r.Blocked, err)
	}
}

// Linking a session that ended and was merged brings its task into review, wherever the task stood.
func TestLinkingAMergedSession(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	id := runTurn(t, d, "hello")
	r := waitTask(t, d, id, "the end", hasStatus(protocol.TaskDone))
	if _, err := d.tasks.update(r.ID, func(r *protocol.TaskRecord, now time.Time) error {
		r.PullRequests = []protocol.TaskPullRequest{{URL: "https://github.com/acme/widgets/pull/2", Number: 2, State: "merged"}}
		r.LeaveBoard(now)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Fix the widgets", Column: protocol.TaskColumnToDo})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := cl.LinkTask(t.Context(), protocol.TaskLinkRequest{ID: task.ID, SessionID: id}); err != nil || !inColumn(protocol.TaskColumnReview)(r) || r.Card.EditedAt == nil {
		t.Errorf("linked %+v, %v", r.Card, err)
	}
}

// Ended or failed copies from another or lost host leave Doing with a stable export revision, while one explicitly moved to Doing after ending stays.
func TestTaskBoardCopiedEndedLeavesDoing(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	started := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	finished := started.Add(time.Hour)
	updated := finished.Add(time.Minute)
	later := updated.Add(time.Minute)
	copied := []protocol.TaskRecord{
		{
			ID: "tk-lost-failed", Title: "Failed on gone host", ServerID: "srv-gone", HostName: "gone-node",
			SessionID: "se-lost-failed", Status: protocol.TaskArchived, Outcome: protocol.TaskFailed, Failure: "host lost",
			PullRequests: []protocol.TaskPullRequest{{URL: "https://github.com/yldm-ai/kaji/pull/1", Number: 1, State: "open"}},
			Card:         &protocol.TaskCard{Column: protocol.TaskColumnDoing, Order: -float64(started.UnixMilli()), MovedAt: started},
			CreatedAt:    started, UpdatedAt: updated, FinishedAt: &finished,
		},
		{
			ID: "tk-lost-pinned", Title: "Moved back to Doing", ServerID: "srv-gone", HostName: "gone-node",
			SessionID: "se-lost-pinned", Status: protocol.TaskFailed, Outcome: protocol.TaskFailed, Failure: "boom",
			Card:      &protocol.TaskCard{Column: protocol.TaskColumnDoing, Order: -float64(later.UnixMilli()), MovedAt: later},
			CreatedAt: started, UpdatedAt: later, FinishedAt: &finished,
		},
	}
	if err := d.store.CopyTaskRecords("srv-gone", copied, []int64{1, 2}); err != nil {
		t.Fatal(err)
	}
	b, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if b.Column(protocol.TaskColumnDoing).Total != 1 || b.Column(protocol.TaskColumnDoing).Tasks[0].ID != "tk-lost-pinned" {
		t.Errorf("doing = %+v", b.Column(protocol.TaskColumnDoing))
	}
	if b.Column(protocol.TaskColumnReview).Total != 1 || b.Column(protocol.TaskColumnReview).Tasks[0].ID != "tk-lost-failed" {
		t.Errorf("review = %+v", b.Column(protocol.TaskColumnReview))
	}
	e1, err := cl.ExportTasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e2, err := cl.ExportTasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if e1.Revision != e2.Revision {
		t.Errorf("export revision changed between reads: %s vs %s", e1.Revision, e2.Revision)
	}
	if digest, err := cl.ControlDigest(t.Context(), false); err != nil || digest.TaskLedger.Board.Counts[protocol.TaskColumnDoing] != 1 || digest.TaskLedger.Board.Counts[protocol.TaskColumnReview] != 1 {
		t.Errorf("digest board = %+v, %v", digest.TaskLedger.Board, err)
	}
}

// A session that already merged a pull request returns to Doing if it works or waits again, instead of being pulled back into In Review on every update.
func TestTaskBoardMergedSessionResumesInDoing(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, d, snap.ID, "first turn done", inColumn(protocol.TaskColumnReview))
	if _, err := d.tasks.update(r.ID, func(r *protocol.TaskRecord, _ time.Time) error {
		r.PullRequests = []protocol.TaskPullRequest{{URL: "https://github.com/yldm-ai/kaji/pull/42", Number: 42, State: "merged"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: "ask me a question"}); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, r.ID, "resumed session in Doing", func(r protocol.TaskRecord) bool {
		return r.Status == protocol.TaskNeedsInput && inColumn(protocol.TaskColumnDoing)(r)
	})
	if err := d.sessions.Abort(snap.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, r.ID, "aborted session returns to In Review", inColumn(protocol.TaskColumnReview))
}

// An ended task on a temporarily offline host can still be accepted or dismissed from In Review, and its newer board edit survives when the host reconnects.
func TestTaskBoardEditEndedTaskOnOfflineHost(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	home := t.TempDir()
	a := startMockDaemon(t, home, "127.0.0.1:0")
	addr := a.Addr()
	online := addControlHost(t, center, cl, "alpha", a)
	done, checked := runTurn(t, a, "hello"), runTurn(t, a, "hello")
	waits := runTurn(t, a, "ask me a question")
	checkedRec := waitTask(t, center, checked, "the other one in review", inColumn(protocol.TaskColumnReview))
	doneRec := waitTask(t, center, done, "done in review", inColumn(protocol.TaskColumnReview))
	waitsRec := waitTask(t, center, waits, "waiting in doing", inColumn(protocol.TaskColumnDoing))

	a.Close()
	waitFor(t, 15*time.Second, "alpha offline", func() bool { return !online() })
	waitTask(t, center, doneRec.ID, "offline mark", func(r protocol.TaskRecord) bool { return r.HostOffline })

	// Moving a non-ended task on an offline host is still refused.
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: waitsRec.ID, Column: protocol.TaskColumnToDo}); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("expected offline refusal for non-ended task, got %v", err)
	}
	// Moving an ended task on an offline host to Done without evidence is still refused.
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: doneRec.ID, Column: protocol.TaskColumnDone}); err == nil || !strings.Contains(err.Error(), "evidence") {
		t.Fatalf("expected evidence refusal, got %v", err)
	}
	// Accepting with evidence succeeds while alpha is offline.
	if r, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{
		ID:       doneRec.ID,
		Column:   protocol.TaskColumnDone,
		By:       "QA",
		Evidence: []protocol.TaskEvidence{{Text: "Verified output"}},
	}); err != nil || !inColumn(protocol.TaskColumnDone)(r) {
		t.Fatalf("accept ended offline task: %+v, %v", r, err)
	}

	// So does a check, which moves the card without an edit of it.
	if r, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: checkedRec.ID, Status: protocol.TaskAccepted, By: "QA", Evidence: []protocol.TaskEvidence{{Text: "Verified output"}}}); err != nil || !inColumn(protocol.TaskColumnDone)(r) {
		t.Fatalf("check an ended offline task: %+v, %v", r, err)
	}

	// Reconnect alpha and force a resync of its records: the newer Done cards and acceptances must stay.
	a = startMockDaemon(t, home, addr)
	waitFor(t, 15*time.Second, "alpha back online", online)
	for _, id := range []string{doneRec.ID, checkedRec.ID} {
		if err := center.store.CopyTaskRecords(a.ServerID(), []protocol.TaskRecord{ledgerTask(t, a, id)}, []int64{999}); err != nil {
			t.Fatal(err)
		}
		if r := ledgerTask(t, center, id); !inColumn(protocol.TaskColumnDone)(r) || !r.HasEvidence() || r.Acceptance == nil || r.Acceptance.Status != protocol.TaskAccepted {
			t.Errorf("resync overwrote offline board edit: %+v, card=%+v", r, r.Card)
		}
	}
}

// What is written on a card while the host of its task is away does not hide that a session works on the task again, and a task is not put away where its host would bring it back.
func TestTaskBoardFollowsAHostThatIsBack(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	home := t.TempDir()
	a := startMockDaemon(t, home, "127.0.0.1:0")
	addr := a.Addr()
	online := addControlHost(t, d, cl, "alpha", a)
	again := waitTask(t, d, runTurn(t, a, "hello"), "ended", inColumn(protocol.TaskColumnReview))
	ended := time.Now().UTC()
	a.tasks.save(protocol.TaskRecord{
		ID: "tk-never-began", Title: "Never began", ServerID: a.ServerID(), Status: protocol.TaskFailed, Outcome: protocol.TaskFailed, Failure: "no room",
		Card: &protocol.TaskCard{Column: protocol.TaskColumnToDo, MovedAt: ended}, CreatedAt: ended, UpdatedAt: ended, FinishedAt: &ended,
	})
	never := waitTask(t, d, "tk-never-began", "copied", func(protocol.TaskRecord) bool { return true })

	a.Close()
	waitFor(t, 15*time.Second, "alpha offline", func() bool { return !online() })
	waitTask(t, d, again.ID, "offline mark", func(r protocol.TaskRecord) bool { return r.HostOffline })
	if r, err := cl.ArchiveTask(t.Context(), never.ID); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("put away although its host will bring it back: %+v, %v", r, err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: again.ID, Column: protocol.TaskColumnToDo, Body: new("Say it louder")}); err != nil {
		t.Fatal(err)
	}

	a = startMockDaemon(t, home, addr)
	waitFor(t, 15*time.Second, "alpha back online", online)
	if _, err := a.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: again.SessionID, Text: "ask me a question"}); err != nil {
		t.Fatal(err)
	}
	r := waitTask(t, d, again.ID, "waits again", func(r protocol.TaskRecord) bool { return r.Status == protocol.TaskNeedsInput })
	if !inColumn(protocol.TaskColumnDoing)(r) || r.Card.Body != "Say it louder" {
		t.Errorf("a task that is worked on stands at %+v", r.Card)
	}
}

// Priority, labels, assignee, due date, overdue counts, filters, failure reason, evidence merge and HookSessionFailed ordering all hold end-to-end.
func TestTaskBoardMetadataFiltersAndFailure(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	pastDue := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	futureDue := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)

	urgent, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{
		Title:         "Patch auth timeout",
		Column:        protocol.TaskColumnToDo,
		Priority:      "p0",
		Labels:        []string{"Security", "backend", "security"},
		Assignee:      "alice",
		DueAt:         &pastDue,
		FailureReason: "TLS handshake fails on staging",
		By:            "Evan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if urgent.Card == nil || urgent.Card.Priority != protocol.TaskPriorityUrgent || !slices.Equal(urgent.Card.Labels, []string{"Security", "backend"}) || urgent.Card.Assignee != "alice" || urgent.Card.DueAt == nil || !urgent.Card.DueAt.Equal(pastDue) || urgent.Card.FailureReason != "TLS handshake fails on staging" || urgent.Attention() != protocol.TaskAttentionFailed {
		t.Fatalf("created urgent task: %+v card=%+v", urgent, urgent.Card)
	}

	low, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{
		Title:    "Polish docs",
		Column:   protocol.TaskColumnBacklog,
		Priority: protocol.TaskPriorityLow,
		Labels:   []string{"docs"},
		Assignee: "bob",
		DueAt:    &futureDue,
		By:       "Evan",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Board filters and overdue count.
	all, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{})
	if err != nil || all.Overdue != 1 || all.Attention[protocol.TaskAttentionFailed] != 1 {
		t.Fatalf("all board: %+v, %v", all, err)
	}
	byPriority, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Priorities: []string{"urgent"}})
	if err != nil || byPriority.Column(protocol.TaskColumnToDo).Total != 1 || byPriority.Column(protocol.TaskColumnBacklog).Total != 0 {
		t.Fatalf("byPriority: %+v, %v", byPriority, err)
	}
	byLabel, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Labels: []string{"SECURITY"}})
	if err != nil || byLabel.Column(protocol.TaskColumnToDo).Total != 1 || byLabel.Column(protocol.TaskColumnBacklog).Total != 0 {
		t.Fatalf("byLabel: %+v, %v", byLabel, err)
	}
	byAssignee, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Assignee: "ALICE"})
	if err != nil || byAssignee.Column(protocol.TaskColumnToDo).Total != 1 || byAssignee.Column(protocol.TaskColumnBacklog).Total != 0 {
		t.Fatalf("byAssignee: %+v, %v", byAssignee, err)
	}
	byOverdue, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Overdue: true})
	if err != nil || byOverdue.Column(protocol.TaskColumnToDo).Total != 1 || byOverdue.Column(protocol.TaskColumnBacklog).Total != 0 || byOverdue.Overdue != 1 {
		t.Fatalf("byOverdue: %+v, %v", byOverdue, err)
	}
	failed, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Attention: []string{"failed"}, Limits: map[string]int{protocol.TaskColumnToDo: 0}})
	if c := failed.Column(protocol.TaskColumnToDo); err != nil || c.Total != 1 || len(c.Tasks) != 0 || failed.Column(protocol.TaskColumnBacklog).Total != 0 {
		t.Fatalf("failed: %+v, %v", failed, err)
	}
	if _, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{Priorities: []string{"bogus"}}); err == nil {
		t.Error("invalid priority filter should fail")
	}

	// Control digest includes overdue count without leaking failure reason text.
	digest, err := cl.ControlDigest(t.Context(), false)
	if err != nil || digest.TaskLedger.Board == nil || digest.TaskLedger.Board.Overdue != 1 {
		t.Fatalf("digest board: %+v, %v", digest.TaskLedger.Board, err)
	}
	if text, err := marshalSessionEvent("x", digest); err != nil || strings.Contains(string(text), "TLS handshake") {
		t.Errorf("digest leaked failure reason: %s, %v", text, err)
	}

	// Atomic update: moving to Done without evidence must not mutate priority or assignee.
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{
		ID:       urgent.ID,
		Column:   protocol.TaskColumnDone,
		Priority: new("low"),
		Assignee: new("nobody"),
	}); err == nil || !strings.Contains(err.Error(), "evidence") {
		t.Fatalf("expected evidence error, got %v", err)
	}
	afterRefused, err := cl.GetTask(t.Context(), urgent.ID)
	if err != nil || afterRefused.Card.Priority != protocol.TaskPriorityUrgent || afterRefused.Card.Assignee != "alice" {
		t.Fatalf("failed update mutated card: %+v, %v", afterRefused.Card, err)
	}

	// Edit and clear fields.
	empty := ""
	emptyLabels := []string{}
	updated, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{
		ID:            urgent.ID,
		Priority:      new("high"),
		Assignee:      new("carol"),
		Labels:        &emptyLabels,
		ClearDueAt:    true,
		FailureReason: &empty,
		By:            "Evan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Card.Priority != protocol.TaskPriorityHigh || updated.Card.Assignee != "carol" || len(updated.Card.Labels) != 0 || updated.Card.DueAt != nil || updated.Card.FailureReason != "" || updated.Attention() != "" {
		t.Fatalf("cleared fields: %+v", updated.Card)
	}
	if afterClear, err := cl.TaskBoard(t.Context(), protocol.TaskBoardRequest{}); err != nil || afterClear.Overdue != 0 {
		t.Fatalf("overdue after clear: %+v, %v", afterClear, err)
	}

	// Export carries the new fields on kaji.tasks/v1.
	exp, err := cl.ExportTasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(exp.Tasks, func(x protocol.ExportedTask) bool { return x.ID == low.ID })
	if i < 0 || exp.Tasks[i].Priority != protocol.TaskPriorityLow || exp.Tasks[i].Assignee != "bob" || !slices.Equal(exp.Tasks[i].Labels, []string{"docs"}) || exp.Tasks[i].DueAt == nil || !exp.Tasks[i].DueAt.Equal(futureDue) {
		t.Fatalf("exported low task: %+v", exp.Tasks)
	}

	// mergeCards unions evidence from both copies while taking newer metadata.
	t1 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	wRec := protocol.TaskRecord{
		Card: &protocol.TaskCard{
			Column: protocol.TaskColumnReview, Priority: protocol.TaskPriorityLow, Assignee: "alice",
			Labels: []string{"old"}, EditedAt: &t1, MovedAt: t1,
			Evidence: []protocol.TaskEvidence{{Text: "from-old", By: "A", At: t1}},
		},
	}
	rRec := protocol.TaskRecord{
		Card: &protocol.TaskCard{
			Column: protocol.TaskColumnDone, Priority: protocol.TaskPriorityUrgent, Assignee: "bob",
			Labels: []string{"new"}, DueAt: &futureDue, FailureReason: "none", EditedAt: &t2, MovedAt: t2,
			Evidence: []protocol.TaskEvidence{{Text: "from-new", By: "B", At: t2}},
		},
	}
	mergeCards(&wRec, &rRec)
	if wRec.Card.Priority != protocol.TaskPriorityUrgent || wRec.Card.Assignee != "bob" || len(wRec.Card.Evidence) != 2 || wRec.Card.DueAt == nil {
		t.Fatalf("mergeCards lost fields or evidence: %+v", wRec.Card)
	}

	// HookSessionFailed arriving ahead of HookSessionState(failed) preserves Failure, and clears when session runs again.
	now := time.Now().UTC()
	rec := protocol.TaskRecord{
		ID: "tk-fail-order", ServerID: center.ServerID(), SessionID: "se-fail-order",
		Status: protocol.TaskRunning, CreatedAt: now, UpdatedAt: now,
	}
	center.tasks.apply(&rec, protocol.HookEvent{Type: protocol.HookSessionFailed, Time: now, Turn: &protocol.HookTurn{Error: "out of memory"}})
	if rec.Failure != "out of memory" {
		t.Fatalf("HookSessionFailed before state change lost error: %+v", rec)
	}
	center.tasks.apply(&rec, protocol.HookEvent{Type: protocol.HookSessionState, State: protocol.HookStateFailed, Time: now.Add(time.Second)})
	if rec.Status != protocol.TaskFailed || rec.Failure != "out of memory" {
		t.Fatalf("after failed state: %+v", rec)
	}
	center.tasks.apply(&rec, protocol.HookEvent{Type: protocol.HookSessionState, State: protocol.HookStateRunning, Time: now.Add(2 * time.Second)})
	if rec.Status != protocol.TaskRunning || rec.Failure != "" {
		t.Fatalf("after retry running state: %+v", rec)
	}
}

// An acceptance after a rejection does not bring back what was seen before it.
func TestAcceptAfterARejectionNeedsNewEvidence(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{Title: "Fix the login"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(status, column string, evidence ...protocol.TaskEvidence) {
		t.Helper()
		r, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: task.ID, Status: status, By: "QA", Evidence: evidence})
		if err != nil {
			t.Fatal(err)
		}
		if r.Card.Column != column {
			t.Errorf("%s with %v: in %s, want %s", status, evidence, r.Card.Column, column)
		}
	}
	check(protocol.TaskAccepted, protocol.TaskColumnDone, protocol.TaskEvidence{Text: "The page loads"})
	check(protocol.TaskRejected, protocol.TaskColumnToDo)
	check(protocol.TaskAccepted, protocol.TaskColumnToDo)
	check(protocol.TaskAccepted, protocol.TaskColumnDone, protocol.TaskEvidence{URL: "https://example.com/shot.png"})
}

// The records are compared field by field, which is switched off when a type has a field that the comparison does not know.
func TestTaskRecordsAreComparedByField(t *testing.T) {
	if !taskRecordEqualFast {
		t.Error("a type of the task record has a new field: add it to taskRecordEqual and to the numbers of taskRecordEqualFast")
	}
	at := time.Unix(1000, 0).UTC()
	a := protocol.TaskRecord{ID: "tk-1", Acceptance: &protocol.TaskAcceptance{Status: protocol.TaskAccepted, At: at}}
	b := protocol.TaskRecord{ID: "tk-1", Acceptance: &protocol.TaskAcceptance{Status: protocol.TaskAccepted, At: at, RejectedAt: at}}
	if taskRecordEqual(&a, &b) || !taskRecordEqual(&a, &a) {
		t.Error("the time of the rejection is not compared")
	}
}

// Two copies of a task keep the later rejection, as their evidence is put together.
func TestMergedCardsKeepTheRejection(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	old := protocol.TaskEvidence{Text: "one", At: at.Add(-time.Hour)}
	w := protocol.TaskRecord{ID: "tk-1", Card: &protocol.TaskCard{Evidence: []protocol.TaskEvidence{old}}}
	r := protocol.TaskRecord{ID: "tk-1", Card: &protocol.TaskCard{Evidence: []protocol.TaskEvidence{old}, RejectedAt: at}}
	if mergeCards(&w, &r); w.HasEvidence() {
		t.Error("the evidence from before the rejection counts again")
	}
}

// A task that ended or was rejected goes on with another session, and the first one keeps its own record.
func TestStartingATaskAgain(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	start := func(prompt, task string) string {
		t.Helper()
		cfg := protocol.SessionConfig{Provider: "demo"}
		if task != "" {
			cfg.Labels = map[string]string{protocol.LabelTaskID: task}
		}
		snap, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: cfg, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return snap.ID
	}
	prompt := "Say hello " + strings.Repeat("and mean it ", 60) + "to everybody"
	first := start(prompt, "")
	task := waitTask(t, d, first, "the first session", hasStatus(protocol.TaskDone))
	if _, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: task.ID, Status: protocol.TaskRejected, By: "Evan", Note: "too loud"}); err != nil {
		t.Fatal(err)
	}
	r, err := cl.StartTaskAgain(t.Context(), protocol.TaskAgainRequest{ID: task.ID, By: "Evan"})
	if err != nil || r.ID != task.ID || r.SessionID != "" || r.Status != protocol.TaskPlanned || r.Card.Column != protocol.TaskColumnToDo {
		t.Fatalf("started again %+v, %v", r, err)
	}
	// The record had only the beginning of it.
	if got := r.StartPrompt(); !strings.HasPrefix(got, prompt) || !strings.HasSuffix(got, "rejected: too loud") {
		t.Errorf("the next session is told %q", got)
	}
	if r, err := cl.StartTaskAgain(t.Context(), protocol.TaskAgainRequest{ID: task.ID}); err != nil || r.ID != task.ID {
		t.Errorf("a second time %+v, %v", r, err)
	}
	own := ledgerTask(t, d, first)
	if own.ID == task.ID || own.OnBoard() {
		t.Errorf("the first session has %+v", own)
	}

	second := start("ask me a question", task.ID)
	waitTask(t, d, task.ID, "the second session", func(r protocol.TaskRecord) bool { return r.SessionID == second && r.Status == protocol.TaskNeedsInput })
	if _, err := cl.StartTaskAgain(t.Context(), protocol.TaskAgainRequest{ID: task.ID}); err == nil || !strings.Contains(err.Error(), second) {
		t.Errorf("started while a session works on it: %v", err)
	}
	if _, err := cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: first, Text: "once more"}); err != nil {
		t.Fatal(err)
	}
	waitTask(t, d, first, "the first session to go on by itself", func(r protocol.TaskRecord) bool { return r.ID == own.ID && r.OnBoard() })
	d.tasks.reconcile(nil)
	if r := ledgerTask(t, d, task.ID); r.SessionID != second || r.Acceptance == nil || r.Acceptance.Note != "too loud" {
		t.Errorf("the task went on as %+v", r)
	}
}

// Another host keeps the record of what it did, and the task goes on with a new one.
func TestStartingATaskOfAnotherHostAgain(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	a := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	addControlHost(t, center, cl, "alpha", a)
	there := dialTestClient(t, t.Context(), client.Options{URL: a.WSURL()}, client.EventHandlers{})
	snap, err := there.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	old := waitTask(t, center, snap.ID, "the work of alpha", inColumn(protocol.TaskColumnReview))
	link := "https://github.com/acme/app/pull/3"
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: old.ID, Priority: new("high"), PullRequests: []string{link}}); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, old.ID, "the edit", func(r protocol.TaskRecord) bool { return len(r.PullRequests) == 1 })
	r, err := cl.StartTaskAgain(t.Context(), protocol.TaskAgainRequest{ID: old.ID, By: "Evan"})
	if err != nil || r.ID == old.ID || r.ServerID != center.ServerID() || r.SessionID != "" || r.Card.Column != protocol.TaskColumnToDo || r.Card.Priority != "high" || r.StartPrompt() != "hello\n\nPull request: "+link {
		t.Fatalf("started again %+v, %+v, %v", r, r.Card, err)
	}
	waitTask(t, center, old.ID, "the old card to leave the board", func(r protocol.TaskRecord) bool { return !r.OnBoard() })
	if r := ledgerTask(t, a, old.ID); r.SessionID != snap.ID || r.Card.Column != protocol.TaskColumnNone {
		t.Errorf("alpha has %+v, %+v", r, r.Card)
	}
}
