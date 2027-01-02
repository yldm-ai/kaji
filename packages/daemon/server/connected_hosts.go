//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/nettunnel"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// connectedHostsState groups the daemon's connection-level subsystems: the connected-clients notifier, persistent host links with routed sessions, and the TCP network tunnel.
type connectedHostsState struct {
	links   *hub.LinkManager
	fleet   *hub.Fleet
	net     *nettunnel.Service
	tailnet *tailnet.Node

	// entry passes the clients of this daemon on to the other hosts.
	entry fleetEntry

	placer     *placement.Placer
	stopPlacer context.CancelFunc
	waker      hostWaker
	// lastPlaced is the last decision of placeKeyed.
	lastPlaced atomic.Pointer[protocol.PlacementDecision]

	notifyMu    sync.Mutex
	notifyTimer *time.Timer

	// placeNews takes what the control computer says about work it places for this daemon: a *placementNews by idempotency key.
	placeNews sync.Map
	// asks is the work that this daemon, as the control computer, places for others.
	asks placeAsks

	routesMu sync.Mutex
	routes   map[string]*hostRoute
}

type hostRoute struct {
	id        string
	hostID    string
	owner     *wsClient
	transport relay.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	// credential is what this daemon presents to the host, for the hello of a session that brings none.
	credential string
	// limit is what the owner of the route may do, here and there.
	limit sessionPermissions
	// limited says that the hello has to limit the session.
	limited bool
	// out carries owner frames to the destination in arrival order; one writer goroutine drains it.
	out chan protocol.HostRouteFrame
}

// routeOutboundFrames bounds the frames buffered per route before the owner's read loop waits for the destination.
const routeOutboundFrames = 256

var tailscaleV4 = netip.MustParsePrefix("100.64.0.0/10")
var tailscaleV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// directClientMeta classifies a direct WebSocket peer as local (loopback), tailscale (CGNAT / Tailscale ULA), or direct.
func directClientMeta(remoteAddr string) connMeta {
	meta := connMeta{transport: protocol.SessionTransportDirect, remoteAddr: remoteAddr}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return meta
	}
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		meta.transport = protocol.SessionTransportLocal
	case tailscaleV4.Contains(addr) || tailscaleV6.Contains(addr):
		meta.transport = protocol.SessionTransportTailscale
	}
	return meta
}

func (d *Daemon) startConnectedHosts() {
	d.conn = &connectedHostsState{
		net:    nettunnel.NewService(nettunnel.Options{}),
		routes: make(map[string]*hostRoute),
	}
	d.conn.links = hub.NewLinkManager(d.store, d.cfgMgr.ServerID(), func() {
		d.broadcastHostsChanged()
		d.mirrorHostsChanged()
		d.control.hostsChanged()
		d.tasks.hostsChanged()
		d.conn.fleet.Wake()
		d.nodeCreds.Wake()
		d.sessions.HostsOnline(d.conn.links.Online())
	})
	d.conn.links.SetSelfName(d.ownName)
	d.conn.fleet = d.newFleet()
	d.role.Store(d.conn.fleet)
	d.startMirrors()
	d.conn.links.SetStanding(func(h protocol.ConnectedHost) bool { return d.conn.fleet.Standing(h) || d.mirrorsFrom(h.ID) })
	if err := d.conn.fleet.Load(d.cfgMgr.Config().ControlCenter.Enabled && d.sharesHosts()); err != nil {
		d.logger().Error("read which computer is the control computer", "error", err)
	}
	// Sessions of other computers hold locks too, so it needs the links, and before a computer connects and asks for one.
	d.startLocks()
	d.conn.links.Sync()
	// Before the fleet starts, which tells the others where this node is.
	if !d.opts.StudioPractice {
		// Never serve the daemon's ordinary HTTP mux or passwordless WebSocket over the private network. The control pages ask everyone on it for a token.
		mux := http.NewServeMux()
		mux.Handle("/", d.pages.tailnetHandler())
		mux.HandleFunc("/relay/ws", func(w http.ResponseWriter, r *http.Request) {
			d.handleNoiseWS(w, r, connMeta{transport: protocol.SessionTransportTailscale, remoteAddr: r.RemoteAddr})
		})
		node := tailnet.New(filepath.Join(d.cfgMgr.HomeDir(), "tailnet"), "kaji-host", mux)
		d.conn.tailnet = node
		go func() {
			if err := node.Resume(); err != nil {
				d.logger().Warn("resume Tailscale", "error", err)
			}
		}()
	}
	d.conn.fleet.Start()
	d.control.start()
	d.tasks.hostsChanged()
	d.tasks.start()
	d.mcp.SetRemoteHosts(mcpRemoteHosts{d: d})
	d.sessions.SetHostID(d.cfgMgr.ServerID())
	d.sessions.SetBranchFetcher(d.fetchSwarmBranch)
	d.mcp.SetPlacer(func(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		req.CreatedBy = protocol.ProvenanceMCPSession
		req.OpenRepos = !mcp.CallerIsLimited(ctx)
		if err := d.holdAgentWork(ctx, req); err != nil {
			return protocol.CreateWorkspaceResponse{}, err
		}
		return d.placeWorkspace(ctx, nil, req)
	})
	d.sessions.SetRemoteSessions(mcpRemoteHosts{d: d})
	d.mcp.ResumeSwarms()
	d.tunnels.OnChange(func(e protocol.TunnelExposure) {
		d.broadcastSessionEvent(protocol.MsgTunnelExposureChanged, e)
	})
}

