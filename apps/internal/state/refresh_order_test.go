//go:build !js && !ios && !android

package state

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The app applies the lists of a refresh once the last request of it is answered. What the daemon pushes until then is newer than the lists and stays.
func TestARefreshKeepsWhatWasPushedWhileItWaited(t *testing.T) {
	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Site", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	doomed, err := owner.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: made.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	later := func(text string) {
		t.Helper()
		if _, err := owner.SendLater(t.Context(), protocol.LaterAddRequest{SessionID: made.Session.ID, Text: text, SendAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	later("Run the tests")

	var hold, held atomic.Bool
	release := make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()
	link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
		if up && sm.Type == protocol.MsgDaemonConfigGetReq && hold.Load() {
			held.Store(true)
			<-release
		}
		return false
	})
	s, app := startPairingPhone(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: link})
	app.WaitUntil(20*time.Second, func() bool { return len(s.Sessions.GetUntracked()) == 2 })
	hold.Store(true)
	var done atomic.Bool
	s.RefreshAllThen(func() { done.Store(true) })
	app.WaitUntil(10*time.Second, held.Load)

	label, err := owner.SaveLabel(t.Context(), protocol.WorkspaceLabel{Name: "backend", Color: "red"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := owner.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: t.TempDir(), Name: "billing"})
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := owner.CreateSchedule(t.Context(), protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "steps", Cwd: made.Workspace.Cwd, Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	later("Read the log")
	if err := owner.DeleteSession(t.Context(), doomed.ID); err != nil {
		t.Fatal(err)
	}
	lost := func() (out []string) {
		if !slices.ContainsFunc(s.Labels.GetUntracked(), func(l protocol.WorkspaceLabel) bool { return l.ID == label.ID }) {
			out = append(out, "the label")
		}
		if !slices.ContainsFunc(s.Projects.GetUntracked(), func(p protocol.Project) bool { return p.ID == project.ID }) {
			out = append(out, "the project")
		}
		if !slices.ContainsFunc(s.Schedules.GetUntracked(), func(sc protocol.Schedule) bool { return sc.ID == schedule.ID }) {
			out = append(out, "the schedule")
		}
		sessions := s.Sessions.GetUntracked()
		if !slices.ContainsFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.ID == made.Session.ID && len(a.LaterMessages) == 2 }) {
			out = append(out, "the second waiting message")
		}
		if slices.ContainsFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.ID == doomed.ID }) {
			out = append(out, "the deletion of a session")
		}
		return out
	}
	app.WaitUntil(20*time.Second, func() bool { return len(lost()) == 0 })
	if done.Load() {
		t.Fatal("the refresh did not wait")
	}
	letGo()
	app.WaitUntil(20*time.Second, done.Load)
	app.Post(func() {
		if got := lost(); len(got) > 0 {
			t.Errorf("the refresh took away %q", got)
		}
	})
	app.Settle()
}

// The list of connected hosts is applied once the requests after it are answered, and a host can come online until then.
func TestAPushedHostStaysWhileTheListsAreRead(t *testing.T) {
	d, _ := startPairingDaemon(t)
	var hold, held atomic.Bool
	release := make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()
	link := lossyLink(t, d, func(up bool, sm protocol.SessionMessage) bool {
		if up && sm.Type == protocol.MsgSpeechStatusReq && hold.Load() {
			held.Store(true)
			<-release
		}
		return false
	})
	s, app := startPairingPhone(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: link})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	// The refresh that comes with the connection would read the lists after the push below, when it is late.
	app.WaitUntil(20*time.Second, func() bool { return s.hubRefreshed > 0 })
	hold.Store(true)
	s.RefreshTunnelsAndHub()
	app.WaitUntil(10*time.Second, held.Load)
	s.handleHostExtEvent(protocol.SessionMessage{Type: protocol.MsgHubHostsChanged, Data: []byte(`[{"id":"studio"}]`)})
	app.WaitUntil(10*time.Second, func() bool { return len(s.HubHosts.GetUntracked()) == 1 })
	// Applied together with the hosts, it tells when the lists are in.
	app.Post(func() { s.PushDevices.Set([]protocol.PushDevice{{Token: "old"}}) })
	app.Settle()
	letGo()
	app.WaitUntil(20*time.Second, func() bool { return len(s.PushDevices.GetUntracked()) == 0 })
	if n := len(s.HubHosts.GetUntracked()); n != 1 {
		t.Errorf("the older list left %d of 1 connected hosts", n)
	}
}

