package state

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteComputersCheck is how often the computers are asked again while their list shows, as remote control may be turned on at one of them meanwhile.
const remoteComputersCheck = 10 * time.Second

// RemoteComputerState is what stands between the user and a computer's screen.
type RemoteComputerState int

const (
	// RemoteComputerChecking has not answered yet.
	RemoteComputerChecking RemoteComputerState = iota
	RemoteComputerReady
	// RemoteComputerOff has remote control turned off, which the view offers to turn on.
	RemoteComputerOff
	// RemoteComputerNeedsGrant waits for its user to allow screen recording or input.
	RemoteComputerNeedsGrant
	// RemoteComputerUnknown is in reach but did not say, as one with an older daemon.
	RemoteComputerUnknown
	// RemoteComputerSimulators has no screen of its own but simulators to show, as a server with Tinydroid.
	RemoteComputerSimulators
	// RemoteComputerNoScreen is in reach and has neither a screen nor a simulator, as most servers.
	RemoteComputerNoScreen
	RemoteComputerOffline
)

// RemoteComputer is a computer of the fleet as the remote desktop lists it.
type RemoteComputer struct {
	// Key names the computer the same whichever daemon lists it, which Host.ID does not.
	Key     string
	Host    HostEntry
	Current bool
	State   RemoteComputerState
	// OS is its GOOS, "" while it is not known.
	OS string
	// Simulators says that it shows simulators alone, for want of a screen, also while remote control is off.
	Simulators bool
}

// Connectable reports whether the list offers c. One without a screen is in reach, and its page says what it lacks.
func (c RemoteComputer) Connectable() bool { return c.State != RemoteComputerOffline }

// remoteComputerAnswer is what a computer other than the active one said of its screen; status is nil when it did not.
type remoteComputerAnswer struct {
	status *protocol.RemoteDesktopStatus
	os     string
}

// RemoteComputersState is the computers whose screens the remote desktop can show. It shows that of the active host, so choosing another one makes that the active host.
type RemoteComputersState struct {
	rd *RemoteDesktopState
	// Choosing shows the list in place of a screen.
	Choosing *core.Signal[bool]

	// watching asks the computers while a list of them shows.
	watching *core.Signal[bool]
	answers  *core.Signal[map[string]remoteComputerAnswer]
	asking   map[string]bool
	next     func() bool
	// target is the computer the view waits for, arrived says that the app has turned to it, and from is the active host it turns away from.
	target  HostEntry
	arrived bool
	from    string
}

func newRemoteComputersState(cx *core.Scope, rd *RemoteDesktopState) *RemoteComputersState {
	c := &RemoteComputersState{rd: rd, Choosing: core.NewSignal(cx, false), watching: core.NewSignal(cx, false), answers: core.NewSignalFunc(cx, map[string]remoteComputerAnswer{}, nil), asking: map[string]bool{}}
	connected := ""
	cx.Effect(func() {
		id, status := rd.app.ActiveHostID.Get(), rd.app.ConnStatus.Get()
		lost := status != "connected" && id != "" && id == connected
		connected = ""
		if status == "connected" {
			connected = id
		}
		cx.Untrack(func() {
			if lost {
				rd.connectionLost()
			}
			c.followConnection(id, status)
		})
	})
	// A computer that comes in reach is asked at once.
	reachable := core.NewMemoFunc(cx, func() []string {
		if !c.watching.Get() {
			return nil
		}
		return c.reachable()
	}, slices.Equal)
	cx.Effect(func() {
		if len(reachable.Get()) > 0 {
			cx.Untrack(c.load)
		}
	})
	return c
}

// key names h the same whichever daemon lists it.
func (c *RemoteComputersState) key(h HostEntry) string {
	server := h.ServerID
	// Until it is connected, the info is that of the active host before it.
	if app := c.rd.app; server == "" && app.ConnStatus.Get() == "connected" && app.HostClient(h.ID) != nil {
		server = app.ServerInfo.Get().ServerID
	}
	return cmp.Or(server, c.rd.app.RemoteSessions.Get()[h.ID].ServerID, h.ID)
}

// reach is whether h, which is not the active host, answers on the way the app would go to it, and whether that is still being found out (tracked). A linked computer is judged by the daemon that leads there: the active host may have no way to it.
func (c *RemoteComputersState) reach(h HostEntry) (online, finding bool) {
	app := c.rd.app
	if h.Transport != protocol.SessionTransportVia {
		r, known := app.RemoteSessions.Get()[h.ID]
		return known && r.Status != RemoteOffline, !known && app.DialingHosts.Get()[h.ID]
	}
	links := app.entryLinks.Get()
	if h.Via == app.ActiveHostID.Get() {
		links = app.HubHosts.Get()
	}
	for _, l := range links {
		if cmp.Or(l.ServerID, l.ID) == h.ServerID {
			// A busy one is on and answers late.
			return l.Status == "online" || l.Status == "busy", l.Status == "unknown"
		}
	}
	return false, links == nil
}