// mcpRemoteHosts adapts host links to the MCP orchestration tools.
type mcpRemoteHosts struct{ d *Daemon }

func (m mcpRemoteHosts) ListHosts() ([]protocol.ConnectedHost, error) { return m.d.listHosts() }
func (m mcpRemoteHosts) AllHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	list, err := m.d.fleetHosts()
	if err != nil || mcp.CallerIsLimited(ctx) {
		list, err = m.d.listHosts()
	}
	// A session gets to see no credentials.
	return hostsFor(0, list), err
}
func (m mcpRemoteHosts) IsLocal(serverID string) bool { return m.d.conn.links.IsLocal(serverID) }
func (m mcpRemoteHosts) Call(ctx context.Context, serverID, msgType string, req, out any) error {
	return withoutTokens(m.call(ctx, serverID, msgType, req, out))
}
func (m mcpRemoteHosts) call(ctx context.Context, serverID, msgType string, req, out any) error {
	if mcp.CallerIsLimited(ctx) {
		if p := mcp.PrincipalFrom(ctx); p != nil {
			perms := newSessionPermissions(p.Permissions)
			h, ok := m.d.conn.links.Resolve(serverID)
			if !ok {
				return fmt.Errorf("%w: %s", hub.ErrHostNotConnected, serverID)
			}
			if perms.mayStartWork() {
				if err := m.d.wakeForWork(ctx, h, msgType); err != nil {
					return err
				}
				m.d.openReposOf(ctx, h.ID, msgType, req)
			}
			if !perms.isOwner() {
				cli, err := m.d.limitedSession(ctx, h, perms, false)
				if err != nil {
					return err
				}
				return cli.Call(ctx, msgType, req, out)
			}
		}
		return m.d.conn.links.Call(ctx, serverID, msgType, req, out)
	}
	if h, ok := m.d.conn.links.Resolve(serverID); ok {
		if err := m.d.wakeForWork(ctx, h, msgType); err != nil {
			return err
		}
		m.d.openReposOf(ctx, h.ID, msgType, req)
	}
	reported := m.d.conn.links.HasReport()
	h, err := m.d.entryHost(serverID)
	if errors.Is(err, protocol.ErrHostNotFound) && !m.d.isControl() && !(reported && m.d.conn.links.HasReport()) {
		// After a start, or while the control computer is away, nobody knows its hosts here. That is no reason to give up on one.
		return fmt.Errorf("%w: %s; the control computer has not said yet which computers there are", hub.ErrHostNotConnected, serverID)
	}
	if err != nil {
		return err
	}
	return m.d.onTheWay(ctx, h, false, func(ctx context.Context, cli *client.Client) error {
		return cli.Call(ctx, msgType, req, out)
	}, func(ctx context.Context, cli *client.Client) error {
		return cli.RouteCall(ctx, h.ServerID, msgType, req, out)
	})
}

// urlQuery finds the query of an address in the text of an error.
var urlQuery = regexp.MustCompile(`((?:wss?|https?)://[^\s"?]+)\?[^\s"]*`)

// tokenlessError is an error for a session, which gets to see no credentials.
type tokenlessError struct {
	error
	text string
}

func (e tokenlessError) Error() string { return e.text }
func (e tokenlessError) Unwrap() error { return e.error }

// withoutTokens takes the query out of the addresses in err: it can hold a token of the proxy in front of a host.
func withoutTokens(err error) error {
	if err == nil {
		return nil
	}
	if text := urlQuery.ReplaceAllString(err.Error(), "$1"); text != err.Error() {
		return tokenlessError{err, text}
	}
	return err
}

func (m mcpRemoteHosts) ImportProject(ctx context.Context, serverID, remoteURL string) (string, error) {
	res, err := m.d.importProjectOn(ctx, serverID, remoteURL)
	return res.Project.ID, withoutTokens(err)
}

func (d *Daemon) stopConnectedHosts() {
	if d.conn == nil {
		return
	}
	if d.conn.stopPlacer != nil {
		d.conn.stopPlacer()
	}
	if d.conn.tailnet != nil {
		d.conn.tailnet.Close()
	}
	d.mcp.Close()
	d.conn.entry.close()
	d.conn.fleet.Close()
	d.conn.links.Close()
	d.conn.net.Close()
	d.conn.notifyMu.Lock()
	if d.conn.notifyTimer != nil {
		d.conn.notifyTimer.Stop()
	}
	d.conn.notifyMu.Unlock()
}

// sendEvent pushes one session event to a single client.
func (d *Daemon) sendEvent(c *wsClient, eventType string, data any) {
	envBytes, err := marshalSessionEvent(eventType, data)
	if err != nil {
		return
	}
	c.enqueue(websocket.MessageText, envBytes)
}

// --- Connected clients ---

func (c *wsClient) internal() bool {
	return c.clientType == protocol.ClientCLI || c.clientType == protocol.ClientMCP
}

