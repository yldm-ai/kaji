//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMergeWorkspaceSnapshotKeepsLaterWrites(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.upsertWorkspace(protocol.Workspace{ID: "old", Title: "before"})
	since := s.workspaceWrites.count.Load()

	// After the snapshot was read: a workspace is created and an existing one renamed.
	s.upsertWorkspace(protocol.Workspace{ID: "demo", Title: "demo"})
	s.upsertWorkspace(protocol.Workspace{ID: "old", Title: "renamed"})

	got := s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "old", Title: "before"}, {ID: "other", Title: "other"}}, since)
	want := []protocol.Workspace{{ID: "demo", Title: "demo"}, {ID: "old", Title: "renamed"}, {ID: "other", Title: "other"}}
	if len(got) != len(want) {
		t.Fatalf("merged %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Title != want[i].Title {
			t.Fatalf("merged %+v, want %+v", got, want)
		}
	}

	// A snapshot read after every write replaces the list as it is.
	fresh := []protocol.Workspace{{ID: "demo", Title: "demo"}}
	if got := s.mergeWorkspaceSnapshot(fresh, s.workspaceWrites.count.Load()); len(got) != 1 || got[0].ID != "demo" {
		t.Fatalf("fresh snapshot merged into %+v", got)
	}
}

func TestMergeSessionSnapshotKeepsSessionsCreatedAfterTheRead(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil)}
	s.upsertSession(protocol.SessionSnapshot{ID: "impl"})
	since := s.sessionWrites.count.Load()

	// After the list was read, another session is created in the workspace.
	s.upsertSession(protocol.SessionSnapshot{ID: "review"})

	got := s.mergeSessionSnapshot([]protocol.SessionSnapshot{{ID: "impl"}, {ID: "other"}}, since)
	if len(got) != 3 || got[0].ID != "review" || got[1].ID != "impl" || got[2].ID != "other" {
		t.Fatalf("merged %+v, want review, impl, other", got)
	}

	// A list read after every write replaces the list as it is: a session it lacks was deleted.
	if got := s.mergeSessionSnapshot([]protocol.SessionSnapshot{{ID: "impl"}}, s.sessionWrites.count.Load()); len(got) != 1 || got[0].ID != "impl" {
		t.Fatalf("fresh list merged into %+v", got)
	}
}

// The daemon sends a record only after it let go of the session, so of two changes the older record can arrive last. It must not take the newer one back.
func TestAnOlderRecordDoesNotReplaceANewerOne(t *testing.T) {
	s, app := startPairingPhone(t)
	app.Post(func() {
		one, two := protocol.LaterMessage{ID: "one"}, protocol.LaterMessage{ID: "two"}
		s.upsertSession(protocol.SessionSnapshot{ID: "impl", Sequence: 8, LaterMessages: []protocol.LaterMessage{one, two}})
		s.upsertSession(protocol.SessionSnapshot{ID: "impl", Sequence: 7, LaterMessages: []protocol.LaterMessage{one}})
		if got := s.Sessions.GetUntracked()[0]; len(got.LaterMessages) != 2 {
			t.Errorf("the older record left %d of 2 waiting messages", len(got.LaterMessages))
		}
		// What a session is doing is sent without a save.
		s.upsertSession(protocol.SessionSnapshot{ID: "impl", Sequence: 8, Title: "now", LaterMessages: []protocol.LaterMessage{one, two}})
		if got := s.Sessions.GetUntracked()[0]; got.Title != "now" {
			t.Error("a record with the same number was dropped")
		}
		s.upsertWorkspace(protocol.Workspace{ID: "w", Sequence: 5, LabelIDs: []string{"a"}})
		s.upsertWorkspace(protocol.Workspace{ID: "w", Sequence: 4})
		if len(s.workspaceByID("w").LabelIDs) != 1 {
			t.Error("the older record took the workspace's label")
		}
		s.upsertLabel(protocol.WorkspaceLabel{ID: "a", Color: "red", Sequence: 3})
		s.upsertLabel(protocol.WorkspaceLabel{ID: "a", Color: "blue", Sequence: 2})
		if got := s.Labels.GetUntracked(); len(got) != 1 || got[0].Color != "red" {
			t.Errorf("the labels are %+v", got)
		}
		s.upsertProject(protocol.Project{ID: "p", Name: "new", Sequence: 3})
		s.upsertProject(protocol.Project{ID: "p", Name: "old", Sequence: 2})
		if got := s.Projects.GetUntracked(); len(got) != 1 || got[0].Name != "new" {
			t.Errorf("the projects are %+v", got)
		}

		// A daemon that got a backup back counts from an earlier number on.
		s.newConnection()
		s.upsertSession(protocol.SessionSnapshot{ID: "impl", Sequence: 2, Title: "restored"})
		if got := s.Sessions.GetUntracked()[0]; got.Title != "restored" {
			t.Error("the record of a new connection was held against the number of the last one")
		}

		s.removeSession("impl")
		s.upsertSession(protocol.SessionSnapshot{ID: "impl", Sequence: 3})
		if n := len(s.Sessions.GetUntracked()); n != 0 {
			t.Error("a change sent before the deletion brought the session back")
		}
	})
	app.Settle()
}

