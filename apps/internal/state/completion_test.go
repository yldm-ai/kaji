package state

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newDoneTest is an app connected to a host with the workspaces a, b and c, each with a settled session.
func newDoneTest(t *testing.T, perms ...protocol.DaemonPermission) (*AppState, *promptDaemon, *postQueue) {
	t.Helper()
	q := &postQueue{}
	cx := core.NewRoot(core.RootOptions{Post: q.post})
	t.Cleanup(cx.Dispose)
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	s.ServerInfo.Set(protocol.ServerInfoPayload{Access: &protocol.SessionAccess{Permissions: perms}})
	var spaces []protocol.Workspace
	var sessions []protocol.SessionSnapshot
	for _, id := range []string{"a", "b", "c"} {
		spaces = append(spaces, protocol.Workspace{ID: id, Sequence: 1})
		sessions = append(sessions, protocol.SessionSnapshot{ID: "se-" + id, WorkspaceID: id, Status: protocol.SessionStatusIdle, LastSequence: 4})
	}
	s.Workspaces.Set(spaces)
	s.Sessions.Set(sessions)
	return s, d, q
}

// takeDone waits for the next request to set a done mark and answers as a host does.
func (d *promptDaemon) takeDone(t *testing.T, seq int64) protocol.WorkspaceDoneRequest {
	t.Helper()
	var req protocol.WorkspaceDoneRequest
	sm := d.next(t, &req)
	if sm.Type != protocol.MsgWorkspaceDoneSetReq {
		t.Fatalf("sent %s", sm.Type)
	}
	d.answerWith(sm, protocol.Workspace{ID: req.WorkspaceID, DoneMark: req.Stamp, Sequence: seq})
	return req
}

func TestHostKeepsTheDoneMark(t *testing.T) {
	s, d, q := newDoneTest(t, protocol.PermWorkspaceWrite)
	sh := s.Shell
	sh.DoneWorkspaces([]string{"a", "b"})
	if !sh.IsCompleted("a") || !sh.IsCompleted("b") || sh.IsCompleted("c") {
		t.Fatal("the rows wait for the host")
	}
	// Undo comes before the host answered.
	sh.UndoLast()
	if sh.IsCompleted("a") {
		t.Fatal("Undo waits for the host")
	}
	var sent []string
	for i := range 4 {
		q.drainUntil(t, "the marks", func() bool { return len(d.requests) > 0 })
		req := d.takeDone(t, int64(i+2))
		sent = append(sent, req.WorkspaceID+map[bool]string{true: "+", false: "-"}[req.Stamp != ""])
	}
	q.drainUntil(t, "the end", func() bool { return len(sh.doneWrites) == 0 })
	if want := []string{"a+", "b+", "a-", "b-"}; !slices.Equal(sent, want) {
		t.Fatalf("sent %q, want %q", sent, want)
	}
	if sh.IsCompleted("a") || sh.IsCompleted("b") || len(sh.completions.GetUntracked()) != 0 {
		t.Fatalf("still done, this device holds %v", sh.completions.GetUntracked())
	}

	// Another device marks c, and new work there takes the mark away.
	stamp, _ := completionStamp("c", s.Sessions.GetUntracked())
	s.upsertWorkspace(protocol.Workspace{ID: "c", DoneMark: stamp, Sequence: 9})
	if !sh.IsCompleted("c") || sh.CanComplete("c") || !sh.CanToggleDone("c") {
		t.Fatal("the mark of another device does not count")
	}
	s.upsertSession(protocol.SessionSnapshot{ID: "se-c", WorkspaceID: "c", Status: protocol.SessionStatusIdle, LastSequence: 5, Sequence: 2})
	if sh.IsCompleted("c") {
		t.Fatal("done although the work went on")
	}
}

