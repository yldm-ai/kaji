//go:build !js

package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Link states reported in ConnectedHost.Status.
const (
	LinkConnecting = "connecting"
	LinkOnline     = "online"
	LinkOffline    = "offline"
	LinkBusy       = "busy" // the computer is on, but its daemon has not answered in time
	LinkError      = "error"
	LinkDisabled   = "disabled"
)

const (
	linkConnectTimeout = 10 * time.Second
	linkMaxBackoff     = 30 * time.Second
	// linkLost is after how many attempts in a row a host counts as away and not as restarting.
	linkLost = 5
)

var (
	// linkQuickRetryMinUptime is how long a link must have been online to redial immediately on a drop. A shorter connection counts as an attempt that failed.
	linkQuickRetryMinUptime = 5 * time.Second
	// linkRetryStep is by how much the pause grows with each attempt that failed.
	linkRetryStep = time.Second
)

// linkIdle is how long a link that was opened for a call stays open after the last one.
var linkIdle = 5 * time.Minute

// ErrHostNotConnected is returned when a call targets a host whose link is not online.
var ErrHostNotConnected = errors.New("connected host is not online")

// hostIndex holds immutable O(1) lookup maps for saved connected hosts.
// byExact combines ID, ServerID, and exact-case Name in precedence order (ID > ServerID > Name)
// so common lookups finish in a single map probe; byName handles case-insensitive name fallback.
type hostIndex struct {
	byExact map[string]protocol.ConnectedHost
	byName  map[string]protocol.ConnectedHost // lowercased host name
}

func buildHostIndex(hosts []protocol.ConnectedHost) *hostIndex {
	idx := &hostIndex{
		byExact: make(map[string]protocol.ConnectedHost, len(hosts)*3),
		byName:  make(map[string]protocol.ConnectedHost, len(hosts)),
	}
	// Populate in reverse precedence order so higher-priority keys overwrite lower-priority ones,
	// while preserving first-host-wins within each tier.
	for _, h := range hosts {
		if h.Name != "" {
			lower := strings.ToLower(h.Name)
			if _, exists := idx.byName[lower]; !exists {
				idx.byName[lower] = h
				idx.byExact[h.Name] = h
			}
		}
	}
	seenServer := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" {
			if _, exists := seenServer[h.ServerID]; !exists {
				seenServer[h.ServerID] = struct{}{}
				idx.byExact[h.ServerID] = h
			}
		}
	}
	for _, h := range hosts {
		idx.byExact[h.ID] = h
	}
	return idx
}

// LinkManager keeps the links to the connected hosts (Paseo server/connected-hosts). Which hosts have a standing link is up to SetStanding; a link to any other opens when it is used (Dial, Call) and closes when it no longer is. A standing link reconnects with capped backoff. Every link pins the destination serverId on first contact, refuses self, duplicate and changed identities until the host is updated, and forwards calls for routed APIs and session delegation.
type LinkManager struct {
	store         *store.Store
	localServerID string
	onChange      func()

	mu     sync.RWMutex
	links  map[string]*hostLink
	closed bool
	// onEvent receives the push events a linked host sends this daemon, with the saved host's ID.
	onEvent atomic.Pointer[func(hostID string, sm protocol.SessionMessage)]
	index   atomic.Pointer[hostIndex]
	// indexing is held from reading the saved hosts until index has them, and syncing until the links follow them, so that an older list never comes last.
	indexing, syncing sync.Mutex
	// standing says whether a host keeps its link; nil means that all do.
	standing func(protocol.ConnectedHost) bool
	// selfName returns what this computer is called, for the hosts it links to; nil means that it does not say.
	selfName func() string
	// reported is what the control computer, whose serverId is reporter, says of the hosts, by serverId.
	reported map[string]protocol.FleetMember
	reporter string
}

type hostLink struct {
	cancel context.CancelFunc

	mu       sync.Mutex
	cfg      protocol.ConnectedHost
	cli      *client.Client
	status   string
	err      string
	serverID string
	version  string
	lastSeen *time.Time
	latency  int64
	// busySince is when the host began to be busy, and zero again once it answers.
	busySince time.Time
	// reconnecting is true while a previously online standing link is retrying immediately after a drop.
	reconnecting bool
	// duplicateOf is the ID of the host this one was refused as a duplicate of.
	duplicateOf string
	// onDemand marks a link that ends when nobody uses it. used is when that last happened.
	onDemand bool
	used     time.Time
	// settled is closed when the first attempt to connect has ended.
	settled chan struct{}
	once    sync.Once
	// retry ends the pause before the next attempt to connect.
	retry chan struct{}
}

