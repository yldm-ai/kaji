package state

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// A paired computer tells the app by which others of its fleet it can enter with the same credential. The app keeps their addresses, and goes to one of them when its own does not answer.

// deviceTokenPrefix marks the credential of a paired device, the only kind that the other computers of a fleet know.
const deviceTokenPrefix = "kji_dev_"

// entryTries is how often in a row a computer has to fail before the app looks for another. A daemon that restarts is back sooner.
const entryTries = 2

// entryTimeout is how long another computer may take to answer.
const entryTimeout = 10 * time.Second

// fleetEntry is one computer by which the fleet of a paired one can be entered.
type fleetEntry struct {
	ServerID  string `json:"serverId"`
	Name      string `json:"name"`
	Addresses string `json:"addresses"`
	Key       string `json:"key"`
}

// host is the computer behind e as the app connects to it: over any of its addresses, and with the app's own Tailscale node to one that is on Tailscale. All of them prove the key of e. ok is false for an entry without a key or a usable address.
func (e fleetEntry) host(own HostEntry) (h HostEntry, ok bool) {
	urls := protocol.SealedURLs(e.Addresses)
	if _, err := relay.DecodeKeyBase64(e.Key); err != nil || len(urls) == 0 || e.ServerID == "" {
		return HostEntry{}, false
	}
	h = HostEntry{ID: e.ServerID, ServerID: e.ServerID, Name: e.Name, URL: urls[0], Token: own.Token, HasCredential: true, Color: own.Color, PubKey: e.Key, Addresses: strings.Join(urls, " ")}
	if i := slices.IndexFunc(urls, tailnet.ValidEndpoint); i >= 0 {
		h.URL, h.Transport = urls[i], protocol.SessionTransportTailscale
	}
	return h, true
}

// fleetEntriesState is owned by the UI goroutine.
type fleetEntriesState struct {
	// saved are the entries by the ID of the paired host, as JSON.
	saved *core.Persisted[string]
	// host is the unsaved computer that the app entered by, and paired the saved one that it stands in for.
	host    HostEntry
	paired  string
	looking bool
}

func (s *AppState) initFleetEntries(cx *core.Scope) {
	s.entries.saved = core.NewPersisted(cx, "kaji.fleetEntries", "", core.PersistOptions{})
	cx.Effect(func() {
		hubs, active, connected := s.HubHosts.Get(), s.ActiveHostID.Get(), s.ConnStatus.Get() == "connected"
		if !connected || len(hubs) == 0 {
			return
		}
		cx.Untrack(func() { s.noteFleetEntries(active, hubs) })
	})
}

func (s *AppState) fleetEntriesByHost() map[string][]fleetEntry {
	all := map[string][]fleetEntry{}
	_ = unmarshalJSONString(s.entries.saved.GetUntracked(), &all)
	return all
}

// isFleetEntry reports whether the paired computer that the app stands on, or that the active one stands in for, listed server as another way into its fleet.
func (s *AppState) isFleetEntry(server string) bool {
	paired := cmp.Or(s.entries.paired, s.ActiveHostID.GetUntracked())
	return slices.ContainsFunc(s.fleetEntriesByHost()[paired], func(e fleetEntry) bool { return e.ServerID == server })
}

func (s *AppState) saveFleetEntries(all map[string][]fleetEntry) {
	if b, err := marshalJSON(all); err == nil && string(b) != s.entries.saved.GetUntracked() {
		_ = s.entries.saved.Set(string(b))
	}
}

// noteFleetEntries keeps the entries that paired host id lists.
func (s *AppState) noteFleetEntries(id string, hubs []protocol.ConnectedHost) {
	if h, ok := s.savedHost(id); !ok || h.IsLocal {
		return
	}
	var list []fleetEntry
	for _, h := range hubs {
		e := fleetEntry{ServerID: h.ServerID, Name: h.Name, Addresses: h.EntryAddresses, Key: h.EntryKey}
		if _, ok := e.host(HostEntry{}); ok && !h.Disabled {
			list = append(list, e)
		}
	}
	slices.SortFunc(list, func(a, b fleetEntry) int { return strings.Compare(a.ServerID, b.ServerID) })
	all := s.fleetEntriesByHost()
	if delete(all, id); len(list) > 0 {
		all[id] = list
	}
	s.saveFleetEntries(all)
}

// entryGivesUp reports whether host, which failed for the attempt-th time in a row with err, may be away for longer than a restart takes.
func entryGivesUp(attempt int, err error) bool {
	return attempt >= entryTries || errors.Is(err, context.DeadlineExceeded)
}