// List is every computer the app knows, each once, and what is known of its screen (tracked). One that is saved twice, by its pairing and by its address, shows the way the app is connected by, or else one that answers.
func (c *RemoteComputersState) List() []RemoteComputer {
	app := c.rd.app
	active, answers := app.ActiveHostID.Get(), c.answers.Get()
	var out []RemoteComputer
	at := map[string]int{}
	add := func(item RemoteComputer) {
		i, again := at[item.Key]
		switch {
		case !again:
			at[item.Key] = len(out)
			out = append(out, item)
		case item.Current || !out[i].Current && out[i].State == RemoteComputerOffline && item.State != RemoteComputerOffline:
			out[i] = item
		}
	}
	for _, h := range app.Computers() {
		if h.ID == active {
			add(c.current(h))
			continue
		}
		key := c.key(h)
		answer, answered := answers[key]
		item := RemoteComputer{Key: key, Host: h, OS: answer.os}
		online, finding := c.reach(h)
		switch {
		case !online && !finding:
			item.State = RemoteComputerOffline
		case answered:
			item.State, item.Simulators = remoteComputerState(answer.status), onlySimulators(answer.status)
		}
		add(item)
	}
	// Those with nothing to show would hide the others in a fleet of servers.
	slices.SortStableFunc(out, func(a, b RemoteComputer) int {
		return cmp.Compare(remoteComputerRank(a.State), remoteComputerRank(b.State))
	})
	return out
}

func remoteComputerRank(s RemoteComputerState) int {
	switch s {
	case RemoteComputerNoScreen:
		return 1
	case RemoteComputerOffline:
		return 2
	}
	return 0
}

func (c *RemoteComputersState) current(h HostEntry) RemoteComputer {
	app := c.rd.app
	item := RemoteComputer{Key: c.key(h), Host: h, Current: true}
	switch app.ShownStatus() {
	case "connected":
		info := app.ServerInfo.Get()
		item.OS = info.OS
		if st := c.rd.Status.Get(); st != nil || !info.Features.RemoteDesktop {
			item.State, item.Simulators = remoteComputerState(st), onlySimulators(st)
		}
	case "connecting":
	default:
		item.State = RemoteComputerOffline
	}
	return item
}

// onlySimulators reports whether a computer without a screen has simulators to show.
func onlySimulators(st *protocol.RemoteDesktopStatus) bool {
	return st != nil && !st.Supported && (st.Simulators || slices.ContainsFunc(st.Displays, protocol.RemoteDisplay.IsDevice))
}

func remoteComputerState(st *protocol.RemoteDesktopStatus) RemoteComputerState {
	switch {
	case st == nil:
		return RemoteComputerUnknown
	case !st.Supported && !onlySimulators(st):
		return RemoteComputerNoScreen
	case !st.Enabled:
		return RemoteComputerOff
	case !st.Supported:
		return RemoteComputerSimulators
	case st.ScreenPermission == protocol.RemoteDesktopPermDenied || st.InputPermission == protocol.RemoteDesktopPermDenied:
		return RemoteComputerNeedsGrant
	}
	return RemoteComputerReady
}

// reachable are the computers besides the active one that can be asked (tracked).
func (c *RemoteComputersState) reachable() []string {
	app := c.rd.app
	active := app.ActiveHostID.Get()
	var out []string
	for _, h := range app.Computers() {
		if h.ID == active {
			continue
		}
		if online, _ := c.reach(h); online {
			out = append(out, h.ID)
		}
	}
	return out
}

// load asks every computer in reach for its screen.
func (c *RemoteComputersState) load() {
	app := c.rd.app
	app.Scope.Untrack(func() {
		reachable := c.reachable()
		for _, h := range app.Computers() {
			if slices.Contains(reachable, h.ID) {
				c.ask(c.key(h), h)
			}
		}
	})
}

// Watch asks the computers in reach now, and again and again until StopWatching.
func (c *RemoteComputersState) Watch() {
	c.StopWatching()
	c.watching.Set(true)
	c.rd.RefreshStatus()
	c.load()
	c.next = c.rd.app.Scope.AfterFunc(remoteComputersCheck, c.Watch)
}