func (l *hostLink) temporary() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.onDemand
}

func (l *hostLink) idle() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.onDemand && time.Since(l.used) > linkIdle && (l.cli == nil || l.cli.Idle())
}

// NewLinkManager creates a link manager; onChange is called (from any goroutine) whenever a host's live status changes.
func NewLinkManager(st *store.Store, localServerID string, onChange func()) *LinkManager {
	m := &LinkManager{
		store:         st,
		localServerID: localServerID,
		onChange:      onChange,
		links:         make(map[string]*hostLink),
	}
	return m
}

// SetStanding registers fn to say which hosts keep a link while nobody uses it. It is asked in Sync.
func (m *LinkManager) SetStanding(fn func(protocol.ConnectedHost) bool) {
	m.mu.Lock()
	m.standing = fn
	m.mu.Unlock()
}

// SetSelfName registers fn to say what this computer is called. A host that this one is paired with lists it by that name.
func (m *LinkManager) SetSelfName(fn func() string) {
	m.mu.Lock()
	m.selfName = fn
	m.mu.Unlock()
}

// Report takes over what the control computer from says of the hosts that this daemon keeps no link to.
func (m *LinkManager) Report(from string, members []protocol.FleetMember) {
	reported := make(map[string]protocol.FleetMember, len(members))
	for _, f := range members {
		// The control computer names all of its hosts. A member without a name is one that nobody can reach any more, such as an earlier installation that nobody removed.
		if f.Left() || f.ServerID == m.localServerID || f.Name == "" {
			continue
		}
		reported[f.ServerID] = protocol.FleetMember{ServerID: f.ServerID, Name: f.Name, Online: f.Online, Version: f.Version}
	}
	m.mu.Lock()
	same := maps.EqualFunc(m.reported, reported, func(a, b protocol.FleetMember) bool {
		return a.Online == b.Online && a.Version == b.Version && a.Name == b.Name
	})
	m.reported, m.reporter = reported, from
	m.mu.Unlock()
	if !same {
		m.Sync()
		m.notify()
	}
}

// lost forgets the report of a control computer that does not answer any more, so that this daemon looks at the hosts itself.
func (m *LinkManager) lost(serverID string) {
	m.mu.RLock()
	reporter := m.reporter
	m.mu.RUnlock()
	if serverID != "" && serverID == reporter {
		m.Report("", nil)
	}
}

// HasReport reports whether the control computer has said which hosts there are, since it answers and since this daemon runs.
func (m *LinkManager) HasReport() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reporter != ""
}

// Reachable reports whether the control computer said that it reaches the daemon.
func (m *LinkManager) Reachable(serverID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reported[serverID].Online
}

// Knows reports whether this daemon already knows serverID as itself, a saved host, or a host reported by the control computer.
func (m *LinkManager) Knows(serverID string) bool {
	if serverID == "" || serverID == m.localServerID {
		return true
	}
	if _, ok := m.Resolve(serverID); ok {
		return true
	}
	m.mu.RLock()
	_, ok := m.reported[serverID]
	m.mu.RUnlock()
	return ok
}

