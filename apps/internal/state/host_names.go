package state

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// IsHostAddressName reports whether name is an IP address being used as a
// computer name. Such a value belongs in the address/details line, not a title.
func IsHostAddressName(name string) bool {
	return net.ParseIP(strings.Trim(strings.TrimSpace(name), "[]")) != nil
}

// IsContainerID reports whether s is a 12-character lowercase hex Docker container ID.
func IsContainerID(s string) bool { return isContainerID(s) }

// isContainerID reports whether s is a 12-character lowercase hex Docker container ID.
func isContainerID(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		b := s[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')) {
			return false
		}
	}
	return true
}

// ServerName is what the computer behind info is called: as its fleet calls it, else as its system does, "" when both say only an address or a container's ID.
func ServerName(info protocol.ServerInfoPayload) string {
	for _, name := range []string{info.Name, info.Hostname} {
		if name = strings.TrimSpace(name); name != "" && !IsHostAddressName(name) && !isContainerID(name) {
			return name
		}
	}
	return ""
}

// givenName reports whether somebody chose name for the computer behind info, and not the pairing, which took its address or what its system calls it.
func givenName(name string, info protocol.ServerInfoPayload) bool {
	name = strings.TrimSpace(name)
	return name != "" && !IsHostAddressName(name) && !isContainerID(name) && !strings.EqualFold(name, strings.TrimSpace(info.Hostname))
}

// server is the serverId of the computer behind h, "" while no daemon has answered there.
func (h HostEntry) server() string { return cmp.Or(h.ServerID, h.Answered) }

// activeServer is the serverId of the active computer, also of a saved one that has not answered since the app started (tracked).
func (s *AppState) activeServer() string {
	if s.ServerInfo != nil {
		if id := s.ServerInfo.Get().ServerID; id != "" {
			return id
		}
	}
	if s.Hosts == nil {
		return ""
	}
	active := s.ActiveHostID.Get()
	for _, h := range s.Hosts.Get() {
		if h.ID == active {
			return h.server()
		}
	}
	return ""
}

// noteAnswered keeps that the daemon with serverID answered at saved host id, so that the app knows after a restart which computer that is, also while it is away.
func (s *AppState) noteAnswered(id, serverID string) {
	hosts := slices.Clone(s.Hosts.GetUntracked())
	i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.ID == id && !h.IsLocal })
	if i < 0 || serverID == "" || hosts[i].Answered == serverID {
		return
	}
	hosts[i].Answered = serverID
	s.Hosts.Set(hosts)
	s.persistRemoteHosts(hosts)
}

// nameHost calls host as its fleet does, unless somebody gave it a name here, and returns it as it is called then.
func (s *AppState) nameHost(host HostEntry, info protocol.ServerInfoPayload) HostEntry {
	name := ServerName(info)
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID == host.ID {
			host.Name = h.Name // It may have been renamed since the connection began.
		}
	}
	if host.IsLocal || name == "" || givenName(host.Name, info) {
		return host
	}
	s.RenameHost(host.ID, name)
	host.Name = name
	return host
}

// URLHost extracts u.Host and u.Hostname() from raw via net/url.Parse.
func URLHost(raw string) (hostPort, hostname string, ok bool) {
	if raw == "" {
		return "", "", true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", false
	}
	return u.Host, u.Hostname(), true
}

// ReadableHostName is name, or the host's address when name is empty or a container's ID.
func ReadableHostName(name, address string) string {
	name = strings.TrimSpace(name)
	if name != "" && !isContainerID(name) {
		return name
	}
	if _, host, ok := URLHost(address); ok && host != "" {
		return host
	}
	return cmp.Or(name, address)
}

type hostNameEntry struct {
	firstID string
	multi   bool
}

// shownHostName is the name that h shares with another computer when a list cannot tell the two apart by it. The ones that are known only by an address all have the same title there, so their name is "" here.
func shownHostName(h HostEntry) string {
	name := cmp.Or(ReadableHostName(h.Name, h.URL), h.ID)
	if IsHostAddressName(name) {
		return ""
	}
	return name
}

func buildHostNameIndex(hosts []HostEntry) map[string]hostNameEntry {
	if len(hosts) == 0 {
		return nil
	}
	idx := make(map[string]hostNameEntry, len(hosts))
	for i := range hosts {
		h := &hosts[i]
		name := shownHostName(*h)
		if cur, ok := idx[name]; ok {
			if cur.firstID != h.ID {
				cur.multi = true
				idx[name] = cur
			}
		} else {
			idx[name] = hostNameEntry{firstID: h.ID}
		}
	}
	return idx
}

// HasDuplicateHostName reports whether another computer is shown under the same name as h (tracked).
func (s *AppState) HasDuplicateHostName(h HostEntry) bool {
	name := shownHostName(h)
	if s.hostNameIndex != nil {
		e, ok := s.hostNameIndex.Get()[name]
		return ok && (e.multi || e.firstID != h.ID)
	}
	hosts := s.Computers()
	for i := range hosts {
		other := &hosts[i]
		if other.ID != h.ID && shownHostName(*other) == name {
			return true
		}
	}
	return false
}

// RenameHost gives a paired computer the name the user calls it. An empty name changes nothing.
func (s *AppState) RenameHost(id, name string) {
	name = strings.TrimSpace(name)
	hosts := slices.Clone(s.Hosts.GetUntracked())
	i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.ID == id && !h.IsLocal })
	if i < 0 || name == "" || hosts[i].Name == name {
		return
	}
	hosts[i].Name = name
	s.Hosts.Set(hosts)
	s.persistRemoteHosts(hosts)
	// Its work is listed under its name too, and the next answer may be a while away.
	work := slices.Clone(s.RemoteWorkspaces.GetUntracked())
	for i := range work {
		if work[i].HostID == id {
			work[i].HostName = name
		}
	}
	sortHostWorkspaces(work)
	s.RemoteWorkspaces.Set(work)
	s.updateRemoteHost(id, func(h *RemoteHost) { h.Name = name })
}

// asSaved is host as it is saved now: the user may have renamed it since its connection began.
func (s *AppState) asSaved(host HostEntry) HostEntry {
	if h, ok := s.savedHost(host.ID); ok {
		return h
	}
	return host
}

// OnLAN reports whether the host is reached at an address of the local network.
func (h HostEntry) OnLAN() bool {
	return h.Transport == "" && lanHost(h.URL) != ""
}