func TestRefusedDoneMarkGoesAway(t *testing.T) {
	s, d, q := newDoneTest(t, protocol.PermWorkspaceWrite)
	s.Shell.DoneWorkspaces([]string{"a"})
	d.answer(d.next(t, new(protocol.WorkspaceDoneRequest)), protocol.SessionSnapshot{}, "no such workspace")
	q.drainUntil(t, "the refusal", func() bool { return len(s.Shell.doneWrites) == 0 })
	if s.Shell.IsCompleted("a") {
		t.Fatal("the row stays done although the host refused it")
	}
}

func TestReaderCannotMarkDone(t *testing.T) {
	s, d, _ := newDoneTest(t, protocol.PermWorkspaceRead)
	stamp, _ := completionStamp("b", s.Sessions.GetUntracked())
	s.upsertWorkspace(protocol.Workspace{ID: "b", DoneMark: stamp, Sequence: 2})
	if !s.Shell.IsCompleted("b") {
		t.Fatal("a reader does not see what is done")
	}
	if s.Shell.CanComplete("a") || s.Shell.CanToggleDone("a") || s.Shell.CanToggleDone("b") {
		t.Fatal("offers a reader to change it")
	}
	s.Shell.DoneWorkspaces([]string{"a"})
	if s.Shell.IsCompleted("a") || len(d.requests) != 0 {
		t.Fatal("a reader marked it")
	}
}

// Marks that an app kept itself go to the host once. Those that say nothing any more are forgotten.
func TestOldDoneMarksAreCarriedOver(t *testing.T) {
	s, d, q := newDoneTest(t, protocol.PermWorkspaceWrite)
	host := s.ActiveHostID.GetUntracked()
	stamp, _ := completionStamp("a", s.Sessions.GetUntracked())
	other := hostDraftKey("elsewhere", "a")
	// The host has a mark from before the work went on.
	s.upsertWorkspace(protocol.Workspace{ID: "a", DoneMark: "before", Sequence: 2})
	running := s.Sessions.GetUntracked()[2]
	running.Status = protocol.SessionStatusRunning
	s.upsertSession(running)
	book := map[string]string{hostDraftKey(host, "a"): stamp, hostDraftKey(host, "b"): "old", hostDraftKey(host, "c"): "working", hostDraftKey(host, "gone"): stamp, other: stamp}
	if err := s.Shell.completions.Set(book); err != nil {
		t.Fatal(err)
	}
	s.Shell.carryDoneMarks()
	if req := d.takeDone(t, 3); req.WorkspaceID != "a" || req.Stamp != stamp {
		t.Fatalf("carried %+v", req)
	}
	q.drainUntil(t, "the end", func() bool { return len(s.Shell.doneWrites) == 0 })
	if got, want := s.Shell.completions.GetUntracked(), map[string]string{hostDraftKey(host, "c"): "working", other: stamp}; !maps.Equal(got, want) {
		t.Fatalf("this device keeps %v, want %v", got, want)
	}
	if !s.Shell.IsCompleted("a") || len(d.requests) != 0 {
		t.Fatal("the mark got lost, or more was sent")
	}
}

func TestCompletionNeedsSettledTree(t *testing.T) {
	parent := protocol.SessionSnapshot{ID: "p", WorkspaceID: "ws", Status: protocol.SessionStatusIdle, LastSequence: 4}
	child := protocol.SessionSnapshot{ID: "child", ParentSessionID: "p", WorkspaceID: "ws", Status: protocol.SessionStatusRunning}
	for _, change := range []func(*protocol.SessionSnapshot){
		func(*protocol.SessionSnapshot) {},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p1"}}
		},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}}
		},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.QueuedMessages = []protocol.QueuedMessage{{ID: "queued"}}
		},
	} {
		c := child
		change(&c)
		if _, ok := completionStamp("ws", []protocol.SessionSnapshot{parent, c}); ok {
			t.Fatal("completed a workspace with active descendants")
		}
	}
	sessions := []protocol.SessionSnapshot{parent}
	stamp, ok := completionStamp("ws", sessions)
	if !ok {
		t.Fatal("idle task rejected")
	}
	parent.LastSequence++
	next, ok := completionStamp("ws", []protocol.SessionSnapshot{parent})
	if !ok || next == stamp {
		t.Fatal("a subsequent turn did not reopen the task")
	}
}