// Elsewhere lists the hosts that the control computer reported and that are not in known. Only the control computer reaches them, so they have no address here, and their ID is the serverId.
func (m *LinkManager) Elsewhere(known []protocol.ConnectedHost) []protocol.ConnectedHost {
	knownIDs := make(map[string]struct{}, len(known))
	for i := range known {
		if known[i].ServerID != "" {
			knownIDs[known[i].ServerID] = struct{}{}
		}
	}
	m.mu.RLock()
	var out []protocol.ConnectedHost
	for id, f := range m.reported {
		if _, ok := knownIDs[id]; ok {
			continue
		}
		h := protocol.ConnectedHost{ID: id, Name: cmp.Or(f.Name, id), ServerID: id, Version: f.Version, Status: LinkOffline, FromFleet: true}
		if f.Online {
			h.Status = LinkOnline
		}
		out = append(out, h)
	}
	m.mu.RUnlock()
	slices.SortFunc(out, func(a, b protocol.ConnectedHost) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// SetEventHandler registers fn to receive the push events linked hosts send this daemon (from the links' read goroutines), such as workspace.mirror.changed for the mirrors it subscribed to.
func (m *LinkManager) SetEventHandler(fn func(hostID string, sm protocol.SessionMessage)) {
	if fn == nil {
		m.onEvent.Store(nil)
		return
	}
	m.onEvent.Store(&fn)
}

func (m *LinkManager) dispatchEvent(hostID string, sm protocol.SessionMessage) {
	if p := m.onEvent.Load(); p != nil && *p != nil {
		(*p)(hostID, sm)
	}
}

// DialHostTransport opens a fresh physical session to a host; routed sessions use one each so every route stays isolated on the destination.
func DialHostTransport(ctx context.Context, h protocol.ConnectedHost) (relay.Transport, error) {
	url := strings.TrimSpace(h.URL)
	if url == "" {
		return nil, fmt.Errorf("host %q has no url", h.Name)
	}
	return client.DialTransport(ctx, url)
}

func (m *LinkManager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

// Sync reconciles running links with the saved hosts: it starts the standing links that are missing and stops the links of removed, disabled and changed hosts.
func (m *LinkManager) Sync() {
	stop, started := m.follow()
	for _, l := range stop {
		l.stop()
	}
	if len(stop) > 0 || started {
		m.notify()
	}
}

// refreshIndex reads the saved hosts and lets Resolve find them.
func (m *LinkManager) refreshIndex() ([]protocol.ConnectedHost, error) {
	m.indexing.Lock()
	defer m.indexing.Unlock()
	hosts, err := m.store.ListConnectedHosts()
	if err == nil {
		m.index.Store(buildHostIndex(hosts))
	}
	return hosts, err
}

// follow starts the links that are missing and returns those to stop.
func (m *LinkManager) follow() (stop []*hostLink, started bool) {
	m.syncing.Lock()
	defer m.syncing.Unlock()
	hosts, err := m.refreshIndex()
	if err != nil {
		return nil, false
	}
	m.mu.Lock()
	standing := m.standing
	m.mu.Unlock()
	want, stay := make(map[string]protocol.ConnectedHost, len(hosts)), map[string]bool{}
	for _, h := range hosts {
		if !h.Disabled {
			want[h.ID] = h
			stay[h.ID] = standing == nil || standing(h)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, false
	}
	for id, l := range m.links {
		h, ok := want[id]
		if !ok || linkConfigChanged(l.config(), h) {
			stop = append(stop, l)
			delete(m.links, id)
			continue
		}
		l.mu.Lock()
		if l.onDemand == stay[id] {
			l.onDemand, l.used = !stay[id], time.Now()
		}
		// Nobody waits for a link that is not up and does not have to be.
		gone := l.onDemand && l.cli == nil && l.status != LinkConnecting
		l.mu.Unlock()
		if gone {
			stop = append(stop, l)
			delete(m.links, id)
		}
	}
	// A refused duplicate gets another try once the host it duplicates is gone, disabled or connects elsewhere.
	for id, l := range m.links {
		l.mu.Lock()
		other := l.duplicateOf
		l.mu.Unlock()
		if other != "" && m.links[other] == nil {
			stop = append(stop, l)
			delete(m.links, id)
		}
	}
	for id, h := range want {
		if m.links[id] == nil && stay[id] {
			m.startLocked(h, false)
			started = true
		}
	}
	return stop, started
}

func (m *LinkManager) startLocked(h protocol.ConnectedHost, onDemand bool) *hostLink {
	ctx, cancel := context.WithCancel(context.Background())
	l := &hostLink{cfg: h, cancel: cancel, status: LinkConnecting, serverID: h.ServerID, onDemand: onDemand, used: time.Now(), settled: make(chan struct{}), retry: make(chan struct{}, 1)}
	m.links[h.ID] = l
	go m.run(ctx, l)
	return l
}

// drop forgets a link that ended by itself.
func (m *LinkManager) drop(l *hostLink) {
	m.mu.Lock()
	if id := l.config().ID; m.links[id] == l {
		delete(m.links, id)
	}
	m.mu.Unlock()
	l.stop()
	m.notify()
}

func linkConfigChanged(a, b protocol.ConnectedHost) bool {
	return a.URL != b.URL || a.AuthToken != b.AuthToken || a.ServerID != b.ServerID
}

func (l *hostLink) config() protocol.ConnectedHost {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func (l *hostLink) stop() {
	l.cancel()
	l.mu.Lock()
	cli := l.cli
	l.cli = nil
	l.mu.Unlock()
	if cli != nil {
		_ = cli.Close()
	}
}

// Close stops every link.
func (m *LinkManager) Close() {
	m.mu.Lock()
	m.closed = true
	links := make([]*hostLink, 0, len(m.links))
	for _, l := range m.links {
		links = append(links, l)
	}
	m.links = make(map[string]*hostLink)
	m.mu.Unlock()
	for _, l := range links {
		l.stop()
	}
}

func (l *hostLink) set(status, errMsg string) {
	l.mu.Lock()
	l.status = status
	l.err = errMsg
	if status != LinkConnecting {
		l.reconnecting = false
	}
	l.mu.Unlock()
	if status != LinkConnecting {
		l.once.Do(func() { close(l.settled) })
	}
}

// Reconnecting reports whether the host was online and is in its immediate reconnect attempt after a drop.
func (m *LinkManager) Reconnecting(id string) bool {
	m.mu.RLock()
	l := m.links[id]
	m.mu.RUnlock()
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reconnecting
}

// again marks that l is being connected. The reason why the last attempt failed stays until one succeeds: a host that never answers is connecting for most of the time.
func (l *hostLink) again() {
	l.mu.Lock()
	l.status = LinkConnecting
	l.mu.Unlock()
}

func (m *LinkManager) run(ctx context.Context, l *hostLink) {
	// away counts the attempts in a row that found nobody, which those that found a busy host are not.
	attempt, away := 0, 0
	// brief is set while the last connection there was did not last.
	brief := false
	// dropped marks a host as away that drops its connections, and waits. It reports false when the link has ended.
	dropped := func(reason error) bool {
		l.lost(ctx, fmt.Errorf("connection lost: %w", reason))
		m.notify()
		if away == linkLost {
			m.lost(l.config().ServerID)
		}
		return l.waitBackoff(ctx, attempt)
	}
	for ctx.Err() == nil {
		limit := linkConnectTimeout
		// A busy host stays one until an attempt says otherwise.
		if l.busy() {
			limit = busyConnectTimeout
		} else {
			l.again()
			m.notify()
		}
		disconnected := make(chan struct{})
		var reason error
		var once sync.Once
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, limit)
		cli, err := m.connect(cctx, l.config(), func(err error) { once.Do(func() { reason = err; close(disconnected) }) })
		cancel()
		if err != nil {
			attempt++
			if !l.lost(ctx, err) {
				away++
			} else {
				away = 0
			}
			if l.temporary() {
				m.drop(l)
				return
			}
			m.notify()
			if away == linkLost {
				m.lost(l.config().ServerID)
			}
			if !l.waitBackoff(ctx, attempt) {
				return
			}
			continue
		}
		if credential := cli.ServerInfo().IssuedCredential; credential != "" {
			m.keepCredential(l, credential)
		}
		if fatal := m.checkIdentity(l, cli.ServerInfo()); fatal != "" {
			_ = cli.Close()
			l.set(LinkError, fatal)
			if id := l.config().ServerID; id != cli.ServerInfo().ServerID {
				// Another daemon answers in its place, so nothing it said will be corrected any more.
				m.lost(id)
			}
			m.notify()
			// Identity problems need a change of the saved hosts, after which Sync restarts the link; do not spend retries on them.
			<-ctx.Done()
			return
		}
		connectedAt := time.Now()
		if brief && away >= linkLost && !l.temporary() && !lasts(ctx, disconnected) {
			// The host counts as away because it drops every connection. Calling it online for a moment each time would report it as back and as gone again without end.
			_ = cli.Close()
			if ctx.Err() != nil {
				return
			}
			attempt++
			away++
			if !dropped(reason) {
				return
			}
			continue
		}
		now := time.Now().UTC()
		info := cli.ServerInfo()
		l.mu.Lock()
		l.cli = cli
		l.status = LinkOnline
		l.err = ""
		l.busySince = time.Time{}
		l.reconnecting = false
		l.version = info.Version
		l.lastSeen = &now
		l.latency = connectedAt.Sub(start).Milliseconds()
		l.mu.Unlock()
		l.once.Do(func() { close(l.settled) })
		m.notify()
		if m.serve(ctx, l, disconnected) {
			return
		}
		l.mu.Lock()
		if l.cli == cli {
			l.cli = nil
		}
		l.mu.Unlock()
		_ = cli.Close()
		if l.temporary() {
			l.lost(ctx, fmt.Errorf("connection lost: %w", reason))
			m.drop(l)
			return
		}
		if brief = time.Since(connectedAt) < linkQuickRetryMinUptime; !brief {
			attempt, away = 0, 0
		}
		if ranOutOfTime(reason) {
			attempt++
			if !l.lost(ctx, fmt.Errorf("connection lost: %w", reason)) {
				away++
			}
			m.notify()
			if !l.waitBackoff(ctx, attempt) {
				return
			}
			continue
		}
		if brief {
			attempt++
			away++
		}
		if away >= linkLost {
			if !dropped(reason) {
				return
			}
			continue
		}
		// Give a previously online standing link an immediate reconnect before marking it offline, so a single transient socket or SSH drop does not flash offline.
		l.mu.Lock()
		l.status = LinkConnecting
		l.err = ""
		l.reconnecting = true
		l.mu.Unlock()
		m.notify()
		if brief && !l.waitBackoff(ctx, attempt) {
			return
		}
	}
}

// lasts waits until a new connection has been up for linkQuickRetryMinUptime, and reports false when it is lost before.
func lasts(ctx context.Context, disconnected <-chan struct{}) bool {
	t := time.NewTimer(linkQuickRetryMinUptime)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-disconnected:
		return false
	case <-t.C:
		return true
	}
}

// serve waits until the connection of l is lost, and reports true when the link has ended for good instead.
func (m *LinkManager) serve(ctx context.Context, l *hostLink, disconnected <-chan struct{}) bool {
	// A standing link is looked at as well: Sync can make it a temporary one while it is up.
	look := time.NewTicker(linkIdle / 5)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			l.stop()
			return true
		case <-disconnected:
			return false
		case <-look.C:
			if l.idle() {
				m.drop(l)
				return true
			}
		}
	}
}

func (l *hostLink) waitBackoff(ctx context.Context, attempt int) bool {
	delay := time.Duration(attempt) * linkRetryStep
	if delay > linkMaxBackoff {
		delay = linkMaxBackoff
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	case <-l.retry:
		return true
	}
}

// Retry has a standing link that is down try again now, for a host that just came back.
func (m *LinkManager) Retry(id string) {
	m.mu.RLock()
	l := m.links[id]
	m.mu.RUnlock()
	if l == nil {
		return
	}
	select {
	case l.retry <- struct{}{}:
	default:
	}
}

func (m *LinkManager) connect(ctx context.Context, h protocol.ConnectedHost, onDisconnect func(error)) (*client.Client, error) {
	url := strings.TrimSpace(h.URL)
	if url == "" {
		return nil, fmt.Errorf("host %q has no url", h.Name)
	}
	m.mu.RLock()
	selfName, computer := m.selfName, ""
	m.mu.RUnlock()
	if selfName != nil {
		computer = selfName()
	}
	cli := client.New(client.Options{
		URL:        url,
		ClientType: protocol.ClientCLI,
		ClientName: "Kaji host link",
		Computer:   computer,
		AuthToken:  h.AuthToken,
	}, client.EventHandlers{
		OnDisconnect: onDisconnect,
		// With other rights the fleet can be exchanged that could not be before.
		OnAccess: func(protocol.ServerInfoPayload) { m.notify() },
		OnEvent:  func(sm protocol.SessionMessage) { m.dispatchEvent(h.ID, sm) },
		// The client keeps what has a handler of its own from OnEvent.
		OnPlacementUpdate: func(up protocol.PlacementUpdate) {
			if raw, err := jsonv2.Marshal(up); err == nil {
				m.dispatchEvent(h.ID, protocol.SessionMessage{Type: protocol.MsgPlacementUpdate, Data: raw})
			}
		},
	})
	if err := cli.Connect(ctx); err != nil {
		return nil, err
	}
	return cli, nil
}

// keepCredential replaces the pairing invitation a host was added with by the credential the host issued for it, because an invitation works once and the link has to come back.
func (m *LinkManager) keepCredential(l *hostLink, credential string) {
	cfg := l.config()
	// Saved first: should Sync run in between, it starts the link again with the credential and not with the used invitation.
	_, updated, err := m.store.UpdateConnectedHost(cfg.ID, func(h *protocol.ConnectedHost) bool {
		if h.AuthToken != cfg.AuthToken {
			return false
		}
		h.AuthToken = credential
		return true
	})
	if err == nil && !updated {
		// The host was removed or got another credential while the link dialed.
		return
	}
	l.mu.Lock()
	l.cfg.AuthToken = credential
	l.mu.Unlock()
	if err != nil {
		return
	}
	_, _ = m.refreshIndex()
}

// checkIdentity pins the destination serverId on first contact and returns a non-empty error for self, duplicate or changed identities.
func (m *LinkManager) checkIdentity(l *hostLink, info protocol.ServerInfoPayload) string {
	if info.ServerID == "" {
		return "destination did not report a serverId"
	}
	if info.ServerID == m.localServerID {
		return "this host is the local daemon"
	}
	cfg := l.config()
	m.mu.Lock()
	for id, other := range m.links {
		if other == l || id == cfg.ID {
			continue
		}
		other.mu.Lock()
		dup := other.status == LinkOnline && other.serverID == info.ServerID
		other.mu.Unlock()
		if dup {
			// Set before Sync can take the other link away, so it does not miss this one.
			l.mu.Lock()
			l.duplicateOf = id
			l.mu.Unlock()
			m.mu.Unlock()
			if learned, ok := m.storedHost(id); ok && learned.FromFleet && !cfg.FromFleet {
				// The user's own record wins over the learned one. Once that is gone, Sync tries this link again.
				if err := m.store.DeleteConnectedHost(id); err == nil {
					go m.Sync()
				}
			}
			return fmt.Sprintf("duplicate of connected host %q", other.config().Name)
		}
	}
	m.mu.Unlock()

	l.mu.Lock()
	pinned := l.serverID
	l.mu.Unlock()
	if pinned != "" && pinned != info.ServerID {
		return identityChanged(pinned, info.ServerID)
	}
	if pinned == "" {
		// Pin onto the stored record, not the copy the link started with, so name edits made while dialing survive and a host removed meanwhile is not saved back.
		pins := func(h protocol.ConnectedHost) bool {
			// A host that connects elsewhere by now gets its identity from the link that replaces this one.
			return h.URL == cfg.URL && (h.ServerID == "" || h.ServerID == info.ServerID)
		}
		if h, ok := m.storedHost(cfg.ID); ok && pins(h) && !h.FromFleet && !ownedByOneDaemon(h) {
			// A user added this host just now, which also makes this daemon a member again if it was removed before.
			_ = m.store.JoinFleet(info.ServerID)
			_ = m.store.JoinFleet(m.localServerID)
		}
		saved, updated, err := m.store.UpdateConnectedHost(cfg.ID, func(h *protocol.ConnectedHost) bool {
			if !pins(*h) {
				return false
			}
			h.ServerID = info.ServerID
			h.Version = info.Version
			h.Error = ""
			return true
		})
		if updated {
			cfg = saved
			_, _ = m.refreshIndex()
		} else if err == nil {
			cfg.ServerID = info.ServerID
		}
	}
	l.mu.Lock()
	l.cfg = cfg
	l.serverID = info.ServerID
	l.mu.Unlock()
	return ""
}

func identityChanged(pinned, got string) string {
	return fmt.Sprintf("destination identity changed (pinned %s, got %s); update the host with replaceIdentity to accept it", pinned, cmp.Or(got, "none"))
}

func (m *LinkManager) storedHost(id string) (protocol.ConnectedHost, bool) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return protocol.ConnectedHost{}, false
	}
	for _, h := range hosts {
		if h.ID == id {
			return h, true
		}
	}
	return protocol.ConnectedHost{}, false
}

