package state

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/system/demohost"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// deviceName is the name this app reports to daemons in its hello, shown in their connected-devices list; KAJI_DEVICE_NAME overrides the hostname.
func deviceName() string {
	if n := strings.TrimSpace(os.Getenv("KAJI_DEVICE_NAME")); n != "" {
		return n
	}
	// Phones do not tell apps their name.
	if h, err := os.Hostname(); err == nil && h != "" && h != "localhost" {
		return strings.TrimSuffix(h, ".local")
	}
	switch runtime.GOOS {
	case "ios":
		return "iOS"
	case "android":
		return "Android"
	}
	return "Kaji"
}

// HostTransportSSH marks a host reached through the system ssh client (Paseo transportType "ssh").
const HostTransportSSH = "ssh"

// HostWorkspace is a workspace of a saved host other than the active one, shown in the sidebar with that host's badge (Paseo use-host-badges / aggregated workspaces).
type HostWorkspace struct {
	HostID    string
	HostName  string
	HostColor string
	// ServerID is the host daemon's serverId, which names it among the local daemon's connected hosts.
	ServerID  string
	Workspace protocol.Workspace
}

// HostGroup is a host other than the active one with its workspaces, as the sidebar shows it.
type HostGroup struct {
	ID, Name, Color string
	// Offline says that the host is out of reach; its workspaces are the last ones it listed.
	Offline    bool
	Workspaces []HostWorkspace
}

// hostGroupsOpen is how many other hosts the sidebar opens the groups of by itself. With more, they would push each other and the active host's workspaces out of view.
const hostGroupsOpen = 2

// HostFolded reports whether the sidebar shows only the name of host id's group (tracked): as the user left it, else when there are more than hostGroupsOpen, unless the list is filtered, which leaves only what matches.
func (sh *ShellUIState) HostFolded(id string) bool {
	if folded, chosen := sh.hostFoldChoice(id); chosen {
		return folded
	}
	others := 0
	for _, h := range sh.app.Hosts.Get() {
		if h.ID != sh.app.ActiveHostID.Get() {
			others++
		}
	}
	return others > hostGroupsOpen && sh.app.SidebarFilter.Get() == ""
}

// hostFoldChoice is whether the user folded or opened host id's group, and whether they did either (tracked).
func (sh *ShellUIState) hostFoldChoice(id string) (folded, chosen bool) {
	for _, k := range sh.CollapsedSections.Get() {
		switch k {
		case "host:" + id:
			return true, true
		case "host-open:" + id:
			return false, true
		}
	}
	return false, false
}

// FleetHostFolded reports whether the phone shows only the name of h, one of FleetHosts (tracked): as the user left it, else when there are more than hostGroupsOpen and nothing there works or waits for the user. A fleet has too many computers to open them all, and what goes on has to show.
func (sh *ShellUIState) FleetHostFolded(h HostGroup) bool {
	if folded, chosen := sh.hostFoldChoice(h.ID); chosen {
		return folded
	}
	if sh.app.SidebarFilter.Get() != "" {
		return false
	}
	count := 0
	if sh.app.fleetHostCount != nil {
		count = sh.app.fleetHostCount.Get()
	} else {
		count = len(sh.app.FleetHosts(""))
	}
	if count <= hostGroupsOpen {
		return false
	}
	for i := range h.Workspaces {
		kind, _ := sh.app.HostWorkspaceAttention(h.Workspaces[i])
		if kind <= AttentionWorking {
			return false
		}
	}
	return true
}

// ToggleHost folds or opens host id's group and remembers it across launches.
func (sh *ShellUIState) ToggleHost(id string) {
	sh.FoldHost(id, !core.Untracked(sh.app.Scope, func() bool { return sh.HostFolded(id) }))
}

// FoldHost folds or opens host id's group and remembers it across launches.
func (sh *ShellUIState) FoldHost(id string, fold bool) {
	next := "host-open:" + id
	if fold {
		next = "host:" + id
	}
	_ = sh.CollapsedSections.Update(func(list []string) []string {
		list = slices.DeleteFunc(slices.Clone(list), func(k string) bool { return k == "host:"+id || k == "host-open:"+id })
		return append(list, next)
	})
}

// savedAgain are the saved hosts of sessions that are only another way to a computer: to the active one, or to one that another saved host stands for, chosen as RemoteHosts does (tracked). It is nil while every computer is saved once.
func (s *AppState) savedAgain(sessions map[string]RemoteHost) map[string]bool {
	self := s.activeServer()
	shown := make(map[string]RemoteHost, len(sessions))
	var again map[string]bool
	leave := func(id string) {
		if again == nil {
			again = map[string]bool{}
		}
		again[id] = true
	}
	for id, h := range sessions {
		if h.Hub || h.ServerID == "" {
			continue
		}
		other, ok := shown[h.ServerID]
		switch {
		case h.ServerID == self:
			leave(id)
		case !ok:
			shown[h.ServerID] = h
		case h.showsBefore(other):
			leave(other.ID)
			shown[h.ServerID] = h
		default:
			leave(id)
		}
	}
	return again
}

// OtherHosts are the saved hosts besides the active one, by name, with the workspaces query leaves of each (tracked). A computer that is saved twice is there once. A host in reach is there without workspaces too, so that one can start on it, but not while query narrows the list.
func (s *AppState) OtherHosts(query string) []HostGroup {
	sessions := s.RemoteSessions.Get()
	matcher := NewSearchMatcher(query)
	all := s.RemoteWorkspaces.Get()
	again := s.savedAgain(sessions)
	var out []HostGroup
	index := map[string]int{}
	for i := range all {
		hw := &all[i]
		if again[hw.HostID] {
			continue
		}
		if !matcher.Empty() && !matcher.Matches3(hw.Workspace.Title, hw.Workspace.Branch, hw.HostName) {
			continue
		}
		at, ok := index[hw.HostID]
		if !ok {
			at = len(out)
			index[hw.HostID] = at
			out = append(out, HostGroup{ID: hw.HostID, Name: hw.HostName, Color: hw.HostColor, Offline: sessions[hw.HostID].Status == RemoteOffline})
		}
		out[at].Workspaces = append(out[at].Workspaces, *hw)
	}
	if matcher.Empty() {
		for _, h := range s.RemoteHosts() {
			if _, ok := index[h.ID]; !ok && !h.Hub && h.Status != RemoteOffline {
				out = append(out, HostGroup{ID: h.ID, Name: h.Name, Color: h.Color})
			}
		}
	}
	sortHostGroups(out)
	return out
}

