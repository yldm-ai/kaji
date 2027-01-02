package state

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NodePhase is what a daemon is doing, as the nodes list shows it.
type NodePhase string

const (
	// NodeChecking is a daemon that has not answered yet since the app began to ask, or that stopped to answer while its connection still stands.
	NodeChecking NodePhase = "checking"
	NodeActive   NodePhase = "active"
	// NodeDraining holds new work to settle before a restart.
	NodeDraining NodePhase = "draining"
	NodeUpdating NodePhase = "updating"
	// NodeFailed answers with an error, refuses the link or could not be updated.
	NodeFailed  NodePhase = "failed"
	NodeOffline NodePhase = "offline"
)

// nodesTimeout bounds the requests to one daemon.
const nodesTimeout = 8 * time.Second

// Node is a daemon the app knows: a saved host, or one the active daemon links to (Hub).
type Node struct {
	ID, Name, ServerID string
	Hub                bool
	// Reachable is whether a session or link to the daemon is up. One that is not the active daemon's stays so for regainGrace after a drop.
	Reachable bool
	// Online is Reachable, or that the active daemon's lost connection is being regained. Counts of computers go by it, so a short drop does not change them.
	Online bool
	// Through is RemoteHost.Through of a Hub, and URL where the daemon that is linked to it reaches it.
	Through, URL string
	// Control marks the control computer of the active daemon's fleet.
	Control bool
	Phase   NodePhase
	// Version is the daemon's version, also when only the link or the handshake told it.
	Version string
	// Status and Machine are the last answers, nil for a daemon that is out of reach or did not give one.
	Status  *protocol.DaemonStatus
	Machine *protocol.MachineStatus
	// CPU, Memory and Load are the latest readings, oldest first: percent, percent used and the one-minute load average.
	CPU, Memory, Load []float64
	// CPUSystem is the part of CPU that the system used, and the others bytes per second. They stay empty with a daemon that does not tell them.
	CPUSystem, NetworkIn, NetworkOut []float64
	// NeedsUpdate marks a daemon that predates machine.status.
	NeedsUpdate bool
	// Behind is the newer release that another of the computers or this app has, for a daemon that only the Kaji app on its own computer updates. It is "" otherwise.
	Behind string
	// Placement is what the active daemon knows about placing work on this one. A saved host it has no link to has the reason NodeNotLinked and its own load. It is nil while nothing is known.
	Placement *protocol.PlacementHost
	// Versions says what can take the place of the node's daemon, nil before the first answer and for a daemon that predates it.
	Versions *protocol.DaemonVersions
	// CanManage is whether the app may replace the daemon.
	CanManage bool
	// Error says why the phase is NodeFailed, or why a daemon did not answer or could not be reached so far, "" when the app does not know.
	Error string
}

// nodeReading is one daemon's answer.
type nodeReading struct {
	status  *protocol.DaemonStatus
	machine *protocol.MachineStatus
	// outdated marks a daemon that predates machine.status.
	outdated          bool
	cpu, memory, load []float64
	cpuSystem         []float64
	netIn, netOut     []float64
	// failures counts the requests in a row without an answer; err is set once they are nodeFailures.
	failures int
	err      string
	// silent says that err is that no answer came, and not one the daemon gave.
	silent bool
}

// NodeHistory is how many readings the charts keep, about a minute's worth.
const NodeHistory = 60

// nodeFailures is how many requests in a row fail before a daemon in reach counts as failed, so one slow answer does not.
const nodeFailures = 3

