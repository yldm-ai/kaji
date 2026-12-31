package state

import (
	"context"
	"net"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// tinydroidID is the ID every daemon gives its Tinydroid.
const tinydroidID = "tinydroid:default"

// simulatorCheck is how often a simulator that starts or shuts down is looked at.
const simulatorCheck = 2 * time.Second

// SimulatorsState is the simulators and emulators installed on the active host, which its remote desktop starts, shows and shuts down.
type SimulatorsState struct {
	rd   *RemoteDesktopState
	List *core.Signal[[]protocol.RemoteSimulator]
	// Loaded is false until the active host has answered, so that an empty List says nothing yet.
	Loaded *core.Signal[bool]

	client *client.Client
	// asked are what was last asked of simulators that are not there yet, by ID: whether to run.
	asked map[string]bool
	// show is the one to show once it runs.
	show string
	next func() bool
}

func newSimulatorsState(cx *core.Scope, rd *RemoteDesktopState) *SimulatorsState {
	return &SimulatorsState{rd: rd, List: core.NewSignalFunc(cx, []protocol.RemoteSimulator(nil), nil), Loaded: core.NewSignal(cx, false), asked: map[string]bool{}}
}

// Load reads the list from the active host.
func (s *SimulatorsState) Load() {
	s.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
		return cl.RemoteSimulators(ctx)
	}, func(error) {})
}

// Supported reports whether the active host's daemon knows about simulators (tracked).
func (s *SimulatorsState) Supported() bool {
	cl := s.rd.app.Client()
	return cl != nil && cl.ServerInfo().Features.RemoteSimulators
}

// None reports whether the active host said that it has no simulators (tracked).
func (s *SimulatorsState) None() bool { return s.Loaded.Get() && len(s.List.Get()) == 0 }

// UnsupportedReason says why sim cannot run on the active host, "" when it can or nobody knows (tracked). The app words the reasons it knows the code of, as the daemon's own words are English.
func (s *SimulatorsState) UnsupportedReason(cx *core.Scope, sim protocol.RemoteSimulator) string {
	if sim.State != protocol.RemoteSimulatorUnsupported {
		return ""
	}
	code := sim.ReasonCode
	if st := s.rd.Status.Get(); code == "" && sim.ID == tinydroidID && st != nil && st.OS == "darwin" {
		code = protocol.RemoteSimulatorNotOnMacOS // a daemon of an earlier version gives no code
	}
	switch code {
	case protocol.RemoteSimulatorNotOnMacOS:
		return locales.SettingsTinydroidMacOSUnsupported(cx)
	case protocol.RemoteSimulatorNeedsLinux:
		return locales.SettingsTinydroidNeedsLinux(cx)
	case protocol.RemoteSimulatorNoHostLock:
		return locales.SettingsTinydroidNoHostLock(cx)
	case protocol.RemoteSimulatorNoProgram:
		return locales.SettingsTinydroidNoProgram(cx)
	case protocol.RemoteSimulatorNoImage:
		return locales.SettingsTinydroidNoImage(cx)
	case protocol.RemoteSimulatorNoADB:
		return locales.SettingsTinydroidNoADB(cx)
	}
	return sim.Reason
}

// WebURL is the address of sim's own page, "" where it would lead nowhere: it is local to the computer the daemon runs on (tracked).
func (s *SimulatorsState) WebURL(sim protocol.RemoteSimulator) string {
	if !s.rd.app.LocalProviderHost() {
		return ""
	}
	return sim.WebURL
}

// ADBAddr is where adb reaches sim, "" where that would lead nowhere: a loopback address is local to the computer the daemon runs on (tracked).
func (s *SimulatorsState) ADBAddr(sim protocol.RemoteSimulator) string {
	if host, _, err := net.SplitHostPort(sim.ADBAddr); err == nil && loopbackName(host) && !s.rd.app.LocalProviderHost() {
		return ""
	}
	return sim.ADBAddr
}

// Open shows a simulator, starting it first if it does not run.
func (s *SimulatorsState) Open(sim protocol.RemoteSimulator) {
	if sim.State == protocol.RemoteSimulatorUnsupported {
		if why := core.Untracked(s.rd.app.Scope, func() string { return s.UnsupportedReason(s.rd.app.Scope, sim) }); why != "" {
			s.rd.app.NotifyError(why)
		}
		return
	}
	list := s.List.GetUntracked()
	// A connection that is new since the list was read must not forget what is asked over it.
	s.follow(s.rd.app.Client())
	s.show = sim.ID
	if sim.State == protocol.RemoteSimulatorOn {
		s.apply(list)
		return
	}
	s.set(protocol.RemoteSimulatorSetRequest{ID: sim.ID, On: true})
}

