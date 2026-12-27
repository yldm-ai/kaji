//go:build !js

package server

import (
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// silentProxy passes connections on to a daemon until it is silenced. They then stay open and bring nothing, as with a computer that froze.
type silentProxy struct {
	ln     net.Listener
	silent chan struct{}

	mu    sync.Mutex
	conns []net.Conn
}

func newSilentProxy(t *testing.T, addr string) *silentProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &silentProxy{ln: ln, silent: make(chan struct{})}
	t.Cleanup(p.cut)
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", addr)
			if err != nil {
				_ = in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go p.pass(in, out)
			go p.pass(out, in)
		}
	}()
	return p
}

func (p *silentProxy) pass(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		select {
		case <-p.silent:
			_, _ = io.Copy(io.Discard, src)
			return
		default:
		}
		if n > 0 {
			_, _ = dst.Write(buf[:n])
		}
		if err != nil {
			_ = dst.Close()
			return
		}
	}
}

func (p *silentProxy) url() string { return "ws://" + p.ln.Addr().String() + "/ws" }

// cut ends the connections and lets no new one in.
func (p *silentProxy) cut() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
}

// startSilentHost starts a control center and a host behind a proxy, with a session on the host that is done and registered as a task, so that a digest and a status ask the host for everything they can.
func startSilentHost(t *testing.T) (center *Daemon, p *silentProxy, session string) {
	t.Helper()
	center, cl, _ := startControlCenter(t, "[host.offline]")
	host := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	p = newSilentProxy(t, host.Addr())
	ch, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "alpha", URL: p.url()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "alpha to be watched", func() bool {
		center.control.mu.Lock()
		defer center.control.mu.Unlock()
		h := center.control.hosts[ch.ID]
		return h != nil && h.cli != nil && h.ready
	})
	session = runTurn(t, host, "hello")
	waitTask(t, center, session, "the task of the host", hasStatus(protocol.TaskDone))
	if _, err := center.control.saveTask(store.ControlTask{Key: "T-1", ServerID: host.ServerID(), HostName: "alpha", SessionID: session, State: protocol.HookStateDone, RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return center, p, session
}

// checkHostsAgree compares what the parts of a digest or a status say about each host.
func checkHostsAgree(t *testing.T, what string, online map[string]bool, l *protocol.ControlLedger) {
	t.Helper()
	if l == nil || len(l.Hosts) != len(online) {
		t.Fatalf("%s: ledger %+v, want the hosts %v", what, l, online)
	}
	for _, h := range l.Hosts {
		if want, ok := online[h.Name]; !ok || h.Online != want {
			t.Errorf("%s: the ledger says online=%t of %q, the hosts are %v", what, h.Online, h.Name, online)
		}
	}
	for _, r := range l.Tasks {
		if want, ok := online[r.HostName]; !ok || r.HostOffline == want {
			t.Errorf("%s: task %s says offline=%t of %q, the hosts are %v", what, r.ID, r.HostOffline, r.HostName, online)
		}
	}
}

func digestHosts(d protocol.ControlDigest) map[string]bool {
	online := map[string]bool{}
	for _, h := range d.Hosts {
		online[h.Name] = h.Online
	}
	return online
}

// A host that is connected but silent costs one wait and not one for each question, so the answer comes before the client gives up after 15 seconds.
func TestSilentHostHoldsUpADigestOnce(t *testing.T) {
	center, p, _ := startSilentHost(t)
	close(p.silent)
	var wg sync.WaitGroup
	wg.Go(func() {
		start := time.Now()
		d := center.control.digest(t.Context())
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("the digest took %s", took)
		}
		checkHostsAgree(t, "digest", digestHosts(d), d.TaskLedger)
	})
	wg.Go(func() {
		start := time.Now()
		st := center.control.readStatus(t.Context(), true, center.control.inboxRecords())
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("the status took %s", took)
		}
		online := map[string]bool{}
		for _, h := range st.Hosts {
			online[h.Name] = h.Online
		}
		checkHostsAgree(t, "status", online, st.TaskLedger)
	})
	wg.Wait()
}

// A host whose link is lost while the digest waits for it is offline in all parts of the digest.
func TestHostLostDuringADigestIsOfflineEverywhere(t *testing.T) {
	center, p, session := startSilentHost(t)
	close(p.silent)
	time.AfterFunc(time.Second, p.cut)
	d := center.control.digest(t.Context())
	online := digestHosts(d)
	if online["alpha"] {
		t.Fatalf("alpha is online: %+v", d.Hosts)
	}
	checkHostsAgree(t, "digest", online, d.TaskLedger)
	if len(d.Sessions) != 1 || d.Sessions[0].SessionID != session || !d.Sessions[0].HostOffline || !strings.Contains(d.Sessions[0].Summary, "host is offline") || d.Sessions[0].TaskKey != "T-1" {
		t.Errorf("sessions = %+v", d.Sessions)
	}
}

// The ledger follows the links by itself. Whatever it has heard so far, its hosts are those of the control center, in the same order and state.
func TestLedgerHostsAreThoseOfTheCenter(t *testing.T) {
	b := newFilterBench(t, "[session.question]")
	check := func(what string, online bool, wantError string) {
		t.Helper()
		d := b.c.digest(t.Context())
		checkHostsAgree(t, what, digestHosts(d), d.TaskLedger)
		if len(d.TaskLedger.Hosts) != 2 {
			t.Fatalf("%s: %+v", what, d.TaskLedger.Hosts)
		}
		if h := d.TaskLedger.Hosts[1]; h.HostID != "h" || h.ServerID != "srv-h" || h.Online != online || h.Error != wantError {
			t.Errorf("%s: %+v", what, h)
		}
	}
	ledger := func(online bool, reason string) {
		b.d.tasks.syncMu.Lock()
		defer b.d.tasks.syncMu.Unlock()
		b.d.tasks.hosts["h"] = &taskLedgerHost{TaskHost: protocol.TaskHost{HostID: "h", ServerID: "srv-h", Name: "alpha", Online: online, Error: reason}}
	}
	check("a host that the ledger has not heard of", true, "")
	ledger(false, "connection refused")
	check("a host that is back", true, "")
	ledger(true, "its task records cannot be read: timeout")
	check("records that cannot be read", true, "its task records cannot be read: timeout")
	b.c.mu.Lock()
	b.h.online, b.h.cli, b.h.err = false, nil, "connection reset"
	b.c.mu.Unlock()
	check("a host that was lost", false, "connection reset")
}