// The answers to two refreshes can come in the wrong order, and a list can be older than what was written while the app waited for the others.
func TestMergeListedKeepsWhatIsNewer(t *testing.T) {
	var l writeLog
	key := func(p protocol.Project) (string, int64) { return p.ID, p.Sequence }
	first := mergeListed([]protocol.Project{{ID: "kept", Sequence: 1}, {ID: "renamed", Sequence: 2}, {ID: "deleted", Sequence: 3}}, nil, &l, 0, key, true)
	since := l.count.Load()
	l.mark("renamed")
	l.mark("created")
	l.remove("deleted")
	current := []protocol.Project{{ID: "kept", Sequence: 1}, {ID: "renamed", Name: "new", Sequence: 4}, {ID: "created", Sequence: 5}}
	names := func(list []protocol.Project) (out string) {
		for _, p := range list {
			out += p.ID + "=" + p.Name + " "
		}
		return out
	}
	if got := names(mergeListed(first, current, &l, since, key, true)); got != "kept= renamed=new created= " {
		t.Errorf("merged into %q", got)
	}
	if got := names(mergeListed(first, current, &l, since, key, false)); got != "created= kept= renamed=new " {
		t.Errorf("merged into %q", got)
	}
	later := []protocol.Project{{ID: "renamed", Name: "newest", Sequence: 6}}
	if got := names(mergeListed(later, current, &l, since, key, true)); got != "renamed=newest created= " {
		t.Errorf("a later save in the list merged into %q", got)
	}
	if !l.land(2) || l.land(1) || !l.land(2) {
		t.Error("the list of an earlier refresh lands after the one of a later")
	}
}

// A status the daemon pushes reaches every workspace in its folder, open or not: the sidebar counts and the question before an archive read it there.
func TestPushedStatusReachesTheWorkspaceRow(t *testing.T) {
	read := time.Now()
	clean := protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "develop", UpdatedAt: read}
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "a", Cwd: "/w/a", Kind: protocol.WorkspaceKindWorktree, BaseBranch: "develop", CheckoutStatus: &clean},
		{ID: "b", Cwd: "/w/b", Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Cwd: "/w/b", UpdatedAt: read}},
	})
	s.noteCheckoutStatus("/w/a/", protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "main", Dirty: true, Additions: 2, UpdatedAt: read.Add(time.Second)})
	a := s.workspaceByID("a")
	if st := a.CheckoutStatus; !st.Dirty || st.Additions != 2 || st.BaseBranch != "develop" {
		t.Errorf("the row has %+v", *st)
	}
	if !WorkspaceArchiveRisk(*a).Risky() {
		t.Error("archiving it would not ask")
	}
	if s.workspaceByID("b").CheckoutStatus.Dirty {
		t.Error("another folder's workspace took the status")
	}
	s.noteCheckoutStatus("/w/a", clean)
	if !s.workspaceByID("a").CheckoutStatus.Dirty {
		t.Error("an older reading replaced a newer one")
	}
}

// A status pushed while the list was read is newer than the one in the list, but says nothing about the rest of the record, nor that the workspace still exists.
func TestMergeWorkspaceSnapshotTakesOnlyTheStatusOfAPush(t *testing.T) {
	read := time.Now()
	status := func(after time.Duration, dirty bool) *protocol.CheckoutStatus {
		return &protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "main", Dirty: dirty, UpdatedAt: read.Add(after)}
	}
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "a", Title: "old", Cwd: "/w/a", CheckoutStatus: status(0, false)},
		{ID: "other-host", Cwd: "/w/a", CheckoutStatus: status(0, false)},
	})
	since := s.workspaceWrites.count.Load()
	s.noteCheckoutStatus("/w/a", *status(2*time.Second, true))

	got := s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Title: "new", Archived: true, Cwd: "/w/a", BaseBranch: "develop", CheckoutStatus: status(time.Second, false)}}, since)
	if len(got) != 1 {
		t.Fatalf("merged %+v, want the one workspace of the list", got)
	}
	if a := got[0]; a.Title != "new" || !a.Archived || !a.CheckoutStatus.Dirty || a.CheckoutStatus.BaseBranch != "develop" {
		t.Errorf("merged %+v with status %+v", a, *a.CheckoutStatus)
	}

	// A status read after the push wins over it.
	got = s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Cwd: "/w/a", CheckoutStatus: status(3*time.Second, false)}}, since)
	if got[0].CheckoutStatus.Dirty {
		t.Error("an older push replaced the status of the list")
	}

	// A record the daemon sends after a rename carries the status it once stored.
	s.upsertWorkspace(protocol.Workspace{ID: "a", Title: "renamed", Cwd: "/w/a", BaseBranch: "develop", CheckoutStatus: status(0, false)})
	if a := s.workspaceByID("a"); a.Title != "renamed" || !a.CheckoutStatus.Dirty || a.CheckoutStatus.BaseBranch != "develop" {
		t.Errorf("after a rename the row is %+v with status %+v", *a, *a.CheckoutStatus)
	}
	got = s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Title: "new", Cwd: "/w/a", CheckoutStatus: status(3*time.Second, false)}}, since)
	if len(got) != 1 || got[0].Title != "renamed" || got[0].CheckoutStatus.Dirty {
		t.Errorf("a rename during the read merged into %+v with status %+v", got[0], *got[0].CheckoutStatus)
	}
}

func TestMergeSessionSnapshotKeepsTheArchivedSessionOnScreen(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil), SelectedSessionID: core.NewSignal(cx, "read")}
	for _, id := range []string{"read", "other"} {
		s.upsertSession(protocol.SessionSnapshot{ID: id, Archived: true})
	}
	if got := s.mergeSessionSnapshot([]protocol.SessionSnapshot{{ID: "impl"}}, s.sessionWrites.count.Load()); len(got) != 2 || got[0].ID != "read" || got[1].ID != "impl" {
		t.Fatalf("merged %+v, want read, impl", got)
	}
}