// hostStatus returns the overlaid link status for one host without allocating a slice copy.
func (m *LinkManager) hostStatus(h protocol.ConnectedHost) string {
	if h.Disabled {
		return LinkDisabled
	}
	m.mu.RLock()
	l := m.links[h.ID]
	seen, known := m.reported[h.ServerID]
	m.mu.RUnlock()
	if l == nil && !known {
		return h.Status
	}
	if l == nil || known && (l.opening() || seen.Online && !l.settledItself()) {
		if seen.Online {
			return LinkOnline
		}
		return LinkOffline
	}
	l.mu.Lock()
	st := l.status
	l.mu.Unlock()
	return st
}

// Overlay merges live link status into saved host records.
func (m *LinkManager) Overlay(hosts []protocol.ConnectedHost) []protocol.ConnectedHost {
	out := make([]protocol.ConnectedHost, len(hosts))
	copy(out, hosts)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range out {
		if out[i].Disabled {
			out[i].Status = LinkDisabled
			continue
		}
		l := m.links[out[i].ID]
		// A link that is only opening says less than the control computer.
		seen, known := m.reported[out[i].ServerID]
		if l == nil && !known {
			continue
		}
		if l == nil || known && (l.opening() || seen.Online && !l.settledItself()) {
			out[i].Status = LinkOffline
			if seen.Online {
				out[i].Status = LinkOnline
			}
			out[i].Version = cmp.Or(seen.Version, out[i].Version)
			continue
		}
		l.mu.Lock()
		out[i].Status = l.status
		out[i].Error = l.err
		if l.serverID != "" {
			out[i].ServerID = l.serverID
		}
		if l.version != "" {
			out[i].Version = l.version
		}
		if l.lastSeen != nil {
			out[i].LastSeenAt = l.lastSeen
		}
		if l.latency > 0 {
			out[i].LatencyMs = l.latency
		}
		l.mu.Unlock()
	}
	return out
}