func (c *wsClient) summary(current *wsClient) protocol.ConnectedClient {
	c.mu.Lock()
	defer c.mu.Unlock()
	cc := protocol.ConnectedClient{
		SessionID:        c.id,
		ClientID:         c.clientID,
		ClientType:       c.clientType,
		AppVersion:       c.appVersion,
		PrincipalID:      c.principalID,
		PrincipalName:    c.principalName,
		Transport:        c.meta.transport,
		RemoteAddr:       c.meta.remoteAddr,
		Permissions:      c.perms.list(),
		ConnectedAt:      c.connectedAt,
		IsCurrentSession: c == current,
	}
	if c.meta.clientInfo != nil {
		cc.Name = strings.TrimSpace(c.meta.clientInfo.Name)
		cc.Platform = c.meta.clientInfo.Platform
	}
	cc.ViaHostLink = cc.ClientType == protocol.ClientCLI && cc.Name == "Kaji host link"
	return cc
}

// connectedClientsSnapshot lists authenticated sessions ordered current first, then oldest first. CLI and MCP sessions are hidden unless includeInternal, except the current session and host links.
func (d *Daemon) connectedClientsSnapshot(current *wsClient, includeInternal bool) protocol.ConnectedClientsSnapshot {
	list := d.clientsSnapshot()
	out := protocol.ConnectedClientsSnapshot{Sessions: make([]protocol.ConnectedClient, 0, len(list))}
	for _, c := range list {
		if !c.isAuthenticated() {
			continue
		}
		s := c.summary(current)
		if (s.ClientType == protocol.ClientCLI || s.ClientType == protocol.ClientMCP) && !includeInternal && !s.IsCurrentSession && !s.ViaHostLink {
			continue
		}
		out.Sessions = append(out.Sessions, s)
	}
	sort.Slice(out.Sessions, func(i, j int) bool {
		a, b := out.Sessions[i], out.Sessions[j]
		if a.IsCurrentSession != b.IsCurrentSession {
			return a.IsCurrentSession
		}
		return a.ConnectedAt.Before(b.ConnectedAt)
	})
	return out
}

// notifyClientsChanged pushes daemon.clients.changed (debounced 100ms) to every observing client, each with its own current-session flag.
func (d *Daemon) notifyClientsChanged() {
	if d.conn == nil {
		return
	}
	d.conn.notifyMu.Lock()
	defer d.conn.notifyMu.Unlock()
	if d.conn.notifyTimer != nil {
		return
	}
	d.conn.notifyTimer = time.AfterFunc(100*time.Millisecond, func() {
		d.conn.notifyMu.Lock()
		d.conn.notifyTimer = nil
		d.conn.notifyMu.Unlock()
		d.flushClientsChanged()
	})
}

type flushObserver struct {
	client          *wsClient
	includeInternal bool
	entryIdx        int
}

type flushBaseEntry struct {
	client   *wsClient
	summary  protocol.ConnectedClient
	perms    sessionPermissions
	internal bool
	obsIdx   int
}

type byteRange struct {
	off int
	end int
}

type clientsFlushScratch struct {
	observers  []flushObserver
	entries    []flushBaseEntry
	normalSpan []byteRange
	curSpan    []byteRange
	normalRaw  []jsontext.Value
	pubRaw     []jsontext.Value
	pubIdx     []int
	curRaw     []jsontext.Value
}

var clientsFlushPool = sync.Pool{
	New: func() any {
		return &clientsFlushScratch{}
	},
}

func encodeClientsChangedFrame(frameBuf *wireJSONBuf, estSize int, first jsontext.Value, hasFirst bool, part1, part2 []jsontext.Value) []byte {
	frameBuf.resetFor(estSize)
	buf := &frameBuf.buf
	buf.WriteString(`{"type":"session","payload":{"type":"`)
	buf.WriteString(protocol.MsgDaemonClientsChanged)
	buf.WriteString(`","data":{"sessions":[`)
	firstValue := true
	appendValue := func(v jsontext.Value) {
		if !firstValue {
			buf.WriteByte(',')
		}
		buf.Write(v)
		firstValue = false
	}
	if hasFirst {
		appendValue(first)
	}
	for _, v := range part1 {
		appendValue(v)
	}
	for _, v := range part2 {
		appendValue(v)
	}
	buf.WriteString(`]}}}`)
	return frameBuf.cloneBytes()
}