func sortHostGroups(list []HostGroup) {
	if len(list) <= 1 {
		return
	}
	slices.SortStableFunc(list, func(a, b HostGroup) int {
		return cmp.Or(compareFoldASCII(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
}

// countFleetHosts computes len(s.FleetHosts("")) without allocating workspace slices or sorting.
func (s *AppState) countFleetHosts() int {
	remoteSessions := s.RemoteSessions.Get()
	all := s.RemoteWorkspaces.Get()
	remoteHosts := s.RemoteHosts()
	again := s.savedAgain(remoteSessions)
	groups := make(map[string]struct{}, len(remoteHosts)+4)
	for i := range all {
		if !again[all[i].HostID] {
			groups[all[i].HostID] = struct{}{}
		}
	}
	for i := range remoteHosts {
		h := &remoteHosts[i]
		if !h.Hub && h.Status != RemoteOffline {
			groups[h.ID] = struct{}{}
		}
	}
	hubAdded := 0
	for i := range remoteHosts {
		h := &remoteHosts[i]
		if !h.Hub {
			continue
		}
		if h.ServerID != "" {
			for id := range groups {
				if remoteSessions[id].ServerID == h.ServerID {
					delete(groups, id)
				}
			}
		}
		hasWS := false
		for j := range h.Workspaces {
			if !h.Workspaces[j].Archived {
				hasWS = true
				break
			}
		}
		if !hasWS && h.Status == RemoteOffline {
			continue
		}
		hubAdded++
	}
	return len(groups) + hubAdded
}

// FleetHosts are OtherHosts together with the hosts that the app reaches only through a computer linked to them, each once (tracked). A phone is paired with one computer of a fleet and has no other way to the rest.
func (s *AppState) FleetHosts(query string) []HostGroup {
	out := s.OtherHosts(query)
	matcher := NewSearchMatcher(query)
	remoteSessions := s.RemoteSessions.Get()
	remoteHosts := s.RemoteHosts()
	for i := range remoteHosts {
		h := &remoteHosts[i]
		if !h.Hub {
			continue
		}
		// RemoteHosts names a saved host by its link while only that is up.
		if h.ServerID != "" {
			out = slices.DeleteFunc(out, func(g HostGroup) bool { return remoteSessions[g.ID].ServerID == h.ServerID })
		}
		g := HostGroup{ID: h.ID, Name: h.Name, Color: h.Color, Offline: h.Status == RemoteOffline}
		for j := range h.Workspaces {
			w := &h.Workspaces[j]
			if !w.Archived && (matcher.Empty() || matcher.Matches3(w.Title, w.Branch, h.Name)) {
				g.Workspaces = append(g.Workspaces, HostWorkspace{HostID: h.ID, HostName: h.Name, HostColor: h.Color, ServerID: h.ServerID, Workspace: *w})
			}
		}
		if len(g.Workspaces) == 0 && (g.Offline || !matcher.Empty()) {
			continue
		}
		sortHostWorkspaces(g.Workspaces)
		out = append(out, g)
	}
	sortHostGroups(out)
	return out
}

// MultiHost reports whether the app knows another host besides the active one (tracked).
func (s *AppState) MultiHost() bool { return len(s.Hosts.Get()) > 1 || len(s.linkedHosts()) > 0 }

type remoteHostWSKindEntry struct {
	sessPtr *protocol.SessionSnapshot
	sessLen int
	byWS    map[string]AttentionKind
	blocked map[string]bool
}

type remoteWSKindIndex struct {
	hosts map[string]remoteHostWSKindEntry
}

func buildRemoteWSKindIndex(prev remoteWSKindIndex, hosts map[string]RemoteHost) remoteWSKindIndex {
	if len(hosts) == 0 {
		return remoteWSKindIndex{}
	}
	next := make(map[string]remoteHostWSKindEntry, len(hosts))
	for id, h := range hosts {
		ptr := sliceHead(h.Sessions)
		n := len(h.Sessions)
		if old, ok := prev.hosts[id]; ok && old.sessPtr == ptr && old.sessLen == n {
			next[id] = old
			continue
		}
		var byWS map[string]AttentionKind
		var blocked map[string]bool
		for i := range h.Sessions {
			a := &h.Sessions[i]
			if a.Archived || a.WorkspaceID == "" {
				continue
			}
			k := sessionAttentionPtr(a)
			if SessionBlocked(a) {
				if blocked == nil {
					blocked = map[string]bool{}
				}
				blocked[a.WorkspaceID] = true
			}
			if k == AttentionIdle {
				continue
			}
			if byWS == nil {
				byWS = make(map[string]AttentionKind, min(n, 32))
			}
			if cur, exists := byWS[a.WorkspaceID]; !exists || k < cur {
				byWS[a.WorkspaceID] = k
			}
		}
		next[id] = remoteHostWSKindEntry{sessPtr: ptr, sessLen: n, byWS: byWS, blocked: blocked}
	}
	return remoteWSKindIndex{hosts: next}
}

// HostWorkspaceAttention is the attention kind of another host's workspace, as WorkspaceAttentionKind is of the active host's, and whether that host is out of reach, which leaves the kind at what it last was (tracked).
func (s *AppState) HostWorkspaceAttention(hw HostWorkspace) (kind AttentionKind, offline bool) {
	h := s.RemoteSessions.Get()[hw.HostID]
	offline = h.Status == RemoteOffline
	if hw.Workspace.Archived {
		return AttentionIdle, offline
	}
	if hw.Workspace.IsSnoozed(time.Now()) {
		return AttentionSnoozed, offline
	}
	if s.remoteWSKind != nil {
		if entry, ok := s.remoteWSKind.Get().hosts[hw.HostID]; ok && entry.byWS != nil {
			if k, found := entry.byWS[hw.Workspace.ID]; found {
				return k, offline
			}
		}
		return AttentionIdle, offline
	}
	kind, _, _ = WorkspaceAttention(hw.Workspace, h.Sessions, time.Now())
	return kind, offline
}

// SessionBlocked reports whether a stopped after saying what it needs, which counts apart from what waits for an answer.
func SessionBlocked(a *protocol.SessionSnapshot) bool {
	return a.Progress != nil && protocol.SessionHookState(*a) == protocol.HookStateBlocked
}

// HostWorkspaceBlocked reports whether a session in another host's workspace is blocked (tracked).
func (s *AppState) HostWorkspaceBlocked(hw HostWorkspace) bool {
	if s.remoteWSKind != nil {
		return s.remoteWSKind.Get().hosts[hw.HostID].blocked[hw.Workspace.ID]
	}
	list := s.RemoteSessions.Get()[hw.HostID].Sessions
	for i := range list {
		if list[i].WorkspaceID == hw.Workspace.ID && !list[i].Archived && SessionBlocked(&list[i]) {
			return true
		}
	}
	return false
}

// sshProxy is a running SSH endpoint for one host; the desktop build uses pkg/sshtunnel.
type sshProxy interface {
	URL() string
	FailureDetail() string
	Close()
}

type backgroundHost struct {
	host   HostEntry
	cancel context.CancelFunc
	// cli is the live session while connected; hostExtState.mu guards it.
	cli *client.Client
	// wake ends the wait for the next dial.
	wake chan struct{}
	// hb asks the connected background session to report presence now.
	hb chan struct{}
}

// hostExtState holds connection resources that live outside the active-host client: SSH proxies and background sessions of the other saved hosts.
type hostExtState struct {
	mu  sync.Mutex
	ssh map[string]sshProxy
	bg  map[string]*backgroundHost
	// roads are the ways to the paired hosts by ID (host_roads.go).
	roads map[string]*hostRoads
	// ready are connections by host ID that wait for the next dial (conn_lost.go).
	ready map[string]relay.Transport
	// setups holds the running and finished setups by SSH target (host_upgrade.go).
	setups map[string]*hostSetup
	demo   *demohost.Host // demo.go
}

// sshTarget returns the validated SSH target of a host.
func (h HostEntry) sshTarget() sshtunnel.Target {
	return sshtunnel.Target{Host: h.SSHTarget, SSHPort: h.SSHPort, DaemonPort: h.DaemonPort}
}

// hostKey identifies a host's connection configuration; a change restarts its background session. It also names the keychain entry of the host's credential, so the empty third part, once the relay address, has to stay.
func hostKey(h HostEntry) string {
	return strings.Join([]string{h.URL, h.Token, "", h.PubKey, h.Transport, h.SSHTarget, fmt.Sprint(h.SSHPort), fmt.Sprint(h.DaemonPort)}, "|")
}

// errHostNeedsPairing reports a saved host that was only reachable through the relay Kaji no longer has.
var errHostNeedsPairing = errors.New("host has no address; pair it again over Tailscale")

func (h HostEntry) needsPairing() bool {
	return h.URL == "" && !h.IsLocal && h.Transport != HostTransportSSH && h.Transport != protocol.SessionTransportVia
}

// lacksTunnelPassword reports an AnyTLS host whose password the keychain no longer has.
func (h HostEntry) lacksTunnelPassword() bool {
	return h.Transport == HostTransportAnyTLS && h.TunnelPassword == ""
}

// canReconnect reports whether h can be dialed without the user: it has an address and the credential its pairing stored.
func (h HostEntry) canReconnect() bool {
	return !h.needsPairing() && !h.lacksTunnelPassword() && (h.Token != "" || !h.HasCredential && h.Transport != protocol.SessionTransportTailscale)
}

// listedInBackground reports whether a background session keeps h listed while another host is active. Only the foreground connection may exchange an invitation for a durable device credential.
func (h HostEntry) listedInBackground() bool {
	return h.URL != "" && h.canReconnect() && !strings.HasPrefix(h.Token, protocol.InvitationTokenPrefix)
}

// ActiveHostNeedsPairing reports whether only pairing the current host again brings it back: it has no address left to dial, its credential is gone, or it no longer takes it (tracked).
func (s *AppState) ActiveHostNeedsPairing() bool {
	id := s.ActiveHostID.Get()
	if id != "" && s.RefusedHostID.Get() == id {
		return true
	}
	for _, h := range s.Hosts.Get() {
		if h.ID == id {
			return h.needsPairing() || h.lacksTunnelPassword() || h.HasCredential && h.Token == "" && h.Transport != HostTransportSSH
		}
	}
	return false
}

// decodeSavedHosts reads the persisted hosts. A host paired through the former relay kept the relay's address as its own, which must never be dialed: it would hand the host's credential to the relay.
func decodeSavedHosts(raw string) []HostEntry {
	var saved []struct {
		HostEntry
		RelayURL string `json:"relayUrl"`
	}
	if unmarshalJSONString(raw, &saved) != nil {
		return nil
	}
	hosts := make([]HostEntry, 0, len(saved))
	for _, h := range saved {
		if h.RelayURL != "" && h.URL == h.RelayURL {
			h.URL = ""
		}
		hosts = append(hosts, h.HostEntry)
	}
	return hosts
}

// routedURL stands for the address of a host whose connection a dialer opens through another daemon.
const routedURL = "ws://routed/ws"

// resolveDialURL returns the WebSocket URL for a host, starting its SSH proxy when the host uses SSH.
func (s *AppState) resolveDialURL(host HostEntry) (string, error) {
	if host.Transport != HostTransportSSH {
		if host.needsPairing() {
			return "", errHostNeedsPairing
		}
		if host.Transport == protocol.SessionTransportVia {
			return routedURL, nil // hostDialer opens the connection
		}
		return host.dialURL()
	}
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[host.ID]
	s.hostExt.mu.Unlock()
	if p != nil {
		return p.URL(), nil
	}
	// It reads ssh's config, which may run commands of the user.
	p, err := startSSHProxy(host.sshTarget())
	if err != nil {
		return "", err
	}
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if s.hostExt.ssh == nil {
		s.hostExt.ssh = make(map[string]sshProxy)
	}
	if other := s.hostExt.ssh[host.ID]; other != nil {
		p.Close()
		return other.URL(), nil
	}
	s.hostExt.ssh[host.ID] = p
	return p.URL(), nil
}

// sshFailure enriches a connect error with the ssh client's own explanation.
func (s *AppState) sshFailure(host HostEntry, err error) error {
	if host.Transport != HostTransportSSH || err == nil {
		return err
	}
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[host.ID]
	s.hostExt.mu.Unlock()
	if p != nil {
		if detail := p.FailureDetail(); detail != "" {
			return fmt.Errorf("ssh %s: %s", host.SSHTarget, detail)
		}
	}
	return err
}

func (s *AppState) closeSSHProxy(hostID string) {
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[hostID]
	delete(s.hostExt.ssh, hostID)
	s.hostExt.mu.Unlock()
	if p != nil {
		p.Close()
	}
}

func (s *AppState) shutdownHostExt() {
	s.hostExt.mu.Lock()
	proxies := s.hostExt.ssh
	bgs := s.hostExt.bg
	s.hostExt.ssh = nil
	s.hostExt.bg = nil
	s.hostExt.mu.Unlock()
	for _, b := range bgs {
		b.cancel()
	}
	for _, p := range proxies {
		p.Close()
	}
}

// AddSSHHost saves a host reached over SSH, one that is saved already only once, and connects to it; password is the remote daemon's password (sent verbatim as the auth token, as the daemon compares it), not an SSH login password, since the SSH leg uses the system client's keys and agent.
func (s *AppState) AddSSHHost(name, target string, sshPort, daemonPort int, password string) error {
	t, err := sshtunnel.ParseURI(target)
	if err != nil {
		return err
	}
	if sshPort != 0 {
		t.SSHPort = sshPort
	}
	if daemonPort != 0 {
		t.DaemonPort = daemonPort
	}
	if t, err = t.Normalize(); err != nil {
		return err
	}
	named := strings.TrimSpace(name) != ""
	if !named {
		name = t.Host
	}
	host := HostEntry{
		ID:         "host-" + uuid.NewString()[:8],
		Name:       strings.TrimSpace(name),
		URL:        t.URI(),
		Token:      password,
		Color:      "amber",
		Transport:  HostTransportSSH,
		SSHTarget:  t.Host,
		SSHPort:    t.SSHPort,
		DaemonPort: t.DaemonPort,
	}
	hosts := s.Hosts.GetUntracked()
	if i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.Transport == HostTransportSSH && h.sshTarget() == t }); i >= 0 {
		known := hosts[i]
		if named {
			known.Name = host.Name
		}
		if password != "" {
			known.Token, known.HasCredential = password, false
		}
		host = known
	}
	s.saveAndConnectHost(host)
	return nil
}

// afterHostConnected runs once the active host is connected: it observes connected clients, loads the host's keep-awake status and busy report and refreshes the background sessions of the other saved hosts.
func (s *AppState) afterHostConnected(cl *client.Client) {
	s.refreshKeepAwake(cl)
	s.refreshDaemonBusy(cl)
	s.refreshScheduleRuntime(cl)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if snap, err := cl.ListConnectedClients(ctx, false, true); err == nil {
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.ConnectedClients.Set(snap.Sessions)
				}
			})
		}
		s.Shell.refreshChangeRequestWatches(ctx)
	}()
	s.Scope.Post(s.SyncBackgroundHosts)
	s.Scope.Post(s.Mirror.Refresh)
	s.Scope.Post(s.refreshSwarms)
	s.Resources.loadPressure(cl)
	s.RemoteDesktop.afterConnect(cl)
	s.StudioCompany.load(cl)
}