// follow is r, just read, as the continuation of the reading prev before it.
func (r nodeReading) follow(prev nodeReading) nodeReading {
	if r.err != "" {
		prev.failures++
		if prev.failures >= nodeFailures {
			prev.err, prev.silent = r.err, r.silent
		}
		return prev
	}
	r.cpu, r.memory, r.load = prev.cpu, prev.memory, prev.load
	r.cpuSystem, r.netIn, r.netOut = prev.cpuSystem, prev.netIn, prev.netOut
	m := r.machine
	if m == nil {
		return r
	}
	if m.CPUBusyPercent != nil {
		r.cpu = appendReading(r.cpu, *m.CPUBusyPercent)
	}
	if m.MemoryTotal != nil && m.MemoryAvailable != nil && *m.MemoryTotal > 0 {
		r.memory = appendReading(r.memory, 100*(1-float64(*m.MemoryAvailable)/float64(*m.MemoryTotal)))
	}
	if m.Load1 != nil {
		r.load = appendReading(r.load, *m.Load1)
	}
	if m.CPUSystemPercent != nil {
		r.cpuSystem = appendReading(r.cpuSystem, *m.CPUSystemPercent)
	}
	if t := m.NetworkTraffic; t != nil {
		r.netIn, r.netOut = appendReading(r.netIn, t.In), appendReading(r.netOut, t.Out)
	}
	return r
}

// appendReading adds v to a copy of list, which the charts may still be drawing, and drops the oldest beyond NodeHistory.
func appendReading(list []float64, v float64) []float64 {
	tail := list[max(0, len(list)-NodeHistory+1):]
	out := make([]float64, len(tail)+1)
	copy(out, tail)
	out[len(tail)] = v
	return out
}

// nodeFacts is what the app knows of a daemon besides its answer.
type nodeFacts struct {
	// reachable is whether a session or link to the daemon is up.
	reachable, connecting bool
	// regaining is whether the connection was up and dropped less than regainGrace ago.
	regaining    bool
	updating     bool
	updateError  string
	updateFailed bool
	linkError    string
	// linkTrouble is why the last attempt of a link failed that is still being tried.
	linkTrouble string
}

// nodeDisplayName keeps an address out of a host title. The active daemon's
// server info is the authoritative name when the saved connection entry only
// has its Tailscale address.
func nodeDisplayName(h HostEntry, active, serverName, fallback string) string {
	name := cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)
	if IsHostAddressName(name) {
		if h.ID == active && strings.TrimSpace(serverName) != "" {
			return strings.TrimSpace(serverName)
		}
		return fallback
	}
	return name
}

// linkReason is why the daemon does not reach a computer. The card of the computer says which one it is, so the address that was dialed would only push the reason out of sight.
func (s *AppState) linkReason(msg string) string {
	msg = s.friendlyErrorText(msg)
	if dialed, ok := strings.CutPrefix(msg, "dial "); ok {
		if address, why, ok := strings.Cut(dialed, ": "); ok && strings.Contains(address, "://") {
			return why
		}
	}
	return msg
}

// nodePhase decides the phase. An update explains a daemon that is gone for a moment, so it comes first.
func nodePhase(f nodeFacts, r nodeReading, answered bool) (NodePhase, string) {
	switch {
	case f.updating:
		return NodeUpdating, ""
	case f.linkError != "":
		return NodeFailed, f.linkError
	case !f.reachable && f.connecting:
		return NodeChecking, f.linkTrouble
	case !f.reachable:
		return NodeOffline, f.linkTrouble
	case r.err != "" && r.silent:
		// It counts as online until its connection is lost, so it is asked again and has not failed.
		return NodeChecking, r.err
	case r.err != "":
		return NodeFailed, r.err
	case r.status != nil && r.status.Draining:
		return NodeDraining, ""
	case f.updateFailed:
		return NodeFailed, f.updateError
	case !answered:
		return NodeChecking, ""
	}
	return NodeActive, ""
}

// NodesState reads the status of every daemon while something shows it (Watch).
type NodesState struct {
	app      *AppState
	readings *core.Signal[map[string]nodeReading]
	// placement is the active daemon's view of the hosts it places work on, by server ID.
	placement *core.Signal[map[string]protocol.PlacementHost]
	// placedBy is the ID of the host that was last asked for placement.
	placedBy string
	// control is the serverId of the control computer, "" while there is none.
	control       *core.Signal[string]
	inFlight      map[string]bool
	hubSyncClient *client.Client
	lastHubSync   time.Time
	clusters      nodeClusters
	watch         nodesWatch
}