// flushClientsChanged computes the sorted authenticated session list once and projects per-observer snapshots without O(M*N) locking or sorting.
func (d *Daemon) flushClientsChanged() {
	list := d.clientsSnapshot()
	if len(list) == 0 {
		return
	}

	sc := clientsFlushPool.Get().(*clientsFlushScratch)
	observers := sc.observers[:0]
	entries := sc.entries[:0]
	hasHiddenInternal := false

	// Single lock per client collects both observer subscriptions and authenticated client summaries
	// without allocating per-client []protocol.DaemonPermission slices.
	for _, c := range list {
		c.mu.Lock()
		observe := c.clientsSub
		includeInternal := c.clientsSubAll
		authed := c.authenticated
		if !authed && !observe {
			c.mu.Unlock()
			continue
		}
		obsIdx := -1
		if observe {
			obsIdx = len(observers)
			observers = append(observers, flushObserver{
				client:          c,
				includeInternal: includeInternal,
				entryIdx:        -1,
			})
		}
		if authed {
			cc := protocol.ConnectedClient{
				SessionID:     c.id,
				ClientID:      c.clientID,
				ClientType:    c.clientType,
				AppVersion:    c.appVersion,
				PrincipalID:   c.principalID,
				PrincipalName: c.principalName,
				Transport:     c.meta.transport,
				RemoteAddr:    c.meta.remoteAddr,
				ConnectedAt:   c.connectedAt,
			}
			if c.meta.clientInfo != nil {
				cc.Name = strings.TrimSpace(c.meta.clientInfo.Name)
				cc.Platform = c.meta.clientInfo.Platform
			}
			cc.ViaHostLink = cc.ClientType == protocol.ClientCLI && cc.Name == "Kaji host link"
			internal := cc.ClientType == protocol.ClientCLI || cc.ClientType == protocol.ClientMCP
			if internal && !cc.ViaHostLink {
				hasHiddenInternal = true
			}
			entries = append(entries, flushBaseEntry{
				client:   c,
				summary:  cc,
				perms:    c.perms,
				internal: internal,
				obsIdx:   obsIdx,
			})
		}
		c.mu.Unlock()
	}

	defer func() {
		clear(observers)
		clear(entries)
		clear(sc.normalRaw)
		clear(sc.pubRaw)
		clear(sc.curRaw)
		sc.observers = observers[:0]
		sc.entries = entries[:0]
		sc.normalSpan = sc.normalSpan[:0]
		sc.curSpan = sc.curSpan[:0]
		sc.normalRaw = sc.normalRaw[:0]
		sc.pubRaw = sc.pubRaw[:0]
		sc.pubIdx = sc.pubIdx[:0]
		sc.curRaw = sc.curRaw[:0]
		clientsFlushPool.Put(sc)
	}()

	if len(observers) == 0 {
		return
	}

	slices.SortFunc(entries, func(a, b flushBaseEntry) int {
		return a.summary.ConnectedAt.Compare(b.summary.ConnectedAt)
	})
	for i := range entries {
		if oi := entries[i].obsIdx; oi >= 0 {
			observers[oi].entryIdx = i
		}
	}

	// Pre-marshal every ConnectedClient (and each observer's isCurrentSession:true variant)
	// into one pooled bytes.Buffer via go-json-experiment/json without per-entry allocations.
	itemBuf := getWireJSONBuf()
	defer putWireJSONBuf(itemBuf)
	itemBuf.resetFor((len(entries) + len(observers)) * 384)

	normalSpan := sc.normalSpan[:0]
	if cap(normalSpan) < len(entries) {
		normalSpan = make([]byteRange, 0, len(entries))
	}
	curSpan := sc.curSpan[:0]
	if cap(curSpan) < len(entries) {
		curSpan = make([]byteRange, len(entries))
	} else {
		curSpan = curSpan[:len(entries)]
		clear(curSpan)
	}
	totalNormalBytes := 0
	for i := range entries {
		s := &entries[i].summary
		s.Permissions = entries[i].perms.cachedList()
		off, end, _ := itemBuf.encodeValue(s)
		normalSpan = append(normalSpan, byteRange{off: off, end: end})
		totalNormalBytes += end - off + 1
		if entries[i].obsIdx >= 0 {
			s.IsCurrentSession = true
			cOff, cEnd, _ := itemBuf.encodeValue(s)
			curSpan[i] = byteRange{off: cOff, end: cEnd}
			s.IsCurrentSession = false
		}
		s.Permissions = nil
	}
	sc.normalSpan = normalSpan
	sc.curSpan = curSpan

	itemBytes := itemBuf.buf.Bytes()
	normalRaw := sc.normalRaw[:0]
	if cap(normalRaw) < len(entries) {
		normalRaw = make([]jsontext.Value, 0, len(entries))
	}
	curRaw := sc.curRaw[:0]
	if cap(curRaw) < len(entries) {
		curRaw = make([]jsontext.Value, len(entries))
	} else {
		curRaw = curRaw[:len(entries)]
	}
	pubRaw := sc.pubRaw[:0]
	pubIdx := sc.pubIdx[:0]
	if hasHiddenInternal {
		if cap(pubRaw) < len(entries) {
			pubRaw = make([]jsontext.Value, 0, len(entries))
		}
		if cap(pubIdx) < len(entries) {
			pubIdx = make([]int, len(entries))
		} else {
			pubIdx = pubIdx[:len(entries)]
		}
	}
	for i, sp := range normalSpan {
		v := jsontext.Value(itemBytes[sp.off:sp.end])
		normalRaw = append(normalRaw, v)
		if cs := curSpan[i]; cs.end > cs.off {
			curRaw[i] = jsontext.Value(itemBytes[cs.off:cs.end])
		} else {
			curRaw[i] = nil
		}
		if hasHiddenInternal {
			if entries[i].internal && !entries[i].summary.ViaHostLink {
				pubIdx[i] = -1
			} else {
				pubIdx[i] = len(pubRaw)
				pubRaw = append(pubRaw, v)
			}
		}
	}
	sc.normalRaw = normalRaw
	sc.curRaw = curRaw
	sc.pubRaw = pubRaw
	sc.pubIdx = pubIdx

	frameBuf := getWireJSONBuf()
	defer putWireJSONBuf(frameBuf)
	estFrameBytes := totalNormalBytes + 128

	var sharedAllFrame, sharedPubFrame []byte
	for _, obs := range observers {
		curIdx := obs.entryIdx
		useAll := obs.includeInternal || !hasHiddenInternal

		if curIdx < 0 {
			if useAll {
				if sharedAllFrame == nil {
					sharedAllFrame = encodeClientsChangedFrame(frameBuf, estFrameBytes, nil, false, normalRaw, nil)
				}
				obs.client.enqueue(websocket.MessageText, sharedAllFrame)
			} else {
				if sharedPubFrame == nil {
					sharedPubFrame = encodeClientsChangedFrame(frameBuf, estFrameBytes, nil, false, pubRaw, nil)
				}
				obs.client.enqueue(websocket.MessageText, sharedPubFrame)
			}
			continue
		}

		var part1, part2 []jsontext.Value
		if useAll {
			part1 = normalRaw[:curIdx]
			part2 = normalRaw[curIdx+1:]
		} else if pIdx := pubIdx[curIdx]; pIdx >= 0 {
			part1 = pubRaw[:pIdx]
			part2 = pubRaw[pIdx+1:]
		} else {
			part1 = pubRaw
		}
		frame := encodeClientsChangedFrame(frameBuf, estFrameBytes, curRaw[curIdx], true, part1, part2)
		obs.client.enqueue(websocket.MessageText, frame)
	}
}