// Resolve finds a saved host by id, pinned serverId, or name.
func (m *LinkManager) Resolve(ref string) (protocol.ConnectedHost, bool) {
	if len(ref) > 0 && (ref[0] <= ' ' || ref[len(ref)-1] <= ' ') {
		ref = strings.TrimSpace(ref)
	}
	if ref == "" {
		return protocol.ConnectedHost{}, false
	}
	idx := m.index.Load()
	if idx == nil {
		if _, err := m.refreshIndex(); err != nil {
			return protocol.ConnectedHost{}, false
		}
		idx = m.index.Load()
	}
	if h, ok := idx.byExact[ref]; ok {
		return h, true
	}
	nameKey := ref
	for i := 0; i < len(ref); i++ {
		if (ref[i] >= 'A' && ref[i] <= 'Z') || ref[i] >= 0x80 {
			nameKey = strings.ToLower(ref)
			break
		}
	}
	if h, ok := idx.byName[nameKey]; ok {
		return h, true
	}
	return protocol.ConnectedHost{}, false
}

// onlineHost is a host whose link is up.
type onlineHost struct {
	host protocol.ConnectedHost
	cli  *client.Client
}

func (m *LinkManager) online() []onlineHost {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []onlineHost
	for _, l := range m.links {
		l.mu.Lock()
		if l.status == LinkOnline && l.cli != nil {
			out = append(out, onlineHost{host: l.cfg, cli: l.cli})
		}
		l.mu.Unlock()
	}
	return out
}