// hubSyncCooldown throttles automatic hub-host refreshes triggered when placement lists a node absent from HubHosts/entryLinks.
const hubSyncCooldown = 5 * time.Second

func newNodesState(cx *core.Scope, app *AppState) *NodesState {
	return &NodesState{app: app, readings: core.NewSignalFunc(cx, map[string]nodeReading{}, nil), placement: core.NewSignalFunc(cx, map[string]protocol.PlacementHost(nil), nil), control: core.NewSignal(cx, ""), inFlight: map[string]bool{}, clusters: newNodeClusters(cx)}
}

// remoteReachable reports whether the app has a way to ask remote host id now (tracked).
func (n *NodesState) remoteReachable(id string) bool {
	h, ok := n.app.RemoteSessions.Get()[id]
	return ok && h.Status != RemoteOffline
}

// List is every daemon once, the saved hosts first, then the active one if it is not saved and those it links to (tracked).
func (n *NodesState) List() []Node {
	entries, own := n.entries()
	out := uniqueNodes(entries, n.app.ActiveHostID.Get())
	markBehind(out, localdaemon.BundledVersion())
	for i := range out {
		// The app shows the update of its own daemon itself, also when another entry stands for it.
		if out[i].ID == own.ID || own.ServerID != "" && out[i].ServerID == own.ServerID {
			out[i].Behind = ""
		}
	}
	return out
}