func (d *Daemon) disconnectClients(current *wsClient, req protocol.DisconnectClientRequest) (int, error) {
	if req.SessionID == "" && req.ClientID == "" {
		return 0, errors.New("sessionId or clientId is required")
	}
	d.mu.RLock()
	var targets []*wsClient
	for _, c := range d.clients {
		c.mu.Lock()
		match := (req.SessionID != "" && c.id == req.SessionID) || (req.ClientID != "" && c.clientID == req.ClientID)
		c.mu.Unlock()
		if match {
			targets = append(targets, c)
		}
	}
	d.mu.RUnlock()
	for _, c := range targets {
		if c == current {
			return 0, errors.New("cannot disconnect the current session")
		}
		if current != nil && !current.permissions().covers(c.permissions().list()) {
			return 0, errors.New("cannot disconnect a session with permissions this session does not hold")
		}
	}
	if len(targets) == 0 {
		return 0, errors.New("session not found")
	}
	for _, c := range targets {
		// Tunnels opened with this session's tickets go with it.
		d.conn.net.RevokeOwner(netTunnelOwner(c))
		_ = c.transport.Close(websocket.StatusPolicyViolation, "disconnected by host")
	}
	return len(targets), nil
}

// --- Hosts ---

func (d *Daemon) listHosts() ([]protocol.ConnectedHost, error) {
	list, err := d.hub.ListHosts()
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []protocol.ConnectedHost{}
	}
	return d.conn.links.Overlay(list), nil
}

// hostsFor is list as a session with perms may see it. How this daemon signs in to its hosts is only for sessions with daemon.manage. The others use the hosts through it (fleet_entry.go).
func hostsFor(perms sessionPermissions, list []protocol.ConnectedHost) []protocol.ConnectedHost {
	if perms.has(protocol.PermDaemonManage) {
		return list
	}
	out := slices.Clone(list)
	for i := range out {
		h := &out[i]
		h.AuthToken, h.URL = "", protocol.URLWithoutPassword(anytls.Redact(h.URL))
		// The query of a WebSocket or HTTP address can hold a token of the proxy in front of the host.
		if at := strings.IndexByte(h.URL, '?'); at >= 0 && (strings.HasPrefix(h.URL, "ws") || strings.HasPrefix(h.URL, "http")) {
			h.Error = strings.ReplaceAll(h.Error, h.URL[at:], "")
			h.Name = strings.ReplaceAll(h.Name, h.URL[at:], "")
			h.URL = h.URL[:at]
		}
	}
	return out
}

func (d *Daemon) sendHost(client *wsClient, respType, reqID string, h protocol.ConnectedHost, err error) {
	d.sendSessionReply(client, respType, reqID, hostsFor(client.permissions(), []protocol.ConnectedHost{h})[0], err)
}

func (d *Daemon) sendHosts(client *wsClient, respType, reqID string, list []protocol.ConnectedHost, err error) {
	d.sendSessionReply(client, respType, reqID, hostsFor(client.permissions(), list), err)
}

func (d *Daemon) broadcastHostsChanged() {
	list, err := d.fleetHosts()
	if err != nil {
		return
	}
	all := d.clientsSnapshot()
	if len(all) == 0 {
		return
	}
	outMask := outboundPermMask(protocol.MsgHubHostsChanged)
	var manageFrame, redactedFrame []byte
	for _, c := range all {
		perms := c.permissions()
		if !perms.allowsMask(outMask) {
			continue
		}
		if perms.has(protocol.PermDaemonManage) {
			if manageFrame == nil {
				if manageFrame, err = marshalSessionEvent(protocol.MsgHubHostsChanged, list); err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, manageFrame)
		} else {
			if redactedFrame == nil {
				if redactedFrame, err = marshalSessionEvent(protocol.MsgHubHostsChanged, hostsFor(perms, list)); err != nil {
					return
				}
			}
			c.enqueue(websocket.MessageText, redactedFrame)
		}
	}
}

