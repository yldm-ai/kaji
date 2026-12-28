//go:build !js && !ios && !android

package state

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// homeKeys are the rows of Home's list in order, those of folded sections too.
func homeKeys(s *AppState) []string { return sectionKeys(s.Home.sections()) }

func sectionKeys(secs []SidebarSection) []string {
	var keys []string
	for _, sec := range secs {
		for _, w := range sec.Workspaces {
			keys = append(keys, w.ID)
		}
	}
	return keys
}

// finishTask has the daemon start a workspace whose session ends its first turn, which Home and the sidebar list.
func finishTask(t *testing.T, owner *client.Client, title string) string {
	t.Helper()
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.WaitForFinish(t.Context(), made.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	return made.Workspace.ID
}

// The first lists of a computer are not news, however late they come while the pointer rests on the list, and neither is what it lists after a reconnect. What arrives later is.
func TestTheFirstListsOfAComputerAreNotNew(t *testing.T) {
	d, owner := startPairingDaemon(t)
	for i := range 3 {
		finishTask(t, owner, fmt.Sprintf("Before %d", i))
	}
	s, app := startPairingPhone(t)
	app.Post(func() {
		s.Home.Freeze(FreezePointer, true)
		s.Shell.FreezeSidebar(FreezePointer, true)
	})
	app.Settle()
	check := func(step string, rows, pending int) {
		t.Helper()
		app.Post(func() {
			if n, held := len(homeKeys(s)), s.Home.PendingWhileFrozen(); n != rows || held != pending {
				t.Errorf("%s: Home has %d rows and says %d are new, want %d and %d", step, n, held, rows, pending)
			}
			if n, held := len(sectionKeys(s.Shell.SidebarSections())), s.Shell.SidebarPendingWhileFrozen(); n != rows || held != pending {
				t.Errorf("%s: the sidebar has %d rows and says %d are new, want %d and %d", step, n, held, rows, pending)
			}
		})
		app.Settle()
	}
	fresh := func(n int) func() bool {
		return func() bool { return len(sectionKeys(s.Home.freshSections())) == n }
	}
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, fresh(3))
	check("after the start", 3, 0)

	finishTask(t, owner, "While the pointer rests")
	app.WaitUntil(20*time.Second, fresh(4))
	// A task shows at first in the folded section of those at work, whose rows are not counted, until the app hears that it finished.
	app.WaitUntil(20*time.Second, func() bool {
		return s.Home.PendingWhileFrozen() == 1 && s.Shell.SidebarPendingWhileFrozen() == 1
	})
	check("a task that finished since", 3, 1)

	first := s.Client()
	_ = first.Close()
	finishTask(t, owner, "While away")
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool { return s.Client() != first && fresh(5)() })
	check("after the reconnect", 5, 0)
}