// entries is every way the app knows to a daemon, so that a computer saved twice is in it twice, and the one of the app's own daemon (tracked).
func (n *NodesState) entries() (out []Node, own Node) {
	s := n.app
	readings, placement, clusters := n.readings.Get(), n.placement.Get(), n.clusters.answers.Get()
	control := n.control.Get()
	remote := s.RemoteSessions.Get()
	active := s.ActiveHostID.Get()
	info := s.ServerInfo.Get()
	conn := s.ShownStatus()
	hosts := s.Hosts.Get()
	if unsaved := s.unsavedHosts(); len(unsaved) > 0 {
		hosts = append(slices.Clone(hosts), unsaved...)
	}
	hubs, carrying := s.fleetHosts(), s.carrying()
	out = make([]Node, 0, len(hosts)+len(hubs))
	var seen map[string]bool
	if len(hubs) > 0 {
		seen = make(map[string]bool, len(hosts))
	}
	activeCanManage := info.Access.Allows(protocol.PermDaemonManage)
	s.hostExt.mu.Lock()
	hasBG := len(s.hostExt.bg) > 0
	s.hostExt.mu.Unlock()
	add := func(node Node, f nodeFacts) {
		node.Reachable, node.Online = f.reachable, f.reachable || f.regaining
		r, answered := readings[node.ID]
		node.Phase, node.Error = nodePhase(f, r, answered)
		if f.reachable {
			node.Status, node.Machine, node.NeedsUpdate = r.status, r.machine, r.outdated
			node.CPU, node.Memory, node.Load = r.cpu, r.memory, r.load
			node.CPUSystem, node.NetworkIn, node.NetworkOut = r.cpuSystem, r.netIn, r.netOut
			var manage bool
			if node.Through != "" {
				manage = n.canManageRemote(node.Through)
			} else if node.Hub || node.ID == active {
				manage = activeCanManage
			} else if hasBG {
				manage = n.canManageRemote(node.ID)
			}
			node.Versions, node.CanManage = clusters[node.ID].status, manage
			if r.status != nil {
				node.Version = cmp.Or(r.status.Version, node.Version)
			}
		}
		if node.ServerID != "" {
			node.Control = node.ServerID == control
			if seen != nil {
				seen[node.ServerID] = true
			}
			if p, ok := placement[node.ServerID]; ok && f.reachable {
				node.Placement = &p
			} else if placement != nil && f.reachable && !node.Hub && node.ID != active {
				node.Placement = &protocol.PlacementHost{ServerID: node.ServerID, Name: node.Name, Load: clusters[node.ID].load, Reason: NodeNotLinked}
			}
		}
		out = append(out, node)
	}
	for i := range hosts {
		h := hosts[i]
		name := nodeDisplayName(h, active, ServerName(info), locales.HostUnnamed(s.Scope))
		node := Node{ID: h.ID, Name: name}
		var f nodeFacts
		f.updating, f.updateFailed = s.hostUpdateState(h)
		if h.ID == active {
			f.reachable, f.connecting = conn == "connected", conn == "connecting"
			f.regaining = !f.reachable && s.activeReturning()
			// The ID outlasts a drop, or a linked entry of the same daemon would count as one more computer meanwhile.
			node.ServerID = cmp.Or(info.ServerID, h.server())
			if f.reachable {
				node.Version = info.Version
			}
		} else {
			rh, ok := remote[h.ID]
			f.reachable = ok && rh.Status != RemoteOffline
			node.ServerID = cmp.Or(rh.ServerID, h.server())
			// Out of the app's own reach, but not of the daemon's: it shows as the computer that the daemon links to, also while a link that dropped has its time to come back, as OnlineComputers counts it.
			if !f.reachable && !h.IsLocal && node.ServerID != "" && slices.ContainsFunc(hubs, func(c linkedHost) bool {
				return c.ServerID == node.ServerID && !c.Disabled && remote[c.ID].Hub && remote[c.ID].Status != RemoteOffline
			}) {
				continue
			}
		}
		if h.IsLocal {
			up := s.Lifecycle.Updates.Current.Get()
			f.updating = up.Phase == UpdatePreparing || up.Phase == UpdateReplacing
			f.updateFailed, f.updateError = up.Phase == UpdateFailed, up.Error
		}
		add(node, f)
		if h.IsLocal {
			own = node
		}
	}
	for i := range hubs {
		h := &hubs[i]
		if h.Disabled || (h.ServerID != "" && seen[h.ServerID]) {
			continue
		}
		f := nodeFacts{reachable: h.Status == "online", connecting: h.Status == "connecting" || h.Status == "unknown" || h.Status == "busy"}
		// Only a link that gave up is a failure, such as one to a daemon with another identity. One that is retried is offline.
		if h.Status == "error" {
			f.linkError = cmp.Or(s.linkReason(h.Error), h.Status)
		} else if !f.reachable {
			// The daemon describes a busy computer in English.
			if f.linkTrouble = s.linkReason(h.Error); h.Status == "busy" {
				f.linkTrouble = locales.HostBusy(s.Scope)
			}
			// A link that just dropped has regainGrace to come back, as a session of the app's own has.
			rh, ok := remote[h.ID]
			f.reachable = ok && rh.Hub && rh.Status != RemoteOffline
			// Nobody opens a link known from before while the computer that has it is away.
			f.connecting = f.connecting && !(carrying && (conn == "error" || conn == "disconnected"))
		}
		name := nodeDisplayName(HostEntry{ID: h.ID, Name: h.Name, URL: h.URL}, active, "", locales.HostUnnamed(s.Scope))
		add(Node{ID: h.ID, Name: name, ServerID: h.ServerID, Hub: true, Through: h.through, URL: h.URL, Version: h.Version}, f)
	}
	return out, own
}

// uniqueNodes keeps one card per daemon. A computer can be saved more than once
// (for example by address and by pairing), while linked computers are identified
// by their daemon ServerID. Prefer the current or live view when aliases collide
// so the Hosts page does not show a card whose readings belong to another alias.
func uniqueNodes(nodes []Node, active string) []Node {
	if len(nodes) < 2 {
		return nodes
	}
	key := func(n Node) string {
		if n.ServerID != "" {
			return "server:" + n.ServerID
		}
		return "node:" + n.ID
	}
	prefer := func(next, current Node) bool {
		rank := func(n Node) int {
			score := 0
			if n.ID == active {
				score += 4
			}
			if n.Online {
				score += 2
			}
			if n.Reachable {
				score++
			}
			return score
		}
		return rank(next) > rank(current)
	}
	seen := make(map[string]int, len(nodes))
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		k := key(n)
		if i, ok := seen[k]; ok {
			if prefer(n, out[i]) {
				out[i] = n
			}
			continue
		}
		seen[k] = len(out)
		out = append(out, n)
	}
	return out
}

