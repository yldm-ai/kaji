//go:build !js && !ios && !android

package state

import (
	"context"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sleepyLink is a way to a daemon whose connections go dead without a sign, as they do while a computer sleeps. Those made afterwards work.
type sleepyLink struct {
	url   string
	dials atomic.Int64
	mu    sync.Mutex
	conns []*atomic.Bool
	down  bool // connections made now are dead as well
}

func newSleepyLink(t *testing.T, d *server.Daemon) *sleepyLink {
	t.Helper()
	to, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	link := &sleepyLink{url: "ws://" + l.Addr().String() + "/ws"}
	pass := func(dst, src net.Conn, dead *atomic.Bool) {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if err != nil {
				_ = dst.Close()
				return
			}
			if !dead.Load() {
				_, _ = dst.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			near, err := l.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", to.Host)
			if err != nil {
				_ = near.Close()
				continue
			}
			dead := new(atomic.Bool)
			link.mu.Lock()
			dead.Store(link.down)
			link.conns = append(link.conns, dead)
			link.mu.Unlock()
			link.dials.Add(1)
			go pass(near, far, dead)
			go pass(far, near, dead)
		}
	}()
	return link
}

// setDown keeps the way dead for new connections too, until it is up again. Those made meanwhile stay dead.
func (l *sleepyLink) setDown(down bool) {
	l.mu.Lock()
	l.down = down
	l.mu.Unlock()
	if down {
		l.sleep()
	}
}

func (l *sleepyLink) sleep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, dead := range l.conns {
		dead.Store(true)
	}
}

// Connections that died while the computer slept are replaced seconds after it woke up, and those that live stay.
func TestDeadConnectionsAreReplacedAfterWake(t *testing.T) {
	d, _ := startPairingDaemon(t)
	shown, other := newSleepyLink(t, d), newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: shown.url}, HostEntry{ID: "other", Name: "Laptop", URL: other.url})
	connected := func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("other") }
	app.WaitUntil(20*time.Second, connected)

	for name, notice := range map[string]func(){
		"a wake":          app.SimulateSystemWake,
		"another network": func() { app.SetEnvironment(core.Environment{Network: &core.Network{Online: true, Expensive: true}}) },
		"the return to a phone's app": func() {
			app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
			app.SetEnvironment(core.Environment{})
		},
	} {
		a, b := shown.dials.Load(), other.dials.Load()
		notice()
		// Whatever the check of a living connection does, it has done once the daemon answered.
		time.Sleep(time.Second)
		if !connected() || shown.dials.Load() != a || other.dials.Load() != b {
			t.Fatalf("%s replaced living connections", name)
		}
	}

	shown.sleep()
	other.sleep()
	a, b := shown.dials.Load(), other.dials.Load()
	woke := time.Now()
	app.SimulateSystemWake()
	app.WaitUntil(15*time.Second, func() bool { return shown.dials.Load() > a && other.dials.Load() > b && connected() })
	took := time.Since(woke)
	t.Logf("back after %v", took.Round(time.Millisecond))
	if took > probeLimit {
		t.Errorf("the next connections waited for the end of the check: %v", took)
	}
}

// A phone can resume before its network watcher has changed from offline. It still probes the old connection and reconnects.
func TestPhoneResumesWhileNetworkStillReportsOffline(t *testing.T) {
	d, _ := startPairingDaemon(t)
	link := newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: link.url})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	before := link.dials.Load()
	link.sleep()
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground, Network: &core.Network{Online: false}})
	app.SetEnvironment(core.Environment{Network: &core.Network{Online: false}})
	app.WaitUntil(15*time.Second, func() bool { return link.dials.Load() > before && s.ConnStatus.GetUntracked() == "connected" })
}

// Computers that wait for their next try are dialed at once.
func TestWakeSkipsTheWaitForTheNextTry(t *testing.T) {
	shown, shownDials, _ := deafHost(t, "127.0.0.1:0")
	other, otherDials, _ := deafHost(t, "127.0.0.1:0")
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + shown + "/ws"}, HostEntry{ID: "other", Name: "Laptop", URL: "ws://" + other + "/ws"})
	waits := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.retrySeq == s.reconnectSeq
	}
	// The try after the fifth is at least five seconds away.
	app.WaitUntil(40*time.Second, func() bool { return shownDials.Load() >= 5 && otherDials.Load() >= 5 && waits() })
	a, b := shownDials.Load(), otherDials.Load()
	offline := core.Network{}
	app.SetEnvironment(core.Environment{Network: &offline})
	app.SimulateSystemWake()
	app.Settle()
	if !waits() {
		t.Fatal("dialed without a network")
	}
	app.SetEnvironment(core.Environment{Network: &core.Network{Online: true}})
	app.WaitUntil(3*time.Second, func() bool { return shownDials.Load() > a && otherDials.Load() > b })
}

