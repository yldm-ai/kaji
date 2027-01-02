package state

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// keepsWaiting writes to dir what a phone kept of host: a conversation that asked something, and one that did not.
func keepsWaiting(t *testing.T, dir, host string) {
	t.Helper()
	k := &PhoneCopyState{dir: dir}
	if err := os.MkdirAll(k.hostDir(host), 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	asks := asking("asks-"+host, "w1-"+host)
	done := protocol.SessionSnapshot{ID: "done-" + host, WorkspaceID: "w2-" + host, Status: protocol.SessionStatusIdle, LastSequence: 3, CreatedAt: at, UpdatedAt: at}
	k.put(filepath.Join(k.hostDir(host), "list.json"), copiedList{Version: copiedVersion, Host: host, At: at,
		Workspaces: []protocol.Workspace{{ID: "w1-" + host, Title: "Asks"}, {ID: "w2-" + host, Title: "Done"}},
		Sessions:   []protocol.SessionSnapshot{keepSession(&asks), keepSession(&done)}})
}

// waitingCount is how many rows need somebody, which a computer that is away keeps, though no answer reaches it.
func waitingCount(s *AppState) int {
	return core.Untracked(s.Scope, func() int { return needSomebody(s.Control.Rows.Get()) })
}

func needSomebody(rows []ControlRow) (n int) {
	for _, r := range rows {
		if r.NeedsSomebody() {
			n++
		}
	}
	return n
}

// asking is a session of workspace ws that waits for an answer.
func asking(id, ws string) protocol.SessionSnapshot {
	at := time.Now().Add(-time.Minute)
	return protocol.SessionSnapshot{ID: id, WorkspaceID: ws, Status: protocol.SessionStatusRunning, LastSequence: 3, CreatedAt: at, UpdatedAt: at,
		AttentionRequired: true, AttentionReason: "question:question", AttentionTimestamp: &at, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q-" + id, SessionID: id, Kind: "question", CreatedAt: at}}}
}

// What waits on a computer that is away counts the same after a restart, whether the phone stays with it or goes on to another one.
func TestWaitingOfAnAwayComputerOutlivesTheSwitchAfterARestart(t *testing.T) {
	d, _ := startPairingDaemon(t)
	away, dir := startSwitchedHost(t), t.TempDir()
	far, there := HostEntry{ID: "far", Name: "Laptop", URL: "ws://" + away.addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: d.WSURL()}
	keepsWaiting(t, dir, "far")
	s, app := startKeepingPhone(t, dir, "far", far, there)
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait on the computer the phone starts with, want 1", n)
	}
	go s.ConnectHost(there)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ActiveHostID.GetUntracked() == "there" && s.ConnStatus.GetUntracked() == "connected"
	})
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait after the phone went on to another computer, want 1: %+v", n, s.RemoteSessions.GetUntracked()["far"])
	}
	app.FastForward(regainGrace + 5*time.Second)
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait once the computer counts as offline, want 1", n)
	}
}