// handleHostExtEvent receives push events without a dedicated client handler.
func (s *AppState) handleHostExtEvent(sm protocol.SessionMessage) {
	s.handleHostExtEventFrom(nil, sm)
}

func (s *AppState) handleHostExtEventFrom(cl *client.Client, sm protocol.SessionMessage) {
	sameClient := func() bool { return cl == nil || s.Client() == cl }
	switch sm.Type {
	case protocol.MsgDaemonClientsChanged:
		var snap protocol.ConnectedClientsSnapshot
		if unmarshalJSON(sm.Data, &snap) == nil {
			s.Scope.Post(func() {
				if sameClient() {
					s.ConnectedClients.Set(snap.Sessions)
				}
			})
		}
	case protocol.MsgHubHostsChanged:
		var hosts []protocol.ConnectedHost
		if unmarshalJSON(sm.Data, &hosts) == nil {
			s.Scope.Post(func() {
				if !sameClient() {
					return
				}
				s.hubHostPushes++
				s.HubHosts.Set(knownHosts(hosts))
				if s.ActiveHostID.GetUntracked() == localHostID && s.Mirror != nil {
					s.Mirror.Hosts.Set(hosts)
				}
			})
		}
	case protocol.MsgMirrorChanged:
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() == localHostID {
				s.Mirror.handleLocalEvent(sm)
			}
		})
	case protocol.MsgTunnelExposureChanged:
		s.Scope.Post(func() {
			if sameClient() {
				s.refreshTunnelsAndHub()
			}
		})
	case protocol.MsgSharedPagesChangedEvent:
		s.Scope.Post(s.SharedPages.Refresh)
	case protocol.MsgStudioProfileEvent:
		s.StudioCompany.handleEvent(sm.Data)
	case protocol.MsgPhoneUIChanged:
		var ui protocol.PhoneUI
		if unmarshalJSON(sm.Data, &ui) == nil {
			s.Scope.Post(func() {
				if sameClient() {
					s.ComputerUI.take(ui)
				}
			})
		}
	case protocol.MsgKeepAwakeChanged:
		s.handleKeepAwakeChanged(sm.Data)
	case protocol.MsgDaemonBusyChanged:
		s.handleDaemonBusyChanged(sm.Data)
	case protocol.MsgScheduleRuntimeSnapshot:
		s.handleScheduleRuntime(sm.Data)
	case protocol.MsgAgentWorkerEvent:
		s.handleAgentWorker(sm.Data)
	case protocol.MsgSessionPRRefsEvent:
		var update protocol.SessionPRRefsUpdate
		if unmarshalJSON(sm.Data, &update) == nil {
			s.Scope.Post(func() { s.applySessionPRRefs(update) })
		}
	case protocol.MsgChangeRequestWatchesEvent:
		var watches []protocol.ChangeRequestWatch
		if unmarshalJSON(sm.Data, &watches) == nil {
			s.Scope.Post(func() { s.Shell.ChangeRequestWatches.Set(watches) })
		}
	case protocol.MsgBoardChangedEvent:
		var ev protocol.BoardChanged
		if unmarshalJSON(sm.Data, &ev) == nil {
			s.Scope.Post(func() { s.Boards.apply(ev) })
		}
	case protocol.MsgTasksChangedEvent:
		s.Scope.Post(s.TaskBoard.changed)
	case protocol.MsgReviewNotesEvent:
		var update protocol.ReviewNotesUpdate
		if unmarshalJSON(sm.Data, &update) == nil {
			s.Scope.Post(func() { s.ReviewNotes.apply(update) })
		}
	case protocol.MsgReviewUpdatedEvent:
		var run protocol.ReviewRun
		if unmarshalJSON(sm.Data, &run) == nil {
			s.Scope.Post(func() { s.Reviews.apply(run) })
		}
	case protocol.MsgBotsOrderedEvent:
		var ev protocol.BotsOrderedEvent
		if unmarshalJSON(sm.Data, &ev) == nil {
			s.Scope.Post(func() { s.Bots.ApplyOrder(ev.BotIDs) })
		}
	case protocol.MsgPromptsChangedEvent:
		s.Scope.Post(s.Prompts.Refresh)
	case protocol.MsgRulesChangedEvent:
		s.Scope.Post(s.LoadRules)
	case protocol.MsgRemoteDesktopSessionsEvent:
		var st protocol.RemoteDesktopStatus
		if unmarshalJSON(sm.Data, &st) == nil {
			s.Scope.Post(func() { s.RemoteDesktop.applySessionsEvent(st) })
		}
	case protocol.MsgProjectRemovedEvent:
		s.Scope.Post(func() { s.projectRemoved("", sm.Data) })
	case protocol.MsgSwarmsChangedEvent:
		s.Scope.Post(s.refreshSwarms)
	case protocol.MsgCanvasFrameEvent:
		s.applyCanvasFrame(sm)
	case protocol.MsgHostPressureEvent:
		var ev protocol.HostPressureEvent
		if unmarshalJSON(sm.Data, &ev) == nil {
			s.Scope.Post(func() { s.Resources.applyPressureEvent(ev) })
		}
	case protocol.MsgSessionMoveProgress:
		var snap protocol.SessionMoveSnapshot
		if unmarshalJSON(sm.Data, &snap) == nil {
			s.Scope.Post(func() { s.SessionMove.applyProgress(snap) })
		}
	}
}