// markBehind sets Behind, given the version that this app has. Only a release counts as newer, as a development build is nothing the other computer could get.
func markBehind(nodes []Node, own string) {
	newest := ""
	release := func(v string) {
		if v != "" && !strings.ContainsAny(v, "-+") && (newest == "" || backendrelease.Downgrade(v, newest)) {
			newest = v
		}
	}
	release(own)
	for i := range nodes {
		release(nodes[i].Version)
	}
	for i := range nodes {
		if n := &nodes[i]; n.Status != nil && n.Status.DesktopManaged && backendrelease.Downgrade(newest, n.Version) {
			n.Behind = strings.TrimPrefix(newest, "v")
		}
	}
}

// Refresh asks every daemon in reach for its status and reloads the hub host list so new cluster nodes appear. Runs on the UI goroutine.
func (n *NodesState) Refresh() { n.refresh(true) }

func (n *NodesState) refresh(withHosts bool) {
	s := n.app
	if withHosts {
		if cl := s.Client(); cl != nil && s.ConnStatus.GetUntracked() == "connected" {
			n.hubSyncClient, n.lastHubSync = cl, time.Now()
			s.refreshHubHosts()
		}
	}
	var nodes []Node
	s.Scope.Untrack(func() { nodes = n.List() })
	reached := make(map[string]bool, len(nodes))
	for i := range nodes {
		node := nodes[i]
		call := n.caller(node)
		// A daemon within regainGrace or silentGrace cannot be asked and keeps its last answer.
		reached[node.ID] = call != nil || node.Reachable
		if call != nil && !n.inFlight[node.ID] {
			n.inFlight[node.ID] = true
			go n.read(node.ID, call)
		}
	}
	// A daemon that went out of reach starts over when it is back, so its charts never join two sessions.
	// Keep the active host's readings during a brief silent resume so its charts do not blink blank.
	keepActive := core.Untracked(s.Scope, s.SilentResuming)
	active := s.ActiveHostID.GetUntracked()
	cur := n.readings.GetUntracked()
	next := maps.Clone(cur)
	maps.DeleteFunc(next, func(id string, _ nodeReading) bool { return !reached[id] && !(keepActive && id == active) })
	n.readings.Set(next)
	n.refreshPlacement()
	n.refreshClusters(nodes, reached)
}

// placementAsk marks the question for the placement in inFlight, beside the IDs of the daemons.
const placementAsk = "\x00placement"

// refreshPlacement asks the active daemon which hosts get new work.
func (n *NodesState) refreshPlacement() {
	s := n.app
	cl := s.Client()
	if cl == nil || s.ConnStatus.GetUntracked() != "connected" || !s.ServerInfo.GetUntracked().Features.Placement {
		if !core.Untracked(s.Scope, s.SilentResuming) {
			n.placement.Set(nil)
			n.control.Set("")
		}
		return
	}
	if n.inFlight[placementAsk] {
		return
	}
	n.inFlight[placementAsk] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
		defer cancel()
		st, err := cl.PlacementStatus(ctx)
		s.Scope.Post(func() {
			delete(n.inFlight, placementAsk)
			if s.Client() != cl {
				return
			}
			host := s.ActiveHostID.GetUntracked()
			// What this daemon said last stays when it does not answer once.
			if err != nil && n.placedBy == host {
				return
			}
			n.placedBy = host
			var next map[string]protocol.PlacementHost
			if err == nil {
				next = map[string]protocol.PlacementHost{}
				for _, h := range st.Hosts {
					next[h.ServerID] = h
				}
			}
			n.placement.Set(next)
			control := ""
			if st.Control != nil {
				control = st.Control.ServerID
			}
			n.control.Set(control)
			if err == nil && n.placementHasMissingHost(st.Hosts) {
				n.maybeRefreshHubHosts(cl)
			}
		})
	}()
}

