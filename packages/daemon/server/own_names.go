//go:build !js

package server

import (
	"cmp"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ownNames are the names this computer has on the network at home: its host name, with and without what follows the first dot, and the .local name under which it is announced. They are read again after a minute, as the user can rename the computer.
type ownNames struct {
	mu    sync.Mutex
	names []string
	read  time.Time
}

func (o *ownNames) get() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Since(o.read) < time.Minute {
		return o.names
	}
	host, _ := os.Hostname()
	o.names, o.read = namesOf(host, announcedName()), time.Now()
	return o.names
}

// fleetName is what this computer is called in the list of hosts that its fleet shares, "" when it is in none.
func (d *Daemon) fleetName() string {
	members, err := d.store.FleetMembersReadOnly()
	if err != nil {
		return ""
	}
	self := members[d.cfgMgr.ServerID()]
	if self.Left() {
		return ""
	}
	if strings.Contains(self.Name, "://") {
		// Taken over by an earlier version from a list where nobody had named this computer.
		return ""
	}
	return strings.TrimSpace(self.Name)
}

// ownName is what lists call this computer: its name in the fleet as on every other computer, or else that of its system.
func (d *Daemon) ownName() string {
	host, _ := os.Hostname()
	return cmp.Or(d.fleetName(), host, "this daemon")
}

func namesOf(hosts ...string) []string {
	var out []string
	for _, host := range hosts {
		host = strings.TrimSuffix(normalizeHostname(host), ".")
		label, _, _ := strings.Cut(host, ".")
		if label == "" || isDefaultAllowedHostname(host) {
			continue
		}
		for _, name := range []string{host, label, label + ".local"} {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// calledByOwnName reports whether another computer asks for this one by its own name. A name that is not this computer's stays refused, also one under .local, because everybody on the network can take such a name for a page and then point it here. From this computer itself the names stay refused as well: only a page in its browser would gain from them.
func (d *Daemon) calledByOwnName(r *http.Request) bool {
	// A .local name often leads to a link-local address, which has a zone.
	peer, err := netip.ParseAddr(strings.Trim(remoteHost(r), "[]"))
	if err != nil || peer.Unmap().IsLoopback() {
		return false
	}
	return slices.Contains(d.names.get(), strings.TrimSuffix(parseHostnameFromHostHeader(r.Host), "."))
}

// refuseHostName says why a request was refused, for the app to show and for whoever reads the answer.
func refuseHostName(w http.ResponseWriter, hostHeader string) {
	name := parseHostnameFromHostHeader(hostHeader)
	http.Error(w, fmt.Sprintf(protocol.HostNameRefusal+": %.100q is not a name this computer knows itself by; use its IP address, or add the name to \"hostnames\" in its config.yaml", name), http.StatusForbidden)
}
