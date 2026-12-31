//go:build !js && !ios && !android

package state

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nextOf is next for the next request of a type, whatever else the app asks for.
func (d *promptDaemon) nextOf(t *testing.T, kind string) protocol.SessionMessage {
	t.Helper()
	for {
		select {
		case sm := <-d.requests:
			if sm.Type == kind {
				return sm
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("the app sent no %s", kind)
		}
	}
}

// become makes host the active one, with the client the app has as the connection to it.
func (s *AppState) become(host string) {
	s.mu.Lock()
	s.clientHostID = host
	s.mu.Unlock()
	s.ActiveHostID.Set(host)
	s.ConnStatus.Set("connected")
}

// A question that cannot be sent stays as it is, and the app says why.
func TestAnAnswerWithoutAConnectionIsNotTaken(t *testing.T) {
	s, _, _ := newPromptTestState(t)
	s.ConnStatus = core.NewSignal(s.Scope, "connecting")
	s.QuestionAnswers = core.NewSignalFunc(s.Scope, map[string]QuestionAnswer{}, nil)
	s.QuestionDrafts = core.NewSignalFunc(s.Scope, map[string]map[string][]protocol.SessionAttachment{}, nil)
	s.mu.Lock()
	s.client = nil
	s.mu.Unlock()
	ag := protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q", SessionID: "se-1", Kind: QuestionKindPlan}}}
	s.Sessions.Set([]protocol.SessionSnapshot{ag})
	card := SlotCard{Kind: SlotQuestion, Session: ag, Question: ag.PendingQuestions[0]}
	for name, answer := range map[string]func() bool{"approve": func() bool { return s.ApproveCard(card, false) }, "deny": func() bool { return s.DenyCard(card) }} {
		s.Toasts.DismissAll()
		toasts := countToasts(s)
		if answer() {
			t.Errorf("%s: a computer without a connection took the answer", name)
		}
		if n := toasts(); n != 1 {
			t.Errorf("%s: the reason was given %d times, want 1", name, n)
		}
	}
}

// Paths of this computer stay here when another computer becomes the active one before there is a connection.
func TestOpenPathsStayOnThisComputer(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, app := startPairingPhone(t)
	app.Post(func() {
		s.opts.AutoStartLocal = true
		s.ActiveHostID.Set("local")
		s.OpenPaths([]string{folder})
		s.ActiveHostID.Set("studio")
	})
	app.Settle()
	d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	d.answerWith(d.nextOf(t, protocol.MsgFetchWorkspacesReq), []protocol.Workspace{{ID: "far", Cwd: folder}})
	d.answerWith(d.nextOf(t, protocol.MsgProjectListReq), []protocol.Project{})
	for range 20 {
		time.Sleep(10 * time.Millisecond)
		app.Settle()
		if got := s.SelectedWorkspaceID.GetUntracked(); got != "" {
			t.Fatalf("the path opened workspace %q of another computer", got)
		}
	}
}

// The log of the device shown before does not show under the next one, nor end its wait.
func TestALateDeviceLogIsDropped(t *testing.T) {
	s, app := startPairingPhone(t)
	d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	rd := s.RemoteDesktop
	open := func(id int) protocol.SessionMessage {
		app.Post(func() {
			rd.LogcatOpen.Set(false)
			rd.DisplayID.Set(id)
			rd.OpenLogcat()
		})
		app.Settle()
		return d.nextOf(t, protocol.MsgRemoteDeviceLogcatReq)
	}
	first, second := open(1), open(2)
	d.answerWith(first, protocol.RemoteDeviceLogcatResponse{Output: "first"})
	for range 20 {
		time.Sleep(10 * time.Millisecond)
		app.Settle()
		if rd.LogcatOutput.GetUntracked() != "" || !rd.LogcatLoading.GetUntracked() {
			t.Fatalf("shows %q, loading %v", rd.LogcatOutput.GetUntracked(), rd.LogcatLoading.GetUntracked())
		}
	}
	d.answerWith(second, protocol.RemoteDeviceLogcatResponse{Output: "second"})
	app.WaitUntil(5*time.Second, func() bool { return rd.LogcatOutput.GetUntracked() == "second" && !rd.LogcatLoading.GetUntracked() })
}

// The view that waits for a computer does not wait on when the app goes to a third one instead.
func TestTheScreenOfAComputerTheAppNeverGotTo(t *testing.T) {
	s, app := startPairingPhone(t)
	c := s.RemoteDesktop.Computers
	app.Post(func() {
		s.become("a")
		// No dial gets to show anything.
		s.shownDial = 1 << 40
		c.Choose(HostEntry{ID: "b", Name: "Laptop", URL: "ws://127.0.0.1:1"})
	})
	app.Settle()
	if got := s.RemoteDesktop.Phase.GetUntracked(); got != RemoteDesktopStarting {
		t.Fatalf("on the way the view is %q", got)
	}
	app.Post(func() { s.ConnStatus.Set("connecting") })
	app.Settle()
	if got := s.RemoteDesktop.Phase.GetUntracked(); got != RemoteDesktopStarting {
		t.Fatalf("before the app leaves the view is %q", got)
	}
	app.Post(func() { s.ActiveHostID.Set("c") })
	app.Settle()
	if got, why := s.RemoteDesktop.Phase.GetUntracked(), s.RemoteDesktop.EndReason.GetUntracked(); got != RemoteDesktopEnded || why == "" {
		t.Fatalf("the view is %q: %q", got, why)
	}
}

// What the computer refused is no reason for a connection that is lost, while why the app cannot reach a computer stays.
func TestALostConnectionTakesTheRefusalOfTheScreenAlong(t *testing.T) {
	s, app := startPairingPhone(t)
	rd := s.RemoteDesktop
	app.Post(func() {
		s.become("a")
		s.ConnStatus.Set("connected")
	})
	app.Settle()
	refuse := func() {
		rd.Open.Set(true)
		rd.Status.Set(&protocol.RemoteDesktopStatus{Supported: true, Enabled: true, ScreenPermission: protocol.RemoteDesktopPermDenied})
		rd.streamEnded("Screen Recording is not allowed", false)
	}
	app.Post(refuse)
	app.Settle()
	if got := rd.EndReason.GetUntracked(); got == "" {
		t.Fatal("the refusal is not said while the computer is connected")
	}
	app.Post(func() { s.ConnStatus.Set("connecting") })
	app.Settle()
	if got, st := rd.EndReason.GetUntracked(), rd.Status.GetUntracked(); got != "" || st != nil {
		t.Fatalf("after the connection was lost the page says %q, with the status %+v", got, st)
	}
	app.Post(func() { rd.streamEnded("Not connected", false) })
	app.Settle()
	app.Post(func() { s.ConnStatus.Set("error") })
	app.Settle()
	if got := rd.EndReason.GetUntracked(); got != "Not connected" {
		t.Fatalf("what is said of the lost connection became %q", got)
	}
}

// The matches name their computer by its place, so they do not outlast a change of the active one.
func TestChatMatchesGoWithTheirComputer(t *testing.T) {
	s, app := startPairingPhone(t)
	search := func(d *promptDaemon, session string) {
		t.Helper()
		app.Settle()
		d.answerWith(d.nextOf(t, protocol.MsgSessionSearchReq), protocol.SearchSessionsResponse{Matches: []protocol.ChatSearchMatch{{SessionID: session}}})
		// The archived ones are asked for next.
		d.answerWith(d.nextOf(t, protocol.MsgSessionSearchReq), protocol.SearchSessionsResponse{})
		app.WaitUntil(5*time.Second, func() bool {
			got := s.ChatSearchResults.GetUntracked()
			return len(got) == 1 && got[0].SessionID == session && !s.ChatSearching.GetUntracked()
		})
	}
	first := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	app.Post(func() { s.become("a") })
	app.Settle()
	app.Post(func() { s.SearchChats("invoice") })
	search(first, "on-a")

	app.Post(func() { s.ConnStatus.Set("connecting"); s.ActiveHostID.Set("b") })
	app.Settle()
	if got := s.ChatSearchResults.GetUntracked(); len(got) != 0 || s.ChatSearchQuery.GetUntracked() != "invoice" {
		t.Fatalf("%d matches of the computer before, for %q", len(got), s.ChatSearchQuery.GetUntracked())
	}
	second := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	app.Post(func() { s.become("b") })
	search(second, "on-b")
}

// The sessions of the hosts of one computer are not taken for those of the next, which are asked for at once.
func TestSessionRefsAreAskedForAgainOnAnotherComputer(t *testing.T) {
	s, app := startPairingPhone(t)
	hosts := func(id string) {
		app.Post(func() {
			s.HubHosts.Set([]protocol.ConnectedHost{{ID: id, ServerID: id, Status: "online"}})
			s.refreshRemoteSessionRefs()
		})
		app.Settle()
	}
	// The lists of the connected hosts are read by others too, without the archived sessions.
	asked := func(d *promptDaemon) protocol.SessionMessage {
		t.Helper()
		for {
			sm := d.nextOf(t, protocol.MsgHubRouteCallReq)
			var call struct {
				Data struct {
					IncludeArchived bool `json:"includeArchived"`
				} `json:"data"`
			}
			if err := json.Unmarshal(sm.Data, &call); err != nil {
				t.Fatal(err)
			}
			if call.Data.IncludeArchived {
				return sm
			}
		}
	}
	first := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	hosts("one")
	late := asked(first)
	second := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	hosts("two")
	ask := asked(second)
	first.answer(late, protocol.SessionSnapshot{}, "gone")
	second.answerWith(ask, []protocol.SessionSnapshot{{ID: "s"}})
	app.WaitUntil(5*time.Second, func() bool { return len(s.Chat.remoteRefs.hosts["two"].sessions) == 1 })
}

// The activity of a change request that is opened without a connection loads once there is one.
func TestPRActivityLoadsOnceConnected(t *testing.T) {
	s, app := startPairingPhone(t)
	app.Post(func() {
		s.ConnStatus.Set("connecting")
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/w"}})
		s.SelectedWorkspaceID.Set("w")
		s.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/w", IsGitRepo: true, PullRequest: &protocol.PullRequestInfo{Number: 7}})
		s.ActiveNav.Set(NavWorkspace)
		s.ActivePane.Set(PaneGit)
	})
	app.Settle()
	d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	app.Post(func() { s.ConnStatus.Set("connected") })
	app.Settle()
	d.nextOf(t, protocol.MsgForgePRTimelineReq)
	// Another connection takes the place of that one before it answers.
	d = connectPromptDaemon(t, s, protocol.ServerFeatures{})
	app.Post(func() { s.ConnGen.Update(func(n uint64) uint64 { return n + 1 }) })
	app.Settle()
	d.answerWith(d.nextOf(t, protocol.MsgForgePRTimelineReq), protocol.PRTimeline{})
	app.WaitUntil(5*time.Second, func() bool {
		return core.Untracked(s.Scope, s.ReviewNotes.PRTimeline) != nil && !s.ReviewNotes.PRLoading.GetUntracked()
	})
}

// A mirror that starts late leaves the sheet alone that the user has opened for another workspace.
func TestALateMirrorLeavesTheNextSheet(t *testing.T) {
	for _, refusal := range []string{"", "no space"} {
		s, app := startPairingPhone(t)
		d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
		m := s.Mirror
		app.Post(func() {
			s.become(localHostID)
			m.Open(MirrorSource{ServerID: "far", Workspace: protocol.Workspace{ID: "one"}})
		})
		app.Settle()
		d.answerWith(d.nextOf(t, protocol.MsgMirrorStartReq), protocol.MirrorSnapshot{TargetDir: "/one"})
		app.WaitUntil(5*time.Second, func() bool { return core.Untracked(s.Scope, m.CanStart) })
		app.Post(m.Start)
		app.Settle()
		started := d.nextOf(t, protocol.MsgMirrorStartReq)
		app.Post(func() {
			m.Close()
			m.Open(MirrorSource{ServerID: "far", Workspace: protocol.Workspace{ID: "two"}})
		})
		app.Settle()
		d.answer(started, protocol.SessionSnapshot{}, refusal)
		for range 20 {
			time.Sleep(10 * time.Millisecond)
			app.Settle()
			if src := m.Source.GetUntracked(); src == nil || src.Workspace.ID != "two" || m.Err.GetUntracked() != "" {
				t.Fatalf("refusal %q: the sheet shows %+v, %q", refusal, src, m.Err.GetUntracked())
			}
		}
	}
}

// A computer that has just dropped is not offline because the app turns to another one.
func TestLeavingAComputerInItsGrace(t *testing.T) {
	d, owner := startPairingDaemon(t)
	startTalk(t, owner)
	host := startSwitchedHost(t)
	host.target.Store(new(d.Addr()))
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	next := HostEntry{ID: "next", Name: "Laptop", URL: "ws://" + addr + "/ws"}
	s, app := startSavedPhone(t, "left", HostEntry{ID: "left", Name: "Studio", URL: "ws://" + host.addr + "/ws"}, next)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && len(s.Workspaces.GetUntracked()) > 0
	})
	host.target.Store(nil)
	s.Client().Drop()
	app.WaitUntil(10*time.Second, func() bool { return s.ConnStatus.GetUntracked() != "connected" })
	go s.ConnectHost(next)
	app.WaitUntil(10*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "next" })
	status := func() RemoteHostStatus { return s.RemoteSessions.GetUntracked()["left"].Status }
	if status() != RemoteStale {
		t.Fatalf("the computer the app left is %v", s.RemoteSessions.GetUntracked()["left"])
	}
	app.FastForward(regainGrace)
	app.WaitUntil(20*time.Second, func() bool { return status() == RemoteOffline })
}