// Online lists the IDs of the saved hosts whose link is up.
func (m *LinkManager) Online() []string {
	hosts := m.online()
	ids := make([]string, len(hosts))
	for i, h := range hosts {
		ids[i] = h.host.ID
	}
	return ids
}

// reportedOnline maps serverId -> version for hosts this daemon still considers reachable (online, busy, or immediately reconnecting after being online), so peers do not mark a busy or briefly reconnecting host offline and pile on with redundant dials.
func (m *LinkManager) reportedOnline() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out map[string]string
	for _, l := range m.links {
		l.mu.Lock()
		ok := (l.status == LinkOnline && l.cli != nil) || l.status == LinkBusy || l.reconnecting
		serverID := cmp.Or(l.serverID, l.cfg.ServerID)
		version := l.version
		if l.cli != nil {
			version = cmp.Or(l.cli.ServerInfo().Version, version)
		}
		l.mu.Unlock()
		if !ok || serverID == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[serverID] = version
	}
	return out
}

// answers reports whether the daemon with this serverId is at url and lets this one in without a credential.
func (m *LinkManager) answers(ctx context.Context, url, serverID string) bool {
	ctx, cancel := context.WithTimeout(ctx, linkConnectTimeout)
	defer cancel()
	cli := client.New(client.Options{URL: url, ClientType: protocol.ClientCLI, ClientName: "Kaji host link"}, client.EventHandlers{})
	if err := cli.Connect(ctx); err != nil {
		return false
	}
	defer cli.Close()
	return cli.ServerInfo().ServerID == serverID
}