// What the active computer asked can be given no answer once it is gone, and another computer that answers shows that it is not the phone that is offline.
func TestWaitingOfTheActiveComputerIsBlockedWhileAnotherAnswers(t *testing.T) {
	d, _ := startPairingDaemon(t)
	away, other, dir := startSwitchedHost(t), startSwitchedHost(t), t.TempDir()
	address := strings.TrimPrefix(strings.TrimSuffix(d.WSURL(), "/ws"), "ws://")
	keepsWaiting(t, dir, "far")
	s, app := startKeepingPhone(t, dir, "far", HostEntry{ID: "far", Name: "Laptop", URL: "ws://" + away.addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: "ws://" + other.addr + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	count := func() (waits, blocked int) {
		n := CountControl(core.Untracked(s.Scope, s.Control.Rows.Get))
		return n[ControlWaiting], n[ControlBlocked]
	}
	if waits, blocked := count(); waits != 1 || blocked != 0 {
		t.Fatalf("%d wait and %d are blocked while no computer answers, want 1 and 0", waits, blocked)
	}
	other.target.Store(&address)
	app.WaitUntil(40*time.Second, func() bool {
		waits, blocked := count()
		return waits == 0 && blocked == 1
	})
	if !core.Untracked(s.Scope, s.ActiveHostAway) {
		t.Fatal("the active computer does not count as away")
	}
}

// A computer the phone did not start with counts too.
func TestWaitingOfAnotherAwayComputerOutlivesARestart(t *testing.T) {
	d, _ := startPairingDaemon(t)
	away, dir := startSwitchedHost(t), t.TempDir()
	keepsWaiting(t, dir, "far")
	s, app := startKeepingPhone(t, dir, "there", HostEntry{ID: "far", Name: "Laptop", URL: "ws://" + away.addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	app.WaitUntil(10*time.Second, func() bool { return waitingCount(s) == 1 })
}

// A computer that the phone reaches only through another one is kept with that one: what waits there counts after a restart too, before the link is listed, while it is listed as down and while the other computer is away itself.
func TestWaitingOfALinkedAwayComputerOutlivesARestart(t *testing.T) {
	d, owner := startPairingDaemon(t)
	startTalk(t, owner)
	address := strings.TrimPrefix(strings.TrimSuffix(d.WSURL(), "/ws"), "ws://")
	entry, dir := startSwitchedHost(t), t.TempDir()
	entry.target.Store(&address)
	host := HostEntry{ID: "entry", Name: "Studio", URL: "ws://" + entry.addr + "/ws"}
	links := func(status string) []protocol.ConnectedHost {
		return []protocol.ConnectedHost{{ID: "host-1", Name: "Worker", ServerID: "srv-worker", Status: status}}
	}
	s, app := startKeepingPhone(t, dir, "entry", host)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.PhoneCopy.landed["entry"] && s.HubHosts.GetUntracked() != nil
	})
	app.Post(func() {
		s.HubHosts.Set(links("offline"))
	})
	app.Settle()
	app.Post(func() {
		s.updateRemoteHost("host-1", func(h *RemoteHost) {
			h.Workspaces, h.Sessions, h.Fetched = []protocol.Workspace{{ID: "w", Title: "Deploy"}}, []protocol.SessionSnapshot{asking("far", "w")}, s.Scope.Now()
		})
	})
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait before the restart, want 1", n)
	}
	app.Post(s.PhoneCopy.write)
	app.WaitUntil(10*time.Second, func() bool { l, ok := s.PhoneCopy.readList("entry"); return ok && len(l.Linked) == 1 })

	entry.target.Store(nil)
	s, app = startKeepingPhone(t, dir, "entry", host)
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait after a restart while no computer answers, want 1", n)
	}
	if n := core.Untracked(s.Scope, s.OnlineComputers); n != 0 {
		t.Fatalf("%d computers count as online because of a copy", n)
	}
	app.FastForward(regainGrace + time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		return core.Untracked(s.Scope, func() Node { n, _ := s.Nodes.Node("host-1"); return n }).Phase == NodeOffline
	})

	entry.target.Store(&address)
	// The daemon really has no links. Its empty list would say that the link was removed, so only the lists of the test count.
	app.Post(func() { s.hubHostsRefreshed, s.hubRefreshed = math.MaxUint64, math.MaxUint64 })
	go s.ConnectHost(host)
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.PhoneCopy.landed["entry"] })
	app.Post(func() {
		s.HubHosts.Set(nil)
		s.PhoneCopy.write()
	})
	app.Settle()
	if l, ok := s.PhoneCopy.readList("entry"); !ok || len(l.Linked) != 1 {
		t.Fatal("a write before the links are listed lost the computer that is away")
	}
	app.Post(func() { s.HubHosts.Set(links("offline")) })
	app.Settle()
	if n := waitingCount(s); n != 1 {
		t.Fatalf("%d wait once the link is listed as down, want 1", n)
	}
	app.Post(s.PhoneCopy.write)
	app.Settle()
	if l, ok := s.PhoneCopy.readList("entry"); !ok || len(l.Linked) != 1 || len(l.Linked[0].Sessions) != 1 {
		t.Fatalf("the next write lost the computer that is still away: %+v", l.Linked)
	}
	app.Post(func() { _ = s.PhoneCopy.SetOn(false) })
	app.Settle()
	if n := waitingCount(s); n != 0 {
		t.Fatalf("%d wait after the user turned keeping off, want 0", n)
	}
}