func TestCompletionIsNotArchive(t *testing.T) {
	in := InboxInput{Workspaces: []protocol.Workspace{{ID: "a"}, {ID: "auto"}}, Sessions: []protocol.SessionSnapshot{{ID: "a1", WorkspaceID: "a", Status: protocol.SessionStatusIdle}, {ID: "a2", WorkspaceID: "auto", Status: protocol.SessionStatusIdle}}, Automated: map[string]bool{"auto": true}, Completed: map[string]bool{"a": true, "auto": true}, Now: time.Now()}
	for _, sec := range BuildInbox(in) {
		if sec.Key != "inbox:"+InboxDone {
			continue
		}
		if len(sec.Workspaces) != 2 || sec.Workspaces[0].Archived || sec.Workspaces[1].Archived {
			t.Fatal("completion changed archival state")
		}
		return
	}
	t.Fatal("missing completed group")
}

func TestDecisionCannotFollowDuplicateSessionAcrossHosts(t *testing.T) {
	a := protocol.SessionSnapshot{ID: "same", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm"}}}
	c := SlotCard{Kind: SlotPermission, Session: a, Permission: a.PendingPermissions[0], HostID: "remote"}
	if !matchesDecision(c, []protocol.SessionSnapshot{a}) {
		t.Fatal("original request rejected")
	}
	a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "next"}}
	if matchesDecision(c, []protocol.SessionSnapshot{a}) {
		t.Fatal("stale permission accepted")
	}
	h := dispatchHome(t, mapBackend{})
	h.app.Sessions.Set([]protocol.SessionSnapshot{c.Session})
	if h.app.ApproveCard(c, false) {
		t.Fatal("missing remote silently fell back to local")
	}
}

// A host that runs an older Kaji keeps no marks. They stay with this device, and reach the host once it is updated.
func TestDoneMarksWaitForAnOlderHost(t *testing.T) {
	s, d, q := newDoneTest(t, protocol.PermWorkspaceWrite)
	toasts := countToasts(s)
	refuse := func(left int) {
		t.Helper()
		sm := d.next(t, new(protocol.WorkspaceDoneRequest))
		d.answer(sm, protocol.SessionSnapshot{}, `unsupported RPC "`+sm.Type+`"`)
		q.drainUntil(t, "the refusal", func() bool { return len(s.Shell.doneWrites) == left })
	}
	s.Shell.DoneWorkspaces([]string{"a", "b"})
	before := toasts()
	refuse(1)
	refuse(0)
	if !s.Shell.IsCompleted("a") || !s.Shell.IsCompleted("b") {
		t.Fatal("the marks are gone, though no computer keeps them")
	}
	s.Shell.ReopenTask("b")
	refuse(0)
	if s.Shell.IsCompleted("b") || !s.Shell.IsCompleted("a") {
		t.Fatal("only the mark of b was taken back")
	}
	if n := toasts() - before; n != 0 {
		t.Errorf("%d errors about a request that the host does not know", n)
	}

	s.Shell.carryDoneMarks()
	if req := d.takeDone(t, 2); req.WorkspaceID != "a" || req.Stamp == "" {
		t.Fatalf("carried %+v", req)
	}
	q.drainUntil(t, "the end", func() bool { return len(s.Shell.doneWrites) == 0 })
	if !s.Shell.IsCompleted("a") || len(s.Shell.completions.GetUntracked()) != 0 {
		t.Fatalf("done: %v, this device holds %v", s.Shell.IsCompleted("a"), s.Shell.completions.GetUntracked())
	}
}

// The connection of these tests outlives the tries of the app to reach its own host, which come about once a second.
func TestTheConnectionOfATestStays(t *testing.T) {
	s, _, q := newDoneTest(t, protocol.PermWorkspaceWrite)
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		q.drain()
		if s.Client() == nil {
			t.Fatal("a new try of the app dropped the connection of the test")
		}
	}
}