func (l *hostLink) opening() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.onDemand && l.status == LinkConnecting
}

// settledItself reports whether l knows more than the control computer says: it is connected, or was refused, which the user has to hear of.
func (l *hostLink) settledItself() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status == LinkOnline || l.status == LinkError
}

// IsLocal reports whether ref names the local daemon (empty, its serverId, or "local").
func (m *LinkManager) IsLocal(ref string) bool {
	ref = strings.TrimSpace(ref)
	return ref == "" || ref == m.localServerID || strings.EqualFold(ref, "local")
}

// Dial returns the client of the link to a host and opens one first when there is none.
func (m *LinkManager) Dial(ctx context.Context, ref string) (*client.Client, protocol.ConnectedHost, error) {
	cli, h, again, err := m.dial(ctx, ref)
	if again {
		// The link that was there closed at this moment, because nobody had used it.
		cli, h, _, err = m.dial(ctx, ref)
	}
	return cli, h, err
}

func (m *LinkManager) dial(ctx context.Context, ref string) (cli *client.Client, h protocol.ConnectedHost, again bool, err error) {
	h, ok := m.Resolve(ref)
	if !ok {
		return nil, h, false, fmt.Errorf("connected host %q %w", ref, protocol.ErrHostNotFound)
	}
	m.mu.Lock()
	l, opened := m.links[h.ID], false
	if l == nil && !h.Disabled && !m.closed {
		l, opened = m.startLocked(h, true), true
	}
	m.mu.Unlock()
	if l == nil {
		cli, h, err = m.Client(ref)
		return cli, h, false, err
	}
	l.mu.Lock()
	l.used = time.Now()
	wait := l.onDemand
	l.mu.Unlock()
	if opened {
		m.notify()
	}
	if wait {
		select {
		case <-ctx.Done():
			return nil, h, false, ctx.Err()
		case <-l.settled:
		}
	}
	cli, h, err = l.client(h)
	return cli, h, err != nil && wait && !opened, err
}