// StopWatching ends Watch, as the list closes.
func (c *RemoteComputersState) StopWatching() {
	c.watching.Set(false)
	if c.next != nil {
		c.next()
		c.next = nil
	}
}

func (c *RemoteComputersState) ask(key string, h HostEntry) {
	if c.asking[key] {
		return
	}
	c.asking[key] = true
	app := c.rd.app
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
		defer cancel()
		var st protocol.RemoteDesktopStatus
		err := errNotConnected
		if h.Transport != protocol.SessionTransportVia {
			if cl := app.backgroundClient(h.ID); cl != nil {
				if st, err = cl.RemoteDesktopStatus(ctx); err != nil || st.OS == "" {
					st.OS = cl.ServerInfo().OS // A daemon older than the field.
				}
			}
		} else if cl := app.hostClient(h.Via); cl != nil {
			err = cl.RouteCall(ctx, h.ServerID, protocol.MsgRemoteDesktopStatusReq, nil, &st)
		}
		app.Scope.Post(func() {
			delete(c.asking, key)
			old, answered := c.answers.GetUntracked()[key]
			if err != nil && answered {
				return // What it said last is a better guess than nothing.
			}
			answer := remoteComputerAnswer{os: cmp.Or(st.OS, old.os)}
			if err == nil {
				answer.status = &st
			}
			c.answers.Update(func(all map[string]remoteComputerAnswer) map[string]remoteComputerAnswer {
				next := make(map[string]remoteComputerAnswer, len(all)+1)
				for k, v := range all {
					next[k] = v
				}
				next[key] = answer
				return next
			})
		})
	}()
}

// Choose shows the screen of h, making h the active host first.
func (c *RemoteComputersState) Choose(h HostEntry) {
	r, app := c.rd, c.rd.app
	c.Choosing.Set(false)
	if c.target.ID == "" && h.ID == app.ActiveHostID.GetUntracked() && app.HostClient(h.ID) != nil {
		if p := r.Phase.GetUntracked(); p == RemoteDesktopLive || p == RemoteDesktopStarting {
			return
		}
		r.Start()
		return
	}
	r.Stop()
	r.leaveComputer()
	c.from = app.ActiveHostID.GetUntracked()
	c.target, c.arrived = h, h.ID == c.from
	r.Phase.Set(RemoteDesktopStarting)
	app.switchHost(h, func() bool { return true })
}

// followConnection tells the view how the way to target goes. The connection itself comes to connected.
func (c *RemoteComputersState) followConnection(active, status string) {
	r := c.rd
	switch {
	case c.target.ID == "":
	case active != c.target.ID:
		if !c.arrived && active == c.from {
			return
		}
		// The app entered the fleet by another computer, or was sent to one before it got to this one. Nobody asked for the screen of that.
		name := c.target.Name
		c.target = HostEntry{}
		r.Phase.Set(RemoteDesktopEnded)
		r.EndReason.Set(locales.RemoteComputerAway(r.app.Scope, name))
	case status == "error":
		c.arrived = true
		r.Phase.Set(RemoteDesktopEnded)
		r.EndReason.Set(cmp.Or(r.app.ConnHelp.GetUntracked(), r.app.ConnError.GetUntracked()))
	default:
		c.arrived = true
		r.EndReason.Set("")
		r.Phase.Set(RemoteDesktopStarting)
	}
}

// connected starts the screen of the computer the view waits for once cl is the connection to it.
func (c *RemoteComputersState) connected(cl *client.Client) {
	if c.target.ID == "" || c.rd.app.HostClient(c.target.ID) != cl {
		return
	}
	c.target = HostEntry{}
	c.rd.Start()
}

// retry dials the computer the view waits for again, and reports whether there is one.
func (c *RemoteComputersState) retry() bool {
	if c.target.ID == "" || c.rd.app.HostClient(c.target.ID) != nil {
		c.target = HostEntry{}
		return false
	}
	c.Choose(c.target)
	return true
}

// leaveComputer forgets what belongs to the computer the view showed.
func (r *RemoteDesktopState) leaveComputer() {
	r.StopWatchingGrants()
	r.DisplayID.Set(0)
	r.Fit.Set(false)
	r.Private.Set(false)
	r.Frame.Set(core.ImageSource{})
	r.FrameSize.Set(core.Size{})
	r.Status.Set(nil)
	r.StatusErr.Set("")
	r.Sessions.Set(nil)
	r.EndReason.Set("")
	r.InputError.Set("")
	r.videoFailed = nil
	r.Windows.List.Set(nil)
	r.Windows.Known.Set(false)
	r.Simulators.reset()
	r.startTouch()
}