// enterElsewhere looks for another computer of the fleet when host cannot be reached, and moves the app there once one answers. The app goes on trying host meanwhile, and stays with what it shows when none does.
func (s *AppState) enterElsewhere(host HostEntry) {
	entry := host.ID
	if host.Transport == protocol.SessionTransportVia {
		if entry = host.Via; s.hostClient(entry) != nil {
			return // The entry answers, so it is host that is away, for everybody.
		}
	}
	if s.entries.looking || s.ActiveHostID.GetUntracked() != host.ID {
		return
	}
	paired := entry
	if entry == s.entries.host.ID {
		paired = s.entries.paired
	}
	own, ok := s.savedHost(paired)
	if !ok || !strings.HasPrefix(own.Token, deviceTokenPrefix) {
		return
	}
	var ways []HostEntry
	if paired != entry {
		ways = append(ways, own)
	}
	for _, e := range s.fleetEntriesByHost()[paired] {
		if e.ServerID == entry {
			continue
		}
		if saved, ok := s.savedHost(e.ServerID); ok && saved.canReconnect() {
			ways = append(ways, saved)
		} else if way, ok := e.host(own); ok {
			s.noteAddresses(way, way.Addresses) // The app may remember older ones from the last time it entered there.
			ways = append(ways, way)
		}
	}
	if len(ways) == 0 {
		return
	}
	s.entries.looking = true
	go func() {
		way, found := s.firstToAnswer(ways)
		s.Scope.Post(func() {
			s.entries.looking = false
			if found && s.ActiveHostID.GetUntracked() == host.ID && s.ConnStatus.GetUntracked() != "connected" {
				s.enterBy(way, host, paired)
			}
		})
	}()
}

// firstToAnswer returns the one of hosts that takes the app's credential first.
func (s *AppState) firstToAnswer(hosts []HostEntry) (HostEntry, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), entryTimeout)
	defer cancel()
	home := slices.ContainsFunc(hosts, func(h HostEntry) bool {
		return h.sealed() && slices.ContainsFunc(s.waysTo(h, false), func(w client.Road) bool { return lanHost(w.Name) != "" })
	})
	noLAN := home && !s.localNetworkAllowed()
	answers := make(chan *HostEntry, len(hosts))
	for _, h := range hosts {
		go func() {
			url, err := s.resolveDialURL(h)
			if err == nil {
				cl := client.New(client.Options{URL: url, ClientType: protocol.ClientDesktop, AuthToken: s.authTokenFor(h, url), Dialer: s.hostDialer(h, noLAN), ClientName: deviceName()}, client.EventHandlers{})
				err = cl.Connect(ctx)
				_ = cl.Close()
			}
			if err != nil {
				answers <- nil
				return
			}
			answers <- &h
		}()
	}
	for range hosts {
		if h := <-answers; h != nil {
			return *h, true
		}
	}
	return HostEntry{}, false
}

// enterBy shows the fleet by way of another computer: the same one as before if the app reached that through its entry, else the new entry itself.
func (s *AppState) enterBy(way, shown HostEntry, paired string) {
	s.entries.host, s.entries.paired = HostEntry{}, ""
	if way.ID != paired {
		if _, saved := s.savedHost(way.ID); !saved {
			s.entries.host, s.entries.paired = way, paired
		}
	}
	away := shown.Name
	target := way
	if shown.Transport == protocol.SessionTransportVia {
		away = s.savedHostName(shown.Via)
		if shown.ServerID != way.ID {
			target = shown
			target.Via = way.ID
		}
	}
	go s.ConnectHost(target)
	s.SyncBackgroundHosts()
	s.NotifyInfo(locales.HostEnteredElsewhere(s.Scope, away, way.Name))
}

func (s *AppState) savedHostName(id string) string {
	h, _ := s.savedHost(id)
	return cmp.Or(h.Name, id)
}

// forgetFleetEntries drops what was learned from paired host id, and reports whether the app stands on it.
func (s *AppState) forgetFleetEntries(id string) (inUse bool) {
	all := s.fleetEntriesByHost()
	delete(all, id)
	s.saveFleetEntries(all)
	if s.entries.paired != id {
		return false
	}
	entry := s.entries.host.ID
	s.entries.host, s.entries.paired = HostEntry{}, ""
	d := s.dialed.GetUntracked()
	return d.ID == entry || d.Via == entry
}