// Client returns the client of the link to a host, if that is up.
func (m *LinkManager) Client(ref string) (*client.Client, protocol.ConnectedHost, error) {
	h, ok := m.Resolve(ref)
	if !ok {
		return nil, protocol.ConnectedHost{}, fmt.Errorf("connected host %q %w", ref, protocol.ErrHostNotFound)
	}
	m.mu.RLock()
	l := m.links[h.ID]
	m.mu.RUnlock()
	if l == nil {
		if h.Disabled {
			return nil, h, fmt.Errorf("%w: %s %w", ErrHostNotConnected, h.Name, protocol.ErrHostDisabled)
		}
		return nil, h, fmt.Errorf("%w: %s", ErrHostNotConnected, h.Name)
	}
	return l.client(h)
}

func (l *hostLink) client(h protocol.ConnectedHost) (*client.Client, protocol.ConnectedHost, error) {
	l.mu.Lock()
	cli, reason := l.cli, l.err
	l.mu.Unlock()
	if cli == nil || !cli.Connected() {
		if reason != "" {
			return nil, h, fmt.Errorf("%w: %s: %s", ErrHostNotConnected, h.Name, reason)
		}
		return nil, h, fmt.Errorf("%w: %s", ErrHostNotConnected, h.Name)
	}
	return cli, h, nil
}

// Call forwards one session RPC to a connected host over its link, which it opens when there is none.
func (m *LinkManager) Call(ctx context.Context, ref, msgType string, req, out any) error {
	cli, _, err := m.Dial(ctx, ref)
	if err != nil {
		return err
	}
	return cli.Call(ctx, msgType, req, out)
}