// DisconnectClient closes another session on the active daemon.
func (s *AppState) DisconnectClient(sessionID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: sessionID}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// swapHostLists gives the lists and the selection to host id, "" for none, which is about to become the active one: until it answers they hold what its background session read last. What the active host listed stays in reach among the other hosts, when a background session goes on listing it.
func (s *AppState) swapHostLists(id string) {
	active, next := s.ActiveHostID.GetUntracked(), s.RemoteSessions.GetUntracked()[id]
	from, saved := s.savedHost(active)
	left := RemoteHost{ID: from.ID, Name: cmp.Or(ReadableHostName(from.Name, from.URL), from.ID), Color: from.Color, ServerID: cmp.Or(s.ServerInfo.GetUntracked().ServerID, from.server()), Status: RemoteOffline, Lost: s.LostAt.GetUntracked()}
	if s.ConnStatus.GetUntracked() == "connected" || s.regaining.GetUntracked() {
		// Its background session is about to be dialed, and a connection that was just lost has its time to come back there.
		left.Status, left.Lost = RemoteStale, s.Scope.Now()
	}
	left.Projects = slices.Clone(s.Projects.GetUntracked())
	left.Workspaces = slices.DeleteFunc(slices.Clone(s.Workspaces.GetUntracked()), func(w protocol.Workspace) bool { return w.Archived })
	left.Sessions = slices.DeleteFunc(slices.Clone(s.Sessions.GetUntracked()), func(a protocol.SessionSnapshot) bool { return a.Archived })
	left.Bots = slices.Clone(s.Bots.Bots.GetUntracked())
	left.Alerts = protocol.AutomationAlerts(s.Schedules.GetUntracked(), s.WorkflowRuns.GetUntracked(), s.Bots.Bots.GetUntracked())

	kept := saved && from.listedInBackground()
	if d := s.dialed.GetUntracked(); !saved && d.ID == active && left.ServerID != "" {
		// Nothing but the links of the next computer leads back to one that is not saved.
		left.ID, left.Name, left.Color, left.Hub = d.ID, cmp.Or(ReadableHostName(d.Name, d.URL), d.ID), d.Color, true
	}
	carried := s.carryFleet(id, left)

	s.leaveWorkspace()
	// Clones, as an update changes the list of the active host in place.
	s.Workspaces.Set(slices.Clone(next.Workspaces))
	s.Sessions.Set(slices.Clone(next.Sessions))
	s.Labels.Set(nil)
	s.Schedules.Set(nil)
	s.mu.Lock()
	shown := s.scheduleRunsFor
	s.mu.Unlock()
	s.clearScheduleRuns(shown)
	s.Swarms.Set(nil)
	s.Terminals.Set(nil)
	s.forgetWaitingTerminals()
	s.Bots.StudioItems.Set(nil)
	// A new session must not go to a bot of the host the app leaves, which the next one does not know.
	s.Bots.Bots.Set(nil)
	s.Bots.Groups.Set(nil)
	s.Bots.ChooseRecipient("", "")
	// The connected hosts belong to the daemon the app leaves; the new one lists its own once connected.
	s.HubHosts.Set(nil)
	s.entryLinks.Set(nil)
	s.enteredOnline = carried != nil && s.switchingOnline
	s.carried.Set(carried)
	// So do the accounts of Linear and Jira.
	s.forgetIssues(TaskSourceLinear)
	s.forgetIssues(TaskSourceJira)
	// With the server ID of the host the app leaves, that one would not count among the other hosts.
	s.ServerInfo.Set(protocol.ServerInfoPayload{})
	s.tsync.switchHost(active, id)

	if kept && len(left.Workspaces) > 0 {
		s.setHostWorkspaces(from.ID, from, left.Workspaces)
	}
	if kept && (len(left.Workspaces) > 0 || carried != nil) || left.Hub && carried != nil {
		hosts := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
		hosts[left.ID] = left
		s.RemoteSessions.Set(hosts)
	}
}