// --- Routed sessions ---

func (d *Daemon) openRoute(ctx context.Context, owner *wsClient, req protocol.HostRouteOpenRequest) (protocol.HostRouteOpenResponse, error) {
	if owner.viaLink() && !d.isControl() {
		// Only the control computer passes on what another daemon passes to it.
		return protocol.HostRouteOpenResponse{}, errors.New("routes cannot be opened from a host link")
	}
	h, err := d.entryHost(req.HostID)
	if err != nil {
		return protocol.HostRouteOpenResponse{}, err
	}
	// Routes only go to hosts whose link is up, i.e. whose serverId passed the pinning, self and duplicate checks.
	limit := owner.permissions()
	transport, err := d.openHost(ctx, h, owner.viaLink(), req.Limited || !limit.isOwner())
	if err != nil {
		return protocol.HostRouteOpenResponse{}, err
	}
	rctx, cancel := context.WithCancel(context.Background())
	rt := &hostRoute{id: "route-" + uuid.NewString()[:12], hostID: h.ID, owner: owner, transport: transport, ctx: rctx, cancel: cancel, credential: h.AuthToken, limit: limit, limited: req.Limited, out: make(chan protocol.HostRouteFrame, routeOutboundFrames)}
	d.conn.routesMu.Lock()
	d.conn.routes[rt.id] = rt
	d.conn.routesMu.Unlock()
	owner.mu.Lock()
	gone := owner.closed
	owner.mu.Unlock()
	if gone {
		// Its routes were closed before this one was there.
		d.closeClientRoutes(owner)
		return protocol.HostRouteOpenResponse{}, errors.New("the client disconnected")
	}
	if owner.permissions() != limit {
		// Its routes were ended for that before this one was there.
		_ = d.closeRoute(owner, rt.id)
		return protocol.HostRouteOpenResponse{}, errors.New("the rights of this device changed; try again")
	}
	go d.pumpRoute(rctx, rt)
	go d.writeRoute(rt)
	return protocol.HostRouteOpenResponse{RouteID: rt.id, HostID: h.ID, ServerID: h.ServerID}, nil
}

func (d *Daemon) pumpRoute(ctx context.Context, rt *hostRoute) {
	reason := "route closed"
	defer func() {
		d.conn.routesMu.Lock()
		_, live := d.conn.routes[rt.id]
		delete(d.conn.routes, rt.id)
		d.conn.routesMu.Unlock()
		// Releases writeRoute, and the owner's read loop when it waits for room in the queue.
		rt.cancel()
		_ = rt.transport.Close(websocket.StatusNormalClosure, "route closed")
		if live {
			d.sendEvent(rt.owner, protocol.MsgHubRouteClosed, protocol.HostRouteCloseRequest{RouteID: rt.id, Reason: reason})
		}
	}()
	// A host without a password takes the connection for its own user's until the hello, and tells it what happens in every session.
	answered := rt.limit.isOwner()
	for {
		// A host that sends faster than the owner takes it, as a busy terminal does, waits here. A full send queue would end the owner's connection to every computer.
		for rt.owner.bufBytes.Load() >= protocol.MaxOutboundBufferBytes/2 || len(rt.owner.sendCh) >= canvasSendBacklog {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		mt, data, err := rt.transport.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				reason = err.Error()
			}
			return
		}
		if !answered {
			if mt == websocket.MessageBinary || !answersHello(data) {
				continue
			}
			answered = true
		}
		frame := protocol.HostRouteFrame{RouteID: rt.id}
		if mt == websocket.MessageBinary {
			frame.IsBin = true
			frame.Binary = data
		} else {
			frame.Text = string(data)
		}
		d.sendEvent(rt.owner, protocol.MsgHubRouteFrame, frame)
	}
}

// answersHello reports whether a daemon sent frame in answer to a hello. Only such an answer is a status.
func answersHello(frame []byte) bool {
	var env struct {
		Type protocol.EnvelopeType `json:"type"`
	}
	return unmarshalWireJSON(frame, &env) == nil && env.Type == protocol.EnvelopeStatus
}

func (d *Daemon) routeFor(owner *wsClient, routeID string) (*hostRoute, error) {
	d.conn.routesMu.Lock()
	rt := d.conn.routes[routeID]
	d.conn.routesMu.Unlock()
	if rt == nil || rt.owner != owner {
		return nil, fmt.Errorf("route %q not found", routeID)
	}
	return rt, nil
}

// enqueueRouteFrame queues one owner frame for its route. The owner's read loop calls it directly (not on a per-message goroutine) so frames reach the destination in the order they were sent; it waits while the route's buffer is full.
func (d *Daemon) enqueueRouteFrame(owner *wsClient, sm protocol.SessionMessage) {
	var f protocol.HostRouteFrame
	if err := unmarshalWireJSON(sm.Data, &f); err != nil {
		return
	}
	rt, err := d.routeFor(owner, f.RouteID)
	if err != nil {
		d.sendEvent(owner, protocol.MsgHubRouteClosed, protocol.HostRouteCloseRequest{RouteID: f.RouteID, Reason: err.Error()})
		return
	}
	select {
	case rt.out <- f:
	case <-rt.ctx.Done():
	}
}