// What a computer said in the seconds before its connection dropped is kept, though the write comes after the drop.
func TestTheLastWordOfALostComputerIsKept(t *testing.T) {
	for _, last := range []string{"far", "there"} {
		t.Run("starts with "+last, func(t *testing.T) {
			d, owner := startPairingDaemon(t)
			_, ag := startTalk(t, owner)
			other, _ := startPairingDaemon(t)
			far, dir := startSwitchedHost(t), t.TempDir()
			far.target.Store(new(d.Addr()))
			s, app := startKeepingPhone(t, dir, last, HostEntry{ID: "far", Name: "Laptop", URL: "ws://" + far.addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: other.WSURL()})
			app.WaitUntil(20*time.Second, func() bool { return s.PhoneCopy.landed["far"] })
			app.FastForward(copiedDelay + time.Second)
			app.WaitUntil(10*time.Second, func() bool { _, ok := s.PhoneCopy.readList("far"); return ok })

			unread := func(list []protocol.SessionSnapshot) bool {
				return slices.ContainsFunc(list, func(a protocol.SessionSnapshot) bool { return a.ID == ag && a.AttentionRequired })
			}
			told(t, owner, ag, "Rename the parser")
			app.WaitUntil(10*time.Second, func() bool {
				return unread(s.Sessions.GetUntracked()) || unread(s.RemoteSessions.GetUntracked()["far"].Sessions)
			})
			if l, _ := s.PhoneCopy.readList("far"); unread(l.Sessions) {
				t.Fatal("it was written before the connection dropped")
			}
			far.target.Store(nil)
			for _, c := range s.liveClients() {
				c.Drop()
			}
			app.WaitUntil(10*time.Second, func() bool {
				return !s.LostAt.GetUntracked().IsZero() || !s.RemoteSessions.GetUntracked()["far"].Lost.IsZero()
			})
			app.FastForward(copiedDelay + time.Second)
			app.WaitUntil(10*time.Second, func() bool { l, _ := s.PhoneCopy.readList("far"); return unread(l.Sessions) })

			// It comes back, says something and is lost again before the next write.
			said := func(list []protocol.SessionSnapshot) bool {
				return slices.ContainsFunc(list, func(a protocol.SessionSnapshot) bool {
					return a.ID == ag && strings.Contains(a.LastUserText, "Rename the lexer")
				})
			}
			far.target.Store(new(d.Addr()))
			app.WaitUntil(60*time.Second, func() bool {
				// The app may have gone on to the other computer meanwhile.
				if s.ActiveHostID.GetUntracked() == "far" {
					return s.LostAt.GetUntracked().IsZero() && s.ConnStatus.GetUntracked() == "connected"
				}
				h := s.RemoteSessions.GetUntracked()["far"]
				return h.Lost.IsZero() && h.Status == RemoteOnline
			})
			told(t, owner, ag, "Rename the lexer")
			app.WaitUntil(10*time.Second, func() bool {
				return said(s.Sessions.GetUntracked()) || said(s.RemoteSessions.GetUntracked()["far"].Sessions)
			})
			if l, _ := s.PhoneCopy.readList("far"); said(l.Sessions) {
				t.Fatal("it was written before the connection dropped again")
			}
			far.target.Store(nil)
			for _, c := range s.liveClients() {
				if c != nil {
					c.Drop()
				}
			}
			app.WaitUntil(10*time.Second, func() bool {
				return !s.LostAt.GetUntracked().IsZero() || !s.RemoteSessions.GetUntracked()["far"].Lost.IsZero()
			})
			app.FastForward(copiedDelay + time.Second)
			app.WaitUntil(10*time.Second, func() bool { l, _ := s.PhoneCopy.readList("far"); return said(l.Sessions) })
		})
	}
}

