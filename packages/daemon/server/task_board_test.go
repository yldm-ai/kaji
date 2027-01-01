//go:build !js

package server

import (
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
	done := runTurn(t, a, "hello")
	waits := runTurn(t, a, "ask me a question")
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

	// Reconnect alpha and force a resync of its record: the newer Done card and acceptance must stay.
	a = startMockDaemon(t, home, addr)
	waitFor(t, 15*time.Second, "alpha back online", online)
	if err := center.store.CopyTaskRecords(a.ServerID(), []protocol.TaskRecord{ledgerTask(t, a, doneRec.ID)}, []int64{999}); err != nil {
		t.Fatal(err)
	}
	if r := ledgerTask(t, center, doneRec.ID); !inColumn(protocol.TaskColumnDone)(r) || r.Acceptance == nil || r.Acceptance.Status != protocol.TaskAccepted {
		t.Errorf("resync overwrote offline board edit: %+v, card=%+v", r, r.Card)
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

// An acceptance after a rejection does not bring back what was seen before it.
func TestAcceptAfterARejectionNeedsNewEvidence(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	fillReview(t, d, 1)
	check := func(status, column string, evidence ...protocol.TaskEvidence) {
		t.Helper()
		if _, err := cl.AcceptTask(t.Context(), protocol.TaskAcceptRequest{ID: "tk-review-0", Status: status, By: "QA", Evidence: evidence}); err != nil {
			t.Fatal(err)
		}
		if r := ledgerTask(t, d, "tk-review-0"); !inColumn(column)(r) {
			t.Errorf("%s with %v: in %s, want %s", status, evidence, r.Card.Column, column)
		}
	}
	check(protocol.TaskAccepted, protocol.TaskColumnDone, protocol.TaskEvidence{Text: "The page loads"})
	check(protocol.TaskRejected, protocol.TaskColumnToDo)
	check(protocol.TaskAccepted, protocol.TaskColumnToDo)
	check(protocol.TaskAccepted, protocol.TaskColumnDone, protocol.TaskEvidence{URL: "https://example.com/shot.png"})
}
