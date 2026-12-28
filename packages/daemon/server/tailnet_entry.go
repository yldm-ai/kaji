//go:build !js

package server

import (
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// tailnetEntry lets paired devices in at the Tailscale addresses of this computer while the daemon itself listens on the loopback interface only, which is the default. The user turns it off with tailnet_entry: false in config.yaml. It takes the connections that are encrypted to the daemon's key and nothing else.
//
// Note: what else was weighed is in .agents/notes/implemented/bug-fix/2026-12-28-tailscale-works-off-wifi.md.
type tailnetEntry struct {
	d *Daemon
	// sealed is Daemon.handleNoiseWS, which leads back here by way of the requests of a client.
	sealed func(http.ResponseWriter, *http.Request, connMeta)

	mu            sync.Mutex
	ready, closed bool
	open          map[string]*entryListener // by the address asked for
	failed        map[string]string         // the last error, so that the log has it once
}

type entryListener struct {
	addr string
	srv  *http.Server
}

func (e *tailnetEntry) start() {
	e.mu.Lock()
	e.ready = true
	e.mu.Unlock()
	e.sync()
}

func (e *tailnetEntry) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	for _, l := range e.open {
		_ = l.srv.Close()
	}
	e.open = nil
}

// addresses are those that are open.
func (e *tailnetEntry) addresses() []string {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, l := range e.open {
		out = append(out, l.addr)
	}
	slices.Sort(out)
	return out
}

// sync opens and closes the entry. It is called again and again: the config can change, Tailscale may start after the daemon, and a daemon being replaced still holds the port.
func (e *tailnetEntry) sync() {
	if e == nil {
		return
	}
	wanted := e.wanted()
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready || e.closed {
		return
	}
	changed := false
	for addr, l := range e.open {
		if !slices.Contains(wanted, addr) {
			_ = l.srv.Close()
			delete(e.open, addr)
			changed = true
		}
	}
	maps.DeleteFunc(e.failed, func(addr, _ string) bool { return !slices.Contains(wanted, addr) })
	for _, addr := range wanted {
		if e.open[addr] != nil {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if e.failed[addr] != err.Error() {
				e.d.logger().Warn("entry on Tailscale: listen failed; trying again", "addr", addr, "error", err)
			}
			if e.failed == nil {
				e.failed = map[string]string{}
			}
			e.failed[addr] = err.Error()
			continue
		}
		delete(e.failed, addr)
		l := &entryListener{addr: ln.Addr().String(), srv: &http.Server{Handler: e.handler(), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}}
		if e.open == nil {
			e.open = map[string]*entryListener{}
		}
		e.open[addr] = l
		changed = true
		go func() { _ = l.srv.Serve(ln) }()
		e.d.logger().Info("paired devices can enter over Tailscale", "addr", l.addr)
	}
	if changed && e.d.conn != nil {
		e.d.conn.fleet.Wake()
	}
}

func (e *tailnetEntry) wanted() []string {
	if !e.d.cfgMgr.Config().TailnetEntryOn() || e.d.opts.StudioPractice {
		return nil
	}
	if t := e.d.opts.Fleet; t != nil && t.EntryListen != nil {
		return t.EntryListen()
	}
	// Apps look for a daemon on Tailscale at the default port only. One with another port is not the only one of its computer.
	host, port, err := net.SplitHostPort(e.d.listenAddr)
	if err != nil || port != protocol.DefaultDaemonPort {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err != nil || !ip.Unmap().IsLoopback() {
		return nil
	}
	var out []string
	for _, ip := range systemTailscaleAddrs() {
		out = append(out, net.JoinHostPort(ip.String(), port))
	}
	return out
}

func (e *tailnetEntry) handler() http.Handler {
	anyPeer := e.d.opts.Fleet != nil && e.d.opts.Fleet.EntryListen != nil
	mux := http.NewServeMux()
	mux.HandleFunc(protocol.SealedPath, func(w http.ResponseWriter, r *http.Request) {
		// Some systems also take packets for this address from other networks.
		if !anyPeer && directClientMeta(r.RemoteAddr).transport != protocol.SessionTransportTailscale {
			http.Error(w, "only over Tailscale", http.StatusForbidden)
			return
		}
		e.sealed(w, r, connMeta{transport: protocol.SessionTransportTailscale, remoteAddr: r.RemoteAddr})
	})
	return mux
}

// systemTailscaleAddrs are the IPv4 addresses that the Tailscale app of this computer has. Internet providers give out addresses of the same range, so the interface has to be Tailscale's by its name or its IPv6 address.
func systemTailscaleAddrs() []netip.Addr {
	ifaces, _ := net.Interfaces()
	var out []netip.Addr
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		out = append(out, tailscaleAddrsOf(i.Name, addrs)...)
	}
	return out
}

func tailscaleAddrsOf(name string, addrs []net.Addr) []netip.Addr {
	its := strings.HasPrefix(strings.ToLower(name), "tailscale")
	var v4 []netip.Addr
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		switch ip := p.Addr().Unmap(); {
		case tailscaleV4.Contains(ip):
			v4 = append(v4, ip)
		case tailscaleV6.Contains(ip):
			its = true
		}
	}
	if !its {
		return nil
	}
	return v4
}