// A session that reported what it needs waits as much as one with an open question, unless it went on working.
func TestAReportedNeedIsKept(t *testing.T) {
	needs := protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Status: protocol.SessionStatusIdle, LastSequence: 3,
		Progress: &protocol.SessionProgress{Phase: protocol.PhaseBlocked, Activity: "Deploying", Needs: []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "May I deploy?", Since: time.Now()}}}}
	works := needs
	works.ID, works.WorkspaceID, works.Status, works.ActiveTurnID = "b", "v", protocol.SessionStatusRunning, "turn"
	list := []protocol.Workspace{{ID: "w"}, {ID: "v"}}
	count := func(sessions []protocol.SessionSnapshot) int {
		return needSomebody(BuildControlList(ControlInput{Workspaces: list, Sessions: sessions, Clock: NewTurnClock(), Now: time.Now()}))
	}
	kept := []protocol.SessionSnapshot{keepSession(&needs), keepSession(&works)}
	if before, after := count([]protocol.SessionSnapshot{needs, works}), count(kept); before != 1 || after != 1 {
		t.Fatalf("%d wait before and %d after, want 1", before, after)
	}
	if kept[0].Progress.Activity != "" {
		t.Fatal("the copy holds more of the report than the need")
	}
}

// A project lists the sessions of its clones on computers that are away after a restart too, and one that waits there for its usage limit to reset still counts as at work.
func TestAProjectKeepsTheSessionsOfAwayComputersAfterARestart(t *testing.T) {
	d, _ := startPairingDaemon(t)
	address := strings.TrimPrefix(strings.TrimSuffix(d.WSURL(), "/ws"), "ws://")
	entry, far, dir := startSwitchedHost(t), startSwitchedHost(t), t.TempDir()
	entry.target.Store(&address)
	hosts := []HostEntry{{ID: "entry", Name: "Studio", URL: "ws://" + entry.addr + "/ws"}, {ID: "far", Name: "Laptop", URL: "ws://" + far.addr + "/ws"}}
	s, app := startKeepingPhone(t, dir, "entry", hosts...)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.PhoneCopy.landed["entry"] && s.HubHosts.GetUntracked() != nil
	})
	app.Post(func() {
		s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-1", Name: "Worker", ServerID: "srv-worker", Status: "offline"}})
	})
	app.Settle()
	reset := time.Now().Add(time.Hour)
	limited := func(id string) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: "w-" + id, Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, LastSequence: 3,
			UsageLimit: &protocol.SessionUsageLimit{RunID: "run", ResetAt: &reset, AutoResume: true}}
	}
	const repo = "https://github.com/acme/atlas.git"
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "atlas", Name: "atlas", RemoteURL: "https://somebody:hunter2@github.com/acme/atlas.git"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w-here", ProjectID: "atlas"}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "here", WorkspaceID: "w-here", Status: protocol.SessionStatusIdle, LastSequence: 3}})
		hosts := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
		for _, h := range []RemoteHost{{ID: "host-1", Name: "Worker", ServerID: "srv-worker", Hub: true}, {ID: "far", Name: "Laptop"}} {
			h.Status, h.Fetched, h.Lost = RemoteOffline, s.Scope.Now(), s.Scope.Now()
			h.Projects = []protocol.Project{{ID: "p-" + h.ID, RemoteURL: repo}}
			h.Workspaces, h.Sessions = []protocol.Workspace{{ID: "w-" + h.ID, ProjectID: "p-" + h.ID}}, []protocol.SessionSnapshot{limited(h.ID)}
			hosts[h.ID] = h
		}
		s.RemoteSessions.Set(hosts)
		s.PhoneCopy.landed["far"] = true
		s.PhoneCopy.write()
	})
	app.Settle()
	listed := func() (out []string) {
		for _, e := range core.Untracked(s.Scope, func() []SessionEntry { return s.ProjectSessions("atlas") }) {
			out = append(out, string(e.Category())+" "+e.ID)
		}
		slices.Sort(out)
		return out
	}
	want := []string{"done here", "running far", "running host-1"}
	if got := listed(); !slices.Equal(got, want) {
		t.Fatalf("before the restart the project lists %v, want %v", got, want)
	}
	app.WaitUntil(10*time.Second, func() bool {
		l, ok := s.PhoneCopy.readList("entry")
		f, also := s.PhoneCopy.readList("far")
		return ok && also && len(l.Linked) == 1 && len(f.Sessions) == 1
	})
	if l, _ := s.PhoneCopy.readList("entry"); len(l.Projects) != 1 || l.Projects[0].RemoteURL != repo {
		t.Errorf("kept the projects %+v, want the address %s without a sign-in", l.Projects, repo)
	}

	entry.target.Store(nil)
	s, app = startKeepingPhone(t, dir, "entry", hosts...)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "error" && len(s.RemoteSessions.GetUntracked()["far"].Sessions) == 1
	})
	if got := listed(); !slices.Equal(got, want) {
		t.Errorf("after the restart the project lists %v, want %v", got, want)
	}
	if n := CountControl(core.Untracked(s.Scope, s.Control.Rows.Get))[ControlFailed]; n != 0 {
		t.Errorf("%d sessions that wait for a reset count as failed after the restart", n)
	}
}