// Removing a push address refreshes the lists while the refresh of adding it may still wait for an answer.
func TestAnOlderRefreshKeepsTheListsOfALaterOne(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Tunnels = core.NewSignalFunc(s.Scope, []protocol.TunnelStatus(nil), nil)
	s.PushDevices = core.NewSignalFunc(s.Scope, []protocol.PushDevice{{Token: "before"}}, nil)
	s.SpeechStatus = core.NewSignalFunc(s.Scope, protocol.SpeechStatus{}, nil)
	s.Skills = core.NewSignalFunc(s.Scope, []protocol.AgentSkill(nil), nil)
	s.dialed = core.NewSignal(s.Scope, HostEntry{})
	// Most of these requests have no data to decode.
	next := func() protocol.SessionMessage {
		t.Helper()
		select {
		case req := <-d.requests:
			return req
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was asked")
			return protocol.SessionMessage{}
		}
	}
	// finish answers a refresh from its first request on, and returns once its lists are posted.
	finish := func(req protocol.SessionMessage, devices []protocol.PushDevice) {
		t.Helper()
		for {
			switch req.Type {
			case protocol.MsgPushListReq:
				d.answerWith(req, devices)
			case protocol.MsgSpeechStatusReq:
				d.answerWith(req, protocol.SpeechStatus{})
			default:
				d.answerWith(req, []string{})
			}
			if req.Type == protocol.MsgSkillListReq {
				break
			}
			req = next()
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			q.mu.Lock()
			posted := len(q.fns) > 0
			q.mu.Unlock()
			if posted {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the lists were not applied")
			}
		}
		q.drain()
	}
	q.drain()
	s.refreshTunnelsAndHub()
	older := next()
	s.refreshTunnelsAndHub()
	finish(next(), nil)
	if n := len(s.PushDevices.GetUntracked()); n != 0 {
		t.Fatalf("%d addresses are left after the later refresh", n)
	}
	finish(older, []protocol.PushDevice{{Token: "removed"}})
	if n := len(s.PushDevices.GetUntracked()); n != 0 {
		t.Error("the older refresh brought the removed address back")
	}
}

// The computer that the active one is reached through can say that another one came online while the rest of the lists is read.
func TestAPushedLinkStaysWhileTheListsAreRead(t *testing.T) {
	s, entry, q := newPromptTestState(t)
	way := s.Client()
	d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
	s.hostExt.bg = map[string]*backgroundHost{"entry": {host: HostEntry{ID: "entry"}, cancel: func() {}, cli: way}}
	s.Tunnels = core.NewSignalFunc(s.Scope, []protocol.TunnelStatus(nil), nil)
	s.PushDevices = core.NewSignalFunc(s.Scope, []protocol.PushDevice(nil), nil)
	s.SpeechStatus = core.NewSignalFunc(s.Scope, protocol.SpeechStatus{}, nil)
	s.Skills = core.NewSignalFunc(s.Scope, []protocol.AgentSkill(nil), nil)
	s.entryLinks = core.NewSignalFunc(s.Scope, []protocol.ConnectedHost(nil), nil)
	s.carried = core.NewSignalFunc(s.Scope, []linkedHost(nil), nil)
	s.dialed = core.NewSignal(s.Scope, HostEntry{ID: "cloud", Transport: protocol.SessionTransportVia, Via: "entry"})
	s.ActiveHostID.Set("cloud")
	// push is what the background session does with a list that host sends by itself.
	push := func(host, status string) {
		s.pushEntryLinks(host, []protocol.ConnectedHost{{ID: "studio", ServerID: "kaji-studio", Status: status}})
	}
	// read answers a refresh with a link that is offline, and calls late once the entry has said so.
	read := func(late func()) string {
		t.Helper()
		s.PushDevices.Set([]protocol.PushDevice{{Token: "before"}})
		s.refreshTunnelsAndHub()
		for {
			select {
			case req := <-entry.requests:
				entry.answerWith(req, []protocol.ConnectedHost{{ID: "studio", ServerID: "kaji-studio", Status: "offline"}})
			case req := <-d.requests:
				switch req.Type {
				case protocol.MsgPushListReq:
					late()
					d.answerWith(req, []protocol.PushDevice{})
				case protocol.MsgSpeechStatusReq:
					d.answerWith(req, protocol.SpeechStatus{})
				default:
					d.answerWith(req, []string{})
				}
				if req.Type != protocol.MsgSkillListReq {
					continue
				}
				q.drainUntil(t, "the lists", func() bool { return len(s.PushDevices.GetUntracked()) == 0 })
				if links := s.entryLinks.GetUntracked(); len(links) == 1 {
					return links[0].Status
				}
				return "unknown"
			case <-time.After(5 * time.Second):
				t.Fatal("the refresh stopped")
			}
		}
	}
	// What another computer says about its own links is no news of these.
	if got := read(func() { push("elsewhere", "online") }); got != "offline" {
		t.Fatalf("the refresh left the computer %s", got)
	}
	if got := read(func() { push("entry", "online") }); got != "online" {
		t.Errorf("the older list left the computer %s", got)
	}
}