// writeRoute drains a route's outbound queue in order; a failed write closes the transport, which ends pumpRoute and reports hub.route.closed.
func (d *Daemon) writeRoute(rt *hostRoute) {
	hello, openRepos := true, false
	for {
		select {
		case <-rt.ctx.Done():
			return
		case f := <-rt.out:
			if hello && !rt.limit.isOwner() {
				text, err := limitHello(f.Text, rt.limit)
				if f.IsBin || err != nil {
					d.logger().Warn("refused a routed session", "host", rt.hostID, "error", err)
					_ = rt.transport.Close(websocket.StatusPolicyViolation, "a routed session has to begin with a hello")
					return
				}
				f.Text = text
			} else if !hello && !rt.limit.isOwner() && !f.IsBin && isRoutedHelloEnvelope(f.Text) {
				d.logger().Warn("refused repeated hello on routed session", "host", rt.hostID)
				_ = rt.transport.Close(websocket.StatusPolicyViolation, "a routed session cannot re-authenticate")
				return
			}
			if hello && !f.IsBin && d.cloud.OwnsHost(rt.hostID) {
				openRepos = helloMayStartWork(f.Text, rt.limit, rt.limited)
			}
			if hello && !f.IsBin {
				f.Text = withLinkCredential(f.Text, rt.credential)
			}
			hello = false
			if openRepos && !f.IsBin {
				d.openReposOfFrame(rt.ctx, rt.hostID, f.Text)
			}
			wctx, cancel := context.WithTimeout(rt.ctx, 15*time.Second)
			var err error
			if f.IsBin {
				err = rt.transport.Write(wctx, websocket.MessageBinary, f.Binary)
			} else {
				err = rt.transport.Write(wctx, websocket.MessageText, []byte(f.Text))
			}
			cancel()
			if err != nil {
				_ = rt.transport.Close(websocket.StatusInternalError, "route write failed")
				return
			}
		}
	}
}

// isRoutedHelloEnvelope reports whether a text frame sent over a routed socket is a hello/re-authentication frame.
func isRoutedHelloEnvelope(text string) bool {
	var env struct {
		Type protocol.EnvelopeType `json:"type"`
	}
	if unmarshalWireJSON([]byte(text), &env) != nil {
		return false
	}
	switch env.Type {
	case protocol.EnvelopeHello, protocol.EnvelopeTunnelHello, protocol.EnvelopeRemoteDesktopVideoHello:
		return true
	}
	return false
}

// withLinkCredential adds the credential this daemon holds for a connected host to the hello that opens a routed session, because the client does not have it. A hello with a token of its own keeps it.
func withLinkCredential(hello, credential string) string {
	var env map[string]json.RawMessage
	if credential == "" || unmarshalWireJSON([]byte(hello), &env) != nil {
		return hello
	}
	if string(env["type"]) != `"`+string(protocol.EnvelopeHello)+`"` || env["authToken"] != nil {
		return hello
	}
	env["authToken"], _ = marshalWireJSON(credential)
	out, err := marshalWireJSON(env)
	if err != nil {
		return hello
	}
	return string(out)
}

func (d *Daemon) closeRoute(owner *wsClient, routeID string) error {
	rt, err := d.routeFor(owner, routeID)
	if err != nil {
		return err
	}
	d.conn.routesMu.Lock()
	delete(d.conn.routes, routeID)
	d.conn.routesMu.Unlock()
	rt.cancel()
	_ = rt.transport.Close(websocket.StatusNormalClosure, "route closed")
	return nil
}

// endClientRoutes ends every route of a client that stays connected; pumpRoute then tells it about each.
func (d *Daemon) endClientRoutes(owner *wsClient) {
	d.conn.routesMu.Lock()
	defer d.conn.routesMu.Unlock()
	for _, rt := range d.conn.routes {
		if rt.owner == owner {
			rt.cancel()
		}
	}
}

// closeClientRoutes releases every route a disconnected client owned.
func (d *Daemon) closeClientRoutes(owner *wsClient) {
	if d.conn == nil {
		return
	}
	d.conn.routesMu.Lock()
	var owned []*hostRoute
	for id, rt := range d.conn.routes {
		if rt.owner == owner {
			owned = append(owned, rt)
			delete(d.conn.routes, id)
		}
	}
	d.conn.routesMu.Unlock()
	for _, rt := range owned {
		rt.cancel()
		_ = rt.transport.Close(websocket.StatusNormalClosure, "route owner disconnected")
	}
}

// --- RPC dispatch ---