// What was at work on a computer that is away is so after a restart too, and does not count as done. On the computer the phone starts with, the kept list never claims that.
func TestWorkOfAnAwayComputerOutlivesARestart(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	works := protocol.SessionSnapshot{ID: "works", WorkspaceID: "w", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn", CreatedAt: now, UpdatedAt: now}
	rests := protocol.SessionSnapshot{ID: "rests", WorkspaceID: "w", Status: protocol.SessionStatusIdle, CreatedAt: now, UpdatedAt: now}
	sessions := []protocol.SessionSnapshot{works, rests}
	kept := []protocol.SessionSnapshot{keepSession(&works), keepSession(&rests)}
	if got := kept[0].Status; got == protocol.SessionStatusRunning {
		t.Fatalf("the copy itself is %s", got)
	}
	k := &PhoneCopyState{dir: dir}
	if err := os.MkdirAll(k.hostDir("there"), 0o700); err != nil {
		t.Fatal(err)
	}
	k.put(filepath.Join(k.hostDir("there"), "list.json"), copiedList{Version: copiedVersion, Host: "there", At: now, Workspaces: []protocol.Workspace{{ID: "w"}}, Sessions: kept, Working: workingIDs(sessions),
		Linked: []copiedLinked{{ID: "far", Name: "Laptop", ServerID: "srv-far", At: now, Workspaces: []protocol.Workspace{{ID: "w"}}, Sessions: kept, Working: workingIDs(sessions)}}})
	gone := startSwitchedHost(t)
	s, app := startKeepingPhone(t, dir, "there", HostEntry{ID: "there", Name: "Studio", URL: "ws://" + gone.addr + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return len(s.RemoteSessions.GetUntracked()["far"].Sessions) == 2 })
	app.Settle()
	running := func(list []protocol.SessionSnapshot) (ids []string) {
		for _, a := range list {
			if CategoryOf(protocol.SessionHookState(a)) == SessionsRunning {
				ids = append(ids, a.ID)
			}
		}
		return ids
	}
	if got := running(s.RemoteSessions.GetUntracked()["far"].Sessions); !slices.Equal(got, []string{"works"}) {
		t.Errorf("at work on the computer that is away: %v, want works", got)
	}
	if got := running(s.Sessions.GetUntracked()); len(got) != 0 {
		t.Errorf("the kept list of the first computer claims work: %v", got)
	}
}