// Why Tinydroid does not run is said in the app's language, and what only the daemon knows in its words.
func TestTinydroidReasonsAreTheApps(t *testing.T) {
	s, app := startPairingPhone(t)
	const words = "the daemon's words"
	for _, c := range []struct{ os, code, want string }{
		{"darwin", protocol.RemoteSimulatorNotOnMacOS, locales.SettingsTinydroidMacOSUnsupported(s.Scope)},
		{"windows", protocol.RemoteSimulatorNeedsLinux, locales.SettingsTinydroidNeedsLinux(s.Scope)},
		{"linux", protocol.RemoteSimulatorNoHostLock, locales.SettingsTinydroidNoHostLock(s.Scope)},
		{"linux", protocol.RemoteSimulatorNoProgram, locales.SettingsTinydroidNoProgram(s.Scope)},
		{"linux", protocol.RemoteSimulatorNoImage, locales.SettingsTinydroidNoImage(s.Scope)},
		{"linux", protocol.RemoteSimulatorNoADB, locales.SettingsTinydroidNoADB(s.Scope)},
		{"linux", "a code of a later daemon", words},
		// A daemon of an earlier version.
		{"darwin", "", locales.SettingsTinydroidMacOSUnsupported(s.Scope)},
		{"linux", "", words},
	} {
		app.Post(func() { s.RemoteDesktop.Status.Set(&protocol.RemoteDesktopStatus{OS: c.os}) })
		app.Settle()
		sim := protocol.RemoteSimulator{ID: tinydroidID, State: protocol.RemoteSimulatorUnsupported, Reason: words, ReasonCode: c.code}
		if got := core.Untracked(s.Scope, func() string { return s.RemoteDesktop.Simulators.UnsupportedReason(s.Scope, sim) }); got != c.want {
			t.Errorf("%s, code %q: %q", c.os, c.code, got)
		}
	}
}