// SyncBackgroundHosts keeps one session open to every saved host except the active one, so their workspaces stay listed and live (runs on the UI goroutine).
func (s *AppState) SyncBackgroundHosts() {
	active := s.ActiveHostID.GetUntracked()
	want := make(map[string]HostEntry)
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID != active && h.listedInBackground() && !s.opts.SafeStart {
			want[h.ID] = h
		}
	}
	// The way to the active host stays open too.
	if h := s.entries.host; h.ID != "" && h.ID != active {
		want[h.ID] = h
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	s.hostExt.mu.Lock()
	if s.hostExt.bg == nil {
		s.hostExt.bg = make(map[string]*backgroundHost)
	}
	var stopped, started []string
	for id, b := range s.hostExt.bg {
		h, ok := want[id]
		if !ok || hostKey(h) != hostKey(b.host) || h.TunnelPassword != b.host.TunnelPassword || h.Name != b.host.Name {
			b.cancel()
			delete(s.hostExt.bg, id)
			stopped = append(stopped, id)
		}
	}
	for id, h := range want {
		if _, ok := s.hostExt.bg[id]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		b := &backgroundHost{host: h, cancel: cancel, wake: make(chan struct{}, 1), hb: make(chan struct{}, 1)}
		s.hostExt.bg[id] = b
		started = append(started, id)
		go s.runBackgroundHost(ctx, h, b.wake, b.hb)
	}
	s.hostExt.mu.Unlock()
	for _, id := range stopped {
		if _, still := want[id]; !still {
			s.setHostWorkspaces(id, HostEntry{}, nil)
			s.setHostDialing(id, false)
		}
	}
	for _, id := range started {
		s.setHostDialing(id, true)
	}
}