// placementHasMissingHost reports whether placement knows a host (such as a newly provisioned cloud node) that is missing from the current node list.
func (n *NodesState) placementHasMissingHost(placed []protocol.PlacementHost) bool {
	if len(placed) == 0 {
		return false
	}
	var nodes []Node
	n.app.Scope.Untrack(func() { nodes = n.List() })
	known := make(map[string]bool, len(nodes))
	for i := range nodes {
		if nodes[i].ServerID != "" {
			known[nodes[i].ServerID] = true
		}
	}
	for _, h := range placed {
		if h.ServerID != "" && !known[h.ServerID] {
			return true
		}
	}
	return false
}

func (n *NodesState) maybeRefreshHubHosts(cl *client.Client) {
	now := time.Now()
	if n.hubSyncClient == cl && now.Sub(n.lastHubSync) < hubSyncCooldown {
		return
	}
	n.hubSyncClient, n.lastHubSync = cl, now
	n.app.refreshHubHosts()
}

type nodeCall func(ctx context.Context, msgType string, req, out any) error

// caller is how the daemon is asked, nil while it is out of reach.
func (n *NodesState) caller(node Node) nodeCall {
	s := n.app
	if !node.Hub && node.ID == s.ActiveHostID.GetUntracked() {
		cl := s.Client()
		if cl == nil || s.ConnStatus.GetUntracked() != "connected" {
			return nil
		}
		return func(ctx context.Context, msgType string, req, out any) error { return cl.Call(ctx, msgType, req, out) }
	}
	h := RemoteHost{ID: node.ID, Hub: node.Hub, Through: node.Through}
	reachable := false
	if node.Hub {
		for _, lh := range core.Untracked(s.Scope, s.linkedHosts) {
			reachable = reachable || lh.ID == node.ID && lh.Status == "online"
		}
		reachable = reachable && s.linkClient(h) != nil && (h.Through != "" || s.ConnStatus.GetUntracked() == "connected")
	} else {
		s.Scope.Untrack(func() { reachable = n.remoteReachable(node.ID) })
		reachable = reachable && s.backgroundClient(node.ID) != nil
	}
	if !reachable {
		return nil
	}
	return func(ctx context.Context, msgType string, req, out any) error {
		return s.callRemoteHost(ctx, h, msgType, req, out)
	}
}

func (n *NodesState) read(id string, call nodeCall) {
	ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
	defer cancel()
	var r nodeReading
	var status protocol.DaemonStatus
	failed := call(ctx, protocol.MsgDaemonStatusReq, nil, &status)
	if failed == nil {
		r.status = &status
		// A daemon that predates machine.status is still active; it only has no load to show.
		var raw json.RawMessage
		err := call(ctx, protocol.MsgMachineStatusReq, nil, &raw)
		r.outdated = protocol.IsUnsupportedRPCError(err)
		if err == nil {
			if m, err := protocol.ParseMachineStatus(raw); err == nil {
				r.machine = &m
			}
		}
	}
	n.app.Scope.Post(func() {
		delete(n.inFlight, id)
		r.err, r.silent = n.app.UserError(failed), failed != nil && n.app.noAnswerText(failed.Error()) != ""
		if failed != nil && strings.HasPrefix(failed.Error(), linkDown) {
			// The daemon that leads there says it in English, and the computer itself said nothing.
			r.err, r.silent = locales.RequestNoAnswer(n.app.Scope), true
		}
		next := maps.Clone(n.readings.GetUntracked())
		next[id] = r.follow(next[id])
		n.readings.Set(next)
	})
}

// SetReadingForTest seeds one node's daemon status and machine reading without a live daemon RPC.
func (n *NodesState) SetReadingForTest(id string, status *protocol.DaemonStatus, machine *protocol.MachineStatus) {
	next := maps.Clone(n.readings.GetUntracked())
	next[id] = (nodeReading{status: status, machine: machine}).follow(next[id])
	n.readings.Set(next)
}

// SetPlacementForTest seeds the active daemon's placement view without a live daemon RPC.
func (n *NodesState) SetPlacementForTest(hosts ...protocol.PlacementHost) {
	next := make(map[string]protocol.PlacementHost, len(hosts))
	for _, h := range hosts {
		next[h.ServerID] = h
	}
	n.placement.Set(next)
}