// listed is workspace id with a session of the given status, which has finished when it is idle.
func listed(id string, status protocol.SessionStatus) (protocol.Workspace, protocol.SessionSnapshot) {
	return protocol.Workspace{ID: id}, protocol.SessionSnapshot{ID: "a-" + id, WorkspaceID: id, Status: status, AttentionRequired: status == protocol.SessionStatusIdle, AttentionReason: protocol.AttentionFinished, UpdatedAt: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
}

// Another computer that answers while the list is held joins it below the rows on screen, which stay under the pointer.
func TestAnotherComputerJoinsTheHeldList(t *testing.T) {
	s, app := startPairingPhone(t)
	app.Post(func() {
		w, a := listed("here", protocol.SessionStatusIdle)
		s.Workspaces.Set([]protocol.Workspace{w})
		s.Sessions.Set([]protocol.SessionSnapshot{a})
		s.Home.Freeze(FreezePointer, true)

		w, a = listed("there", protocol.SessionStatusIdle)
		a.AttentionReason = protocol.AttentionError
		w2, a2 := listed("also", protocol.SessionStatusIdle)
		s.setSavedRemoteHost(RemoteHost{ID: "far", Name: "Build box", ServerID: "far"}, []protocol.Workspace{w, w2}, []protocol.SessionSnapshot{a, a2})
		if got, n := homeKeys(s), s.Home.PendingWhileFrozen(); len(got) != 3 || !slices.Equal(got[1:], []string{"here", "far:also"}) || n != 0 {
			t.Errorf("the first list of a computer: rows %v, %d new", got, n)
		}

		w, a = listed("later", protocol.SessionStatusIdle)
		s.upsertRemoteSession("far", a)
		s.upsertRemoteWorkspace("far", w)
		if got, n := homeKeys(s), s.Home.PendingWhileFrozen(); len(got) != 3 || n != 1 {
			t.Errorf("a task that finished since: rows %v, %d new, want 3 and 1", got, n)
		}
	})
	app.Settle()

	// The user asks for the rows of that computer.
	app.Post(func() { _ = s.Home.HostFilter.Set("far") })
	app.Settle()
	app.Post(func() {
		if got, n := homeKeys(s), s.Home.PendingWhileFrozen(); len(got) != 3 || n != 0 {
			t.Errorf("with the rows of one computer: rows %v, %d new, want 3 and 0", got, n)
		}
	})
	app.Settle()
}

// The number of new rows is that of the rows that show once the list lets go.
func TestNewRowsCountOnlyWhatWillShow(t *testing.T) {
	s, app := startPairingPhone(t)
	app.Post(func() {
		s.Home.Freeze(FreezePointer, true)
		s.Shell.FreezeSidebar(FreezePointer, true)
		var ws []protocol.Workspace
		var as []protocol.SessionSnapshot
		for i := range 57 {
			w, a := listed(fmt.Sprintf("run-%d", i), protocol.SessionStatusRunning)
			ws, as = append(ws, w), append(as, a)
		}
		w, a := listed("done", protocol.SessionStatusIdle)
		s.Workspaces.Set(append(ws, w))
		s.Sessions.Set(append(as, a))
		if n := s.Home.PendingWhileFrozen(); n != 1 {
			t.Errorf("Home says %d are new, want 1: the 57 at work are folded", n)
		}
		if n := s.Shell.SidebarPendingWhileFrozen(); n != 1 {
			t.Errorf("the sidebar says %d are new, want 1: the 57 at work are folded", n)
		}
		s.Home.Toggle(HomeWorking)
		if n := s.Home.PendingWhileFrozen(); n != HomeSectionRows+1 {
			t.Errorf("Home says %d are new with Working open, want %d: the others wait behind Show more", n, HomeSectionRows+1)
		}
		s.Home.Toggle(HomeMoreKey(HomeWorking))
		if n := s.Home.PendingWhileFrozen(); n != 58 {
			t.Errorf("Home says %d are new with all of Working open, want 58", n)
		}
	})
	app.Settle()
}

// A task that starts while the list is held is not counted while it is at work, whose section is folded, and is once it finished.
func TestATaskAtWorkIsNewOnceItFinishes(t *testing.T) {
	s, app := startPairingPhone(t)
	app.Post(func() {
		w, a := listed("here", protocol.SessionStatusIdle)
		s.Workspaces.Set([]protocol.Workspace{w})
		s.Sessions.Set([]protocol.SessionSnapshot{a})
		s.Home.Freeze(FreezePointer, true)
		s.Shell.FreezeSidebar(FreezePointer, true)
	})
	app.Settle()
	for i := range 3 {
		id := fmt.Sprintf("later-%d", i)
		for _, step := range []struct {
			status protocol.SessionStatus
			fresh  int
		}{{protocol.SessionStatusRunning, i}, {protocol.SessionStatusRunning, i}, {protocol.SessionStatusIdle, i + 1}} {
			app.Post(func() {
				w, a := listed(id, step.status)
				s.upsertWorkspace(w)
				s.upsertSession(a)
			})
			app.Settle()
			app.Post(func() {
				if home, side := s.Home.PendingWhileFrozen(), s.Shell.SidebarPendingWhileFrozen(); home != step.fresh || side != step.fresh {
					t.Errorf("%s is %s: Home says %d are new and the sidebar %d, want %d", id, step.status, home, side, step.fresh)
				}
			})
			app.Settle()
		}
	}
}