// ForDisplay returns the running simulator whose display ID matches displayID.
func (s *SimulatorsState) ForDisplay(displayID int) (protocol.RemoteSimulator, bool) {
	if displayID == 0 {
		return protocol.RemoteSimulator{}, false
	}
	for _, sim := range s.List.Get() {
		if sim.DisplayID == displayID {
			return sim, true
		}
	}
	return protocol.RemoteSimulator{}, false
}

// Tinydroid returns the Tinydroid simulator entry reported by the active host, if any.
func (s *SimulatorsState) Tinydroid() (protocol.RemoteSimulator, bool) {
	for _, sim := range s.List.Get() {
		if sim.ID == tinydroidID {
			return sim, true
		}
	}
	return protocol.RemoteSimulator{}, false
}

// ShutDown shuts a simulator down. foreign is the user's word that one Kaji did not start is meant too.
func (s *SimulatorsState) ShutDown(sim protocol.RemoteSimulator, foreign bool) {
	if s.show == sim.ID {
		s.show = ""
	}
	if sim.DisplayID != 0 && sim.DisplayID == s.rd.DisplayID.GetUntracked() {
		// Its picture is about to end.
		s.rd.ShowDisplay(0)
	}
	s.set(protocol.RemoteSimulatorSetRequest{ID: sim.ID, Foreign: foreign})
}

func (s *SimulatorsState) set(req protocol.RemoteSimulatorSetRequest) {
	s.follow(s.rd.app.Client())
	s.asked[req.ID] = req.On
	s.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
		return cl.SetRemoteSimulator(ctx, req)
	}, func(err error) {
		delete(s.asked, req.ID)
		if s.show == req.ID {
			s.show = ""
		}
		s.rd.app.NotifyError(s.rd.app.UserError(err))
	})
}

func (s *SimulatorsState) call(ask func(context.Context, *client.Client) ([]protocol.RemoteSimulator, error), failed func(error)) {
	cl := s.rd.app.Client()
	s.follow(cl)
	if cl == nil || !cl.ServerInfo().Features.RemoteSimulators {
		// A daemon without the feature has nothing to answer.
		s.Loaded.Set(cl != nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		list, err := ask(ctx, cl)
		s.rd.app.Scope.Post(func() {
			switch {
			case s.client != cl:
			case err != nil:
				s.Loaded.Set(true)
				failed(err)
			default:
				s.apply(list)
			}
		})
	}()
}

// follow forgets what was listed and asked over the connection before cl.
func (s *SimulatorsState) follow(cl *client.Client) {
	if cl == s.client {
		return
	}
	s.client, s.show = cl, ""
	clear(s.asked)
	s.reset()
}

// reset forgets what the host before listed.
func (s *SimulatorsState) reset() {
	s.List.Set(nil)
	s.Loaded.Set(false)
}

// apply takes a list from the host: it says what went wrong, shows what was asked for and looks again while something is under way.
func (s *SimulatorsState) apply(list []protocol.RemoteSimulator) {
	s.List.Set(list)
	s.Loaded.Set(true)
	busy := false
	for _, sim := range list {
		if sim.State == protocol.RemoteSimulatorStarting || sim.State == protocol.RemoteSimulatorStopping {
			busy = true
			continue
		}
		on := sim.State == protocol.RemoteSimulatorOn
		if want, ok := s.asked[sim.ID]; ok {
			delete(s.asked, sim.ID)
			if want != on && sim.Failed != "" {
				s.rd.app.NotifyError(sim.Name + ": " + sim.Failed)
			}
			// The picker lists the displays of the status.
			s.rd.RefreshStatus()
		}
		if s.show != sim.ID {
			continue
		}
		switch {
		case !on:
			s.show = ""
		case sim.DisplayID == 0:
			// It runs but has no picture yet.
			busy = true
		default:
			s.show = ""
			if s.rd.Open.GetUntracked() {
				s.rd.ShowDisplay(sim.DisplayID)
			}
		}
	}
	if s.next != nil {
		s.next()
		s.next = nil
	}
	if busy && s.rd.Open.GetUntracked() {
		// Armed in the app's scope, as the list that a simulator is picked from closes at once.
		s.rd.app.Scope.Run(func() { s.next = s.rd.app.Scope.AfterFunc(simulatorCheck, s.Load) })
	}
}