// setHostDialing records whether the first dial of saved host id's background session is still under way.
func (s *AppState) setHostDialing(id string, dialing bool) {
	cur := s.DialingHosts.GetUntracked()
	if cur[id] == dialing {
		return
	}
	next := map[string]bool{}
	maps.Copy(next, cur)
	if dialing {
		next[id] = true
	} else {
		delete(next, id)
	}
	s.DialingHosts.Set(next)
}

// hostUnreached records that saved host id does not answer its background session. Its rows stay, greyed and without actions once that lasts for regainGrace, until the session is back.
func (s *AppState) hostUnreached(id string) {
	s.setHostDialing(id, false)
	if h, ok := s.RemoteSessions.GetUntracked()[id]; !ok || h.Hub || h.Status == RemoteOffline {
		return
	}
	s.updateRemoteHost(id, func(h *RemoteHost) {
		if s.inBG.Load() {
			if h.Lost.IsZero() {
				h.Lost = s.Scope.Now()
			}
			h.Status, h.listing = RemoteStale, false
			return
		}
		h.lose(s.Scope.Now())
	})
}

// hostReached records that saved host id answers its background session, whose lists are still on their way.
func (s *AppState) hostReached(id string) {
	if h, ok := s.RemoteSessions.GetUntracked()[id]; !ok || h.Hub {
		return
	}
	s.updateRemoteHost(id, func(h *RemoteHost) { h.Status, h.listing = RemoteStale, true })
}

// hostRefused records that saved host id no longer lets this device in.
func (s *AppState) hostRefused(id string) {
	s.updateRemoteHost(id, func(h *RemoteHost) {
		if !h.Hub && h.Status != RemoteOffline {
			h.Status, h.Lost, h.listing = RemoteOffline, s.Scope.Now(), false
		}
	})
}

// backgroundListTimeout is how long a background session waits for one list before it asks again. Whether the host is still there is not for the lists to say: the connection finds that out by itself (client.watchSilence).
const backgroundListTimeout = 30 * time.Second

// listPatiently runs list, again after each timeout while cl stays connected. A computer under load answers late, and hanging up on it to dial again only gives it more to do.
func listPatiently(ctx context.Context, cl *client.Client, timeout time.Duration, list func(context.Context) error) error {
	for {
		lctx, cancel := context.WithTimeout(ctx, timeout)
		err := list(lctx)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || !cl.Connected() {
			return err
		}
	}
}

