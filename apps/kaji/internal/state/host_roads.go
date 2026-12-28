package state

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// hostRoads is where a paired computer said it can be reached last, and which of these ways worked.
type hostRoads struct {
	addresses string
	ways      client.Roads
}

// sealed reports whether h was paired with the key of its daemon and is reached without a tunnel, so that a connection can be encrypted to it whatever its address.
func (h HostEntry) sealed() bool {
	return h.PubKey != "" && !h.IsLocal && (h.Transport == "" || h.Transport == protocol.SessionTransportTailscale)
}

// useAddresses takes the addresses of a pairing offer over. Its credential then only goes to the daemon with the offer's key. An offer of an older daemon has none.
func (h *HostEntry) useAddresses(offer protocol.PairingOffer) {
	urls := protocol.SealedURLs(offer.Addresses)
	if _, err := relay.DecodeKeyBase64(h.PubKey); err != nil || !h.sealed() || len(urls) == 0 {
		return
	}
	h.Addresses = strings.Join(urls, " ")
	if h.Transport != "" {
		return
	}
	h.URL = urls[0]
	if direct, err := protocol.SealedURL(offer.DirectURL); err == nil && slices.Contains(urls, direct) {
		h.URL = direct
	}
}

func (s *AppState) roadsOf(h HostEntry) *hostRoads {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if s.hostExt.roads == nil {
		s.hostExt.roads = make(map[string]*hostRoads)
	}
	r := s.hostExt.roads[h.ID]
	if r == nil {
		r = &hostRoads{addresses: h.Addresses}
		s.hostExt.roads[h.ID] = r
	}
	return r
}

// noteAddresses keeps where a computer says it can be reached, so that a changed address needs no new pairing. They are only used with its key.
func (s *AppState) noteAddresses(host HostEntry, addresses string) {
	urls := protocol.SealedURLs(addresses)
	if !host.sealed() || len(urls) == 0 {
		return
	}
	addresses = strings.Join(urls, " ")
	roads := s.roadsOf(host)
	s.hostExt.mu.Lock()
	roads.addresses = addresses
	s.hostExt.mu.Unlock()
	s.Scope.Post(func() {
		hosts := slices.Clone(s.Hosts.GetUntracked())
		i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.ID == host.ID })
		if i < 0 || !hosts[i].sealed() || hosts[i].Addresses == addresses {
			return
		}
		hosts[i].Addresses = addresses
		s.Hosts.Set(hosts)
		s.persistRemoteHosts(hosts)
	})
}

// waysTo are the ways to a sealed host: the address at home, the one it was paired with, and the others. An app without access to the local network leaves out what is there.
func (s *AppState) waysTo(host HostEntry, noLAN bool) []client.Road {
	roads := s.roadsOf(host)
	s.hostExt.mu.Lock()
	addresses := roads.addresses
	s.hostExt.mu.Unlock()
	ways := client.SealedRoads(addresses, host.PubKey)
	paired := client.Road{Name: host.URL, Dial: s.tailnetDialer(host)}
	switch {
	case paired.Dial != nil:
	case strings.HasSuffix(host.URL, protocol.SealedPath):
		paired = client.SealedRoad(host.URL, host.PubKey)
	default:
		// An older pairing, whose connection was never encrypted.
		paired.Dial = func(ctx context.Context) (relay.Transport, error) { return client.DialTransport(ctx, host.URL) }
	}
	if !slices.ContainsFunc(ways, func(w client.Road) bool { return w.Name == paired.Name }) {
		ways = slices.Insert(ways, min(1, len(ways)), paired)
	}
	for i := range ways {
		ways[i] = s.overTailnet(host, ways[i])
	}
	return slices.DeleteFunc(ways, func(w client.Road) bool { return noLAN && lanHost(w.Name) != "" })
}

// overTailnet lets way, if it leads to a Tailscale address, go through the app's own Tailscale node first. The system reaches such an address only while a Tailscale app is connected on this device, which a phone away from home often has not. Both prove the key of host.
func (s *AppState) overTailnet(host HostEntry, way client.Road) client.Road {
	if !tailnet.ValidEndpoint(way.Name) || s.Tailnet == nil || host.Transport != protocol.SessionTransportTailscale && !s.Tailnet.Enabled() {
		return way
	}
	both := []client.Road{{Name: "own node", Dial: client.TailnetDialer(s.Tailnet, way.Name, host.PubKey)}, client.SealedRoad(way.Name, host.PubKey)}
	return client.Road{Name: way.Name, Dial: func(ctx context.Context) (relay.Transport, error) { return new(client.Roads).Dial(ctx, both) }}
}

// hostDialer connects to a host that has more than the one address its URL names, or whose URL needs more than a plain connection. It is nil for the others.
func (s *AppState) hostDialer(host HostEntry, noLAN bool) func(context.Context) (relay.Transport, error) {
	switch host.Transport {
	case HostTransportDemo:
		return s.demoDialer(host)
	case protocol.SessionTransportVia:
		return s.viaDialer(host)
	}
	if !host.sealed() || s.onlyPairedWay(host) {
		return s.tailnetDialer(host)
	}
	roads := s.roadsOf(host)
	return func(ctx context.Context) (relay.Transport, error) { return roads.ways.Dial(ctx, s.waysTo(host, noLAN)) }
}

// onlyPairedWay reports that nothing but the URL of host is known, which needs no key.
func (s *AppState) onlyPairedWay(host HostEntry) bool {
	roads := s.roadsOf(host)
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	return roads.addresses == "" && !strings.HasSuffix(host.URL, protocol.SealedPath) || roads.addresses == "" && host.Transport != ""
}

// addressList names the addresses of a host without the parts that are the same for all.
func (h HostEntry) addressList() string {
	var out []string
	for _, raw := range protocol.SealedURLs(h.Addresses) {
		if u, err := url.Parse(raw); err == nil {
			out = append(out, u.Host)
		}
	}
	return strings.Join(out, ", ")
}