// A silently dead connection replaced after minimize and reopen swaps in the fresh socket without ever dropping ConnStatus or flashing connecting/offline.
func TestSilentHotSwapAfterMinimizeNeverDropsConnStatus(t *testing.T) {
	d, _ := startPairingDaemon(t)
	link := newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: link.url})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })

	var dropped, shownDropped, unreachable atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				dropped.Store(true)
			}
			if s.ShownStatus() != "connected" {
				shownDropped.Store(true)
			}
			if s.Unreachable() {
				unreachable.Store(true)
			}
		})
	})
	app.Settle()

	beforeDials := link.dials.Load()
	beforeGen := s.ConnGen.GetUntracked()
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	link.sleep()
	app.FastForward(time.Hour)
	app.SetEnvironment(core.Environment{})
	app.WaitUntil(15*time.Second, func() bool {
		return link.dials.Load() > beforeDials && s.ConnGen.GetUntracked() > beforeGen && s.ConnStatus.GetUntracked() == "connected"
	})
	if dropped.Load() {
		t.Fatal("hot-swap dropped ConnStatus out of connected")
	}
	if shownDropped.Load() || unreachable.Load() {
		t.Fatal("hot-swap flashed connecting or offline")
	}
}

// A canvas on screen goes on after its connection was replaced without a sign: the daemon drew only for the connection before.
func TestCanvasGoesOnAfterSilentHotSwap(t *testing.T) {
	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Studio", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: made.Session.ID, Text: "Paint a small sunset with a swarm"}); err != nil {
		t.Fatal(err)
	}
	link := newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: link.url})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && len(s.Workspaces.GetUntracked()) > 0
	})
	var v *CanvasView
	app.Post(func() {
		s.SelectedWorkspaceID.Set(made.Workspace.ID)
		v = s.NewCanvasView(s.Scope)
	})
	app.WaitUntil(60*time.Second, func() bool { return v.Ready.GetUntracked() })

	gen := s.ConnGen.GetUntracked()
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	link.sleep()
	app.Settle()
	// Only the whole picture, which opens every watch, makes the view ready.
	app.Post(func() { v.Ready.Set(false) })
	app.SetEnvironment(core.Environment{})
	app.WaitUntil(15*time.Second, func() bool { return s.ConnGen.GetUntracked() > gen })
	app.WaitUntil(10*time.Second, func() bool { return v.Ready.GetUntracked() })
}

// A dial that was left hanging while the phone was suspended in the background is replaced immediately on reopen instead of waiting for the 10-second connect timeout.
func TestFrozenBackgroundDialRedialsImmediatelyOnReopen(t *testing.T) {
	d, _ := startPairingDaemon(t)
	to, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })

	var dials atomic.Int64
	hangNext := new(atomic.Bool)
	hung := make(chan struct{}, 1)
	releaseHung := make(chan struct{})
	t.Cleanup(func() { close(releaseHung) })

	go func() {
		for {
			near, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			if hangNext.CompareAndSwap(true, false) {
				select {
				case hung <- struct{}{}:
				default:
				}
				go func(c net.Conn) {
					<-releaseHung
					_ = c.Close()
				}(near)
				continue
			}
			far, err := net.Dial("tcp", to.Host)
			if err != nil {
				_ = near.Close()
				continue
			}
			pass := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						_ = dst.Close()
						return
					}
					if _, err := dst.Write(buf[:n]); err != nil {
						_ = src.Close()
						return
					}
				}
			}
			go pass(near, far)
			go pass(far, near)
		}
	}()

	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + l.Addr().String() + "/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })

	var flashed atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			if s.ShownStatus() != "connected" || s.Unreachable() {
				flashed.Store(true)
			}
		})
	})
	app.Settle()

	genBefore := s.ConnGen.GetUntracked()
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Settle()
	hangNext.Store(true)
	s.Client().Drop()
	select {
	case <-hung:
	case <-time.After(5 * time.Second):
		t.Fatal("background dial never entered hanging state")
	}

	reopened := time.Now()
	app.SetEnvironment(core.Environment{})
	app.WaitUntil(3*time.Second, func() bool {
		return s.ConnGen.GetUntracked() > genBefore && s.ConnStatus.GetUntracked() == "connected"
	})
	if took := time.Since(reopened); took > 3*time.Second {
		t.Fatalf("reopen waited for frozen background dial: %v", took)
	}
	if flashed.Load() {
		t.Fatal("frozen background dial flashed connecting or offline on reopen")
	}
}

// A page, a tunnel and the remote desktop each open a connection beside that of the client. They get one as well when the client itself goes on over a connection that the app dialed beside a dead one.
func TestAReplacedConnectionLetsOthersBeOpened(t *testing.T) {
	d, _ := startPairingDaemon(t)
	shown, other := newSleepyLink(t, d), newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: shown.url}, HostEntry{ID: "other", Name: "Laptop", URL: other.url})
	connected := func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("other") }
	app.WaitUntil(20*time.Second, connected)
	first := map[string]*client.Client{"shown": s.hostClient("shown"), "other": s.hostClient("other")}

	shown.sleep()
	other.sleep()
	app.SimulateSystemWake()
	for id, old := range first {
		app.WaitUntil(15*time.Second, func() bool { cl := s.hostClient(id); return cl != nil && cl != old && connected() })
		for range 2 {
			beside := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop, Dialer: s.hostClient(id).OpenTransport}, client.EventHandlers{})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			if err := beside.Connect(ctx); err != nil {
				t.Errorf("%s: a connection beside the replaced one: %v", id, err)
			}
			_ = beside.Close()
			cancel()
		}
		app.Settle()
		if !connected() {
			t.Fatalf("%s: closing it took the client's own connection along", id)
		}
	}
}