// runBackgroundHost keeps a session with host open until SyncBackgroundHosts, which also drops the host's rows, ends it.
func (s *AppState) runBackgroundHost(ctx context.Context, host HostEntry, wake <-chan struct{}, hb <-chan struct{}) {
	// The host can be the active one, or have another session, by the time a post of an ended session runs.
	post := func(fn func()) {
		s.Scope.Post(func() {
			if ctx.Err() == nil {
				fn()
			}
		})
	}
	attempt := 0
	terminals := remoteTerminalNotices{}
	for ctx.Err() == nil {
		dialURL, err := s.resolveDialURL(host)
		var cl *client.Client
		disconnected := make(chan struct{})
		var once sync.Once
		// What the host pushes before its lists are in is newer than they are, so it is applied on top of them. Both are used on the graph goroutine only.
		var listed bool
		var early []func()
		pushed := func(fn func()) {
			post(func() {
				if listed {
					fn()
				} else {
					early = append(early, fn)
				}
			})
		}
		if err == nil {
			cl = client.New(client.Options{
				URL:        dialURL,
				ClientType: protocol.ClientDesktop,
				AuthToken:  s.authTokenFor(host, dialURL),
				Dialer:     s.dialerFor(host),
				ClientName: deviceName(),
				Platform:   runtime.GOOS,
				Language:   s.shownLanguage,
			}, client.EventHandlers{
				OnServerInfo: func(info protocol.ServerInfoPayload) { s.noteAddresses(host, info.Addresses) },
				OnWorkspaceUpdate: func(w protocol.Workspace) {
					pushed(func() {
						s.upsertHostWorkspace(s.asSaved(host), w)
						s.upsertRemoteWorkspace(host.ID, w)
					})
				},
				// The session streams the host's sessions, which Home ranks beside the active host's (RemoteSessions).
				OnSessionUpdate: func(a protocol.SessionSnapshot) {
					pushed(func() { s.upsertRemoteSession(host.ID, a) })
				},
				OnSessionDeleted: func(id string) {
					pushed(func() { s.removeRemoteSession(host.ID, id) })
				},
				OnProjectUpdate: func(p protocol.Project) {
					pushed(func() { s.upsertRemoteProject(host.ID, p) })
				},
				OnBotChanged: func(ev protocol.BotChangedEvent) {
					pushed(func() { s.applyRemoteBotChanged(host.ID, ev) })
				},
				OnEvent: func(sm protocol.SessionMessage) {
					if sm.Type == protocol.MsgProjectRemovedEvent {
						pushed(func() { s.projectRemoved(host.ID, sm.Data) })
					}
					if sm.Type == protocol.MsgHubHostsChanged {
						var hosts []protocol.ConnectedHost
						if unmarshalJSON(sm.Data, &hosts) == nil {
							pushed(func() { s.pushEntryLinks(host.ID, hosts) })
						}
					}
					// Mirrors live on the local daemon, which is a background host while another one is active.
					if host.ID == localHostID {
						s.Scope.Post(func() { s.Mirror.handleLocalEvent(sm) })
					}
				},
				OnSessionAttention: func(ev protocol.SessionAttentionEvent) {
					pushed(func() { s.handleSessionAttentionOn(host.ID, ev) })
				},
				OnTerminalUpdate: func(ti protocol.TerminalInfo) {
					pushed(func() { terminals.note(s, ti) })
				},
				OnTerminalAttention: func(ev protocol.TerminalAttentionEvent) {
					pushed(func() {
						s.onTerminalAttentionOn(host.ID, ev)
						s.handleTerminalAttentionOn(host.ID, ev)
					})
				},
				OnAutomationAttention: func(ev protocol.AutomationAttentionEvent) {
					pushed(func() { s.handleAutomationAttentionOn(host.ID, ev) })
				},
				OnDisconnect: func(error) { once.Do(func() { close(disconnected) }) },
			})
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err = cl.Connect(cctx)
			cancel()
			s.upgradeHost(host, cl, err)
			if err == nil {
				s.setBackgroundClient(host.ID, cl, true)
				if s.presence != nil {
					hctx, hcancel := context.WithTimeout(ctx, 5*time.Second)
					_ = cl.SendClientHeartbeat(hctx, s.presence.backgroundHeartbeat())
					hcancel()
				}
				info := cl.ServerInfo()
				post(func() {
					s.noteAnswered(host.ID, info.ServerID)
					s.nameHost(host, info)
					s.PhoneCopy.admitted(host.ID, info.Access)
					s.hostReached(host.ID)
				})
			} else if pairingRefused(host, err) {
				post(func() {
					s.PhoneCopy.forget(host.ID)
					s.hostRefused(host.ID)
				})
			}
		}
		if err == nil {
			var list []protocol.Workspace
			var sessions []protocol.SessionSnapshot
			// Before the list, so that nothing falls in between. A daemon that does not know the request, or is slow, leaves the projects as listed.
			sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, _ = cl.SubscribeSessionEvents(sctx, []string{protocol.MsgProjectUpdateEvent, protocol.MsgTerminalUpdateEvent})
			cancel()
			lerr := listPatiently(ctx, cl, backgroundListTimeout, func(ctx context.Context) (err error) {
				list, err = cl.ListWorkspaces(ctx, false)
				return err
			})
			if lerr == nil {
				lerr = listPatiently(ctx, cl, backgroundListTimeout, func(ctx context.Context) (err error) {
					sessions, err = cl.ListSessions(ctx, "", false)
					return err
				})
			}
			// The host is used without its projects, hub hosts or bots if they do not arrive.
			var projects []protocol.Project
			var hubHosts []protocol.ConnectedHost
			var bots []protocol.Bot
			var terms []protocol.TerminalInfo
			perr, herr, berr, terr := lerr, lerr, lerr, lerr
			if lerr == nil {
				lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				projects, perr = cl.ListProjects(lctx)
				cancel()
				hctx, hcancel := context.WithTimeout(ctx, 10*time.Second)
				hubHosts, herr = cl.ListHubHosts(hctx)
				hcancel()
				bctx, bcancel := context.WithTimeout(ctx, 10*time.Second)
				bots, berr = cl.ListBots(bctx)
				bcancel()
				tctx, tcancel := context.WithTimeout(ctx, 10*time.Second)
				terms, terr = cl.ListTerminals(tctx, "")
				tcancel()
			}
			if lerr == nil {
				attempt = 0
				post(func() {
					host := s.asSaved(host)
					remote := remoteHostFromSaved(host, cl)
					s.setHostWorkspaces(host.ID, host, list)
					s.setSavedRemoteHost(remote, list, sessions)
					if perr == nil {
						s.setRemoteProjects(host.ID, projects)
					}
					if herr == nil {
						s.pushEntryLinks(host.ID, hubHosts)
					}
					if berr == nil {
						s.setRemoteBots(host.ID, bots)
					}
					if terr == nil {
						terminals.list(s, terms)
					}
					s.PhoneCopy.land(host.ID)
					listed = true
					for _, fn := range early {
						fn()
					}
					early = nil
					s.setHostDialing(host.ID, false)
					s.Outbox.Flush(host.ID)
				})
				if host.ID == localHostID {
					s.Scope.Post(func() { s.Mirror.load(cl) })
				}
			connectedLoop:
				for {
					select {
					case <-ctx.Done():
						break connectedLoop
					case <-disconnected:
						break connectedLoop
					case <-hb:
						if s.presence != nil {
							hctx, hcancel := context.WithTimeout(ctx, 5*time.Second)
							_ = cl.SendClientHeartbeat(hctx, s.presence.backgroundHeartbeat())
							hcancel()
						}
					}
				}
			}
			s.setBackgroundClient(host.ID, cl, false)
			_ = cl.Close()
		}
		post(func() { s.hostUnreached(host.ID) })
		attempt++
		delay := time.Duration(min(attempt, 30)) * time.Second
		select {
		case <-ctx.Done():
			return
		case <-wake:
			attempt = 0
		case <-time.After(delay):
		}
	}
}