func (d *Daemon) handleConnectedHostsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDaemonClientsListReq:
		var req protocol.ConnectedClientsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		if req.Observe {
			client.mu.Lock()
			client.clientsSub = true
			client.clientsSubAll = req.IncludeInternal
			client.mu.Unlock()
		}
		d.sendSessionReply(client, protocol.MsgDaemonClientsListResp, sm.RequestID, d.connectedClientsSnapshot(client, req.IncludeInternal), nil)
		return true

	case protocol.MsgDaemonClientKickReq:
		var req protocol.DisconnectClientRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		n, err := d.disconnectClients(client, req)
		d.recordAccess(client.actor(), protocol.AccessLogEntry{
			Action:  protocol.AccessRevoked,
			Target:  cmp.Or(req.SessionID, req.ClientID),
			Subject: fmt.Sprintf("disconnected %d client(s)", n),
		})(err)
		d.sendSessionReply(client, protocol.MsgDaemonClientKickResp, sm.RequestID, map[string]int{"disconnected": n}, err)
		return true

	case protocol.MsgHubUpdateHostReq:
		var req protocol.UpdateConnectedHostRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgHubUpdateHostResp, sm.RequestID, nil, err)
			return true
		}
		if req.URL != nil && req.AuthToken == nil && !client.permissions().has(protocol.PermDaemonManage) {
			// A saved sign-in only goes along to an address chosen by a session that may see it.
			req.AuthToken = new(string)
		}
		saved, err := d.hub.UpdateHost(req)
		if err == nil {
			d.conn.links.Sync()
			if req.Name != nil {
				// The others show it by its new name, and it goes by it.
				d.conn.fleet.Wake()
			}
			if list := d.conn.links.Overlay([]protocol.ConnectedHost{saved}); len(list) == 1 {
				saved = list[0]
			}
		}
		d.sendHost(client, protocol.MsgHubUpdateHostResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgHubFleetSyncReq:
		var req protocol.FleetSync
		err := unmarshalWireJSON(sm.Data, &req)
		var res protocol.FleetSync
		if err == nil {
			res, err = d.conn.fleet.Receive(ctx, req, client.permissions().isOwner())
		}
		d.sendSessionReply(client, protocol.MsgHubFleetSyncResp, sm.RequestID, res, err)
		return true

	case protocol.MsgHubRouteOpenReq:
		var req protocol.HostRouteOpenRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.openRoute(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgHubRouteOpenResp, sm.RequestID, res, err)
		return true

	case protocol.MsgHubRouteFrame:
		// Normally intercepted by the read loop; kept so a frame that reaches the RPC path is still delivered.
		d.enqueueRouteFrame(client, sm)
		return true

	case protocol.MsgHubRouteCloseReq:
		var req protocol.HostRouteCloseRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.closeRoute(client, req.RouteID)
		d.sendSessionReply(client, protocol.MsgHubRouteCloseResp, sm.RequestID, map[string]bool{"closed": err == nil}, err)
		return true

	case protocol.MsgHubRouteCallReq:
		var req struct {
			HostID string          `json:"hostId"`
			Type   string          `json:"type"`
			Data   json.RawMessage `json:"data,omitempty"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		var out json.RawMessage
		var data any
		if len(req.Data) > 0 {
			data = req.Data
		}
		err := d.callHost(ctx, client, req.HostID, req.Type, data, &out)
		d.sendSessionReply(client, protocol.MsgHubRouteCallResp, sm.RequestID, out, err)
		return true

	case protocol.MsgNetTunnelTicketReq:
		t := d.conn.net.IssueTicket(netTunnelOwner(client))
		d.sendSessionReply(client, protocol.MsgNetTunnelTicketResp, sm.RequestID, t, nil)
		return true

	case protocol.MsgHubHostsReq:
		list, err := d.fleetHosts()
		d.sendHosts(client, protocol.MsgHubHostsResp, sm.RequestID, list, err)
		return true

	case protocol.MsgHubAddHostReq:
		var req protocol.ConnectedHost
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgHubAddHostResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.hub.AddHost(req)
		if err == nil {
			d.conn.links.Sync()
		}
		d.sendHost(client, protocol.MsgHubAddHostResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgHubRemoveReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		var err error
		if d.cloud.OwnsHost(req.ID) {
			err = errors.New("this host is a cloud node, whose machine costs money until it is destroyed; run `kaji cloud destroy` instead")
		} else {
			// While it can still be reached.
			d.nodeCreds.Release(ctx, req.ID)
			if err = d.hub.RemoveHostFromFleet(req.ID); err == nil {
				d.conn.links.Sync()
				d.nodeCreds.Wake()
			}
		}
		d.sendSessionReply(client, protocol.MsgHubRemoveResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	case protocol.MsgHubProbeReq:
		list, err := d.hub.ProbeHosts(ctx)
		d.sendHosts(client, protocol.MsgHubProbeResp, sm.RequestID, list, err)
		return true
	}
	return d.handleTunnelExposureRPC(ctx, client, sm)
}

// attachNetTunnel redeems a tunnel_hello ticket and hands the socket to a tunnel session. It returns true when the socket was consumed (served or rejected).
func (d *Daemon) attachNetTunnel(ctx context.Context, client *wsClient, env protocol.Envelope) bool {
	var hello protocol.TunnelHelloPayload
	_ = unmarshalWireJSON(env.Payload, &hello)
	// The session's writer goroutine cancels ctx once sendCh closes, so the tunnel runs on its own context and ends when the socket closes.
	serve, ok := d.conn.net.ServeTicket(context.WithoutCancel(ctx), client.transport, hello.Ticket)
	if !ok {
		_ = client.transport.Close(websocket.StatusPolicyViolation, "tunnel ticket is invalid, expired, or already used")
		return true
	}
	// The ticket was issued to an authenticated session; this socket now belongs to the tunnel.
	d.releaseSocket(client)
	serve()
	return true
}