// setBackgroundClient records the live session of a background host, or forgets it once it drops; a replaced host entry keeps its own session.
func (s *AppState) setBackgroundClient(hostID string, cl *client.Client, live bool) {
	s.hostExt.mu.Lock()
	if b := s.hostExt.bg[hostID]; b != nil {
		switch {
		case live:
			b.cli = cl
		case b.cli == cl:
			b.cli = nil
		}
	}
	s.hostExt.mu.Unlock()
}

// backgroundClient is the live session of background host id, nil while it is not connected.
func (s *AppState) backgroundClient(id string) *client.Client {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if b := s.hostExt.bg[id]; b != nil {
		return b.cli
	}
	return nil
}

// kickBackgroundHeartbeats wakes every background host session so it reports this device's latest presence.
func (s *AppState) kickBackgroundHeartbeats() {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	for _, b := range s.hostExt.bg {
		if b.hb == nil {
			continue
		}
		select {
		case b.hb <- struct{}{}:
		default:
		}
	}
}

// hostClient is the connection to saved host id, as the active host or in the background, nil while there is none.
func (s *AppState) hostClient(id string) *client.Client {
	if cl := s.clientOf(id); cl != nil {
		return cl
	}
	return s.backgroundClient(id)
}

// backgroundServerID returns the serverId of a background host's live session, "" while it is not connected.
func (s *AppState) backgroundServerID(hostID string) string {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if b := s.hostExt.bg[hostID]; b != nil && b.cli != nil {
		return b.cli.ServerInfo().ServerID
	}
	return ""
}

func sortHostWorkspaces(list []HostWorkspace) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].HostName != list[j].HostName {
			return list[i].HostName < list[j].HostName
		}
		return list[i].Workspace.UpdatedAt.After(list[j].Workspace.UpdatedAt)
	})
}

// setHostWorkspaces replaces one host's entries in RemoteWorkspaces; a nil list removes them, and the host's RemoteSessions entry with them.
func (s *AppState) setHostWorkspaces(hostID string, host HostEntry, list []protocol.Workspace) {
	if list == nil {
		s.dropRemoteHost(hostID)
	}
	serverID := s.backgroundServerID(hostID)
	cur := s.RemoteWorkspaces.GetUntracked()
	next := make([]HostWorkspace, 0, len(cur)+len(list))
	for _, hw := range cur {
		if hw.HostID != hostID {
			next = append(next, hw)
		}
	}
	for _, w := range list {
		if w.Archived {
			continue
		}
		next = append(next, HostWorkspace{HostID: hostID, HostName: host.Name, HostColor: host.Color, ServerID: serverID, Workspace: w})
	}
	sortHostWorkspaces(next)
	s.RemoteWorkspaces.Set(next)
}

func (s *AppState) upsertHostWorkspace(host HostEntry, w protocol.Workspace) {
	cur := s.RemoteWorkspaces.GetUntracked()
	next := make([]HostWorkspace, 0, len(cur)+1)
	for _, hw := range cur {
		if hw.HostID == host.ID && hw.Workspace.ID == w.ID {
			if hw.Workspace.Sequence > w.Sequence {
				return
			}
			continue
		}
		next = append(next, hw)
	}
	if !w.Archived {
		next = append(next, HostWorkspace{HostID: host.ID, HostName: host.Name, HostColor: host.Color, ServerID: s.backgroundServerID(host.ID), Workspace: w})
	}
	sortHostWorkspaces(next)
	s.RemoteWorkspaces.Set(next)
}

// OpenHostWorkspace switches the active host to hw's host and selects the workspace once it is hydrated.
func (s *AppState) OpenHostWorkspace(hw HostWorkspace) {
	if host, ok := s.savedHost(hw.HostID); ok {
		s.openOnHost(host, hw.Workspace.ID, s.SelectWorkspace)
		return
	}
	s.openOnRemoteHost(hw.HostID, hw.Workspace.ID, s.SelectWorkspace)
}

// NewWorkspaceOnHost switches the active host to host id, a saved one or one that a computer is linked to, and opens what starts a workspace, for that host, once it is connected.
func (s *AppState) NewWorkspaceOnHost(id string) {
	host, ok := s.savedHost(id)
	if !ok {
		if host, ok = s.remoteHostEntry(s.RemoteSessions.GetUntracked()[id]); !ok {
			return
		}
	}
	s.StartOnHost(host)
}

// StartOnHost is NewWorkspaceOnHost for any computer the app can show (Computers).
func (s *AppState) StartOnHost(host HostEntry) {
	s.switchHost(host, func() bool {
		if s.ActiveHostID.GetUntracked() != host.ID || s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		if pages := s.Shell.Pages; pages != nil {
			pages.Compose(false)
		} else {
			s.NewWorkspaceOpen.Set(true)
		}
		return true
	})
}

// openOnHost switches the active host to host and runs open on workspace wsID once the host lists it.
func (s *AppState) openOnHost(host HostEntry, wsID string, open func(wsID string)) {
	s.switchHost(host, func() bool {
		if s.workspaceByID(wsID) == nil {
			return false
		}
		open(wsID)
		return true
	})
}

// switchHost switches the active host to host and runs arrive until it reports that it did what the switch was for, for at most 10 seconds.
func (s *AppState) switchHost(host HostEntry, arrive func() bool) {
	if host.ID != s.ActiveHostID.GetUntracked() {
		s.Scope.Batch(func() {
			s.leaveWorkspace()
			if pages := s.Shell.Pages; pages != nil {
				pages.LeaveHostPages()
			}
		})
	}
	// Leaving the current view while the host connects cancels the pending selection, so a late hydration never pulls the user back. The view is read once the pages left above have closed, which is not the user leaving.
	var startNav NavSection
	s.Scope.Post(func() { startNav = s.ActiveNav.GetUntracked() })
	go func() {
		s.ConnectHost(host)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			found := make(chan bool, 1)
			s.Scope.Post(func() {
				if s.ActiveNav.GetUntracked() != startNav {
					found <- true
					return
				}
				found <- arrive()
			})
			select {
			case ok := <-found:
				if ok {
					return
				}
			case <-time.After(2 * time.Second):
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
}
