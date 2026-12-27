//go:build !js

package daemoncmd

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// PairOptions configures a single-use phone pairing invitation for the fleet.
type PairOptions struct {
	Label       string
	Preset      protocol.AccessPreset
	Permissions []protocol.DaemonPermission
	TTL         time.Duration
	AnyTLS      string
}

// FleetPairing holds an issued pairing invitation, its link, and the fleet context that scanning the code opens.
type FleetPairing struct {
	Invitation protocol.PairingInvitation `json:"invitation"`
	Offer      protocol.PairingOffer      `json:"offer"`
	Link       string                     `json:"url"`
	EntryHost  string                     `json:"entryHost,omitempty"`
	EntryID    string                     `json:"entryServerId,omitempty"`
	Delegated  bool                       `json:"delegated,omitempty"`
	Reachable  bool                       `json:"reachable"`
	FleetEntry bool                       `json:"fleetEntry"`
	FleetHosts []string                   `json:"fleetHosts,omitempty"`
	Private    bool                       `json:"privateHosts,omitempty"`
}

func (p FleetPairing) invitationResponse() protocol.CreateInvitationResponse {
	return protocol.CreateInvitationResponse{
		Invitation: p.Invitation,
		Offer:      p.Offer,
		Link:       p.Link,
	}
}

// NewDaemonPairCmd returns `kaji daemon pair` (also registered at the root as `kaji pair`).
func NewDaemonPairCmd() *cobra.Command {
	var anyTLSLink, preset, label string
	var perms []string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "pair",
		Short: "Show a terminal QR code and pairing link for a phone to join the fleet",
		Long: "Create a single-use pairing invitation and print a terminal QR code and link for the Kaji phone app. " +
			"Scanning the code pairs the phone with the whole fleet through a reachable fleet computer: the device credential is shared across fleet members and backup entries are synced automatically. " +
			"When this computer only listens on loopback and another computer in the fleet is reachable, the invitation is issued through that fleet entry.",
		RunE: func(cmd *cobra.Command, args []string) error {
			parsedPerms, err := parsePermissionFlags(preset, perms)
			if err != nil {
				return err
			}
			resolvedAnyTLS, err := readAnyTLSFlag(cmd.InOrStdin(), anyTLSLink)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			pairing, err := CreateFleetPairing(ctx, cl, PairOptions{
				Label:       label,
				Permissions: parsedPerms,
				TTL:         ttl,
				AnyTLS:      resolvedAnyTLS,
			})
			if err != nil {
				return err
			}
			cmdutil.PrintOutputIDs(pairing, []string{pairing.Link}, func() {
				PrintFleetPairing(pairing, false)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&anyTLSLink, "anytls", "", "Lead the paired device through an AnyTLS server: anytls://password@server:port/?daemon=<this computer's LAN address>, or - to read the link from standard input. The pairing link then holds the AnyTLS password")
	cmd.Flags().StringVar(&preset, "preset", string(protocol.PresetOperator), "Permission preset: owner, operator, or viewer")
	cmd.Flags().StringSliceVar(&perms, "permissions", nil, "Explicit permissions (overrides --preset), e.g. workspace.read,workspace.write")
	cmd.Flags().StringVar(&label, "label", "", "Name for the device that redeems the invitation")
	cmd.Flags().DurationVar(&ttl, "ttl", 15*time.Minute, "Invitation lifetime (max 168h)")
	return cmd
}

func readAnyTLSFlag(in io.Reader, raw string) (string, error) {
	if raw != "-" {
		return raw, nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// CreateFleetPairing issues a single-use pairing invitation that connects a phone to the fleet.
// When the connected daemon only listens on loopback (and --anytls is not set), it delegates the invitation to an online reachable fleet member so the scanned QR code connects the phone to the whole fleet.
func CreateFleetPairing(ctx context.Context, cl *client.Client, opts PairOptions) (FleetPairing, error) {
	req := protocol.CreateInvitationRequest{
		Label:       opts.Label,
		Preset:      opts.Preset,
		Permissions: opts.Permissions,
		TTLSeconds:  int(opts.TTL.Seconds()),
	}
	if len(req.Permissions) == 0 && req.Preset == "" {
		req.Preset = protocol.PresetOperator
	}

	info := cl.ServerInfo()
	localOffer, offerErr := cl.GetPairingOffer(ctx)
	hosts, _ := cl.ListHubHosts(ctx)

	privateHosts := false
	if cfg, err := cl.GetDaemonConfig(ctx); err == nil {
		privateHosts = cfg.PrivateHosts
	}

	controlID := ""
	if info.Features.Placement && len(hosts) > 0 {
		if st, err := cl.PlacementStatus(ctx); err == nil && st.Control != nil {
			controlID = st.Control.ServerID
		}
	}

	localName := displayHostName(localOffer.Hostname, info.ServerID)

	var (
		inv       protocol.CreateInvitationResponse
		delegated bool
		entryHost string
		entryID   string
	)

	if opts.AnyTLS == "" && offerErr == nil && !OfferReachable(localOffer) && !privateHosts && len(hosts) > 0 {
		if delegatedInv, target, ok := delegateFleetInvitation(ctx, cl, hosts, info.ServerID, controlID, req); ok {
			inv = delegatedInv
			delegated = true
			entryHost = displayHostName(target.Name, inv.Offer.Hostname, target.ServerID)
			entryID = cmp.Or(inv.Offer.ServerID, target.ServerID)
		}
	}

	if !delegated {
		var err error
		inv, err = cl.CreateInvitation(ctx, req)
		if err != nil {
			return FleetPairing{}, err
		}
		if opts.AnyTLS != "" {
			offer, link, err := OfferThroughAnyTLS(inv.Offer, opts.AnyTLS)
			if err != nil {
				return FleetPairing{}, err
			}
			inv.Offer, inv.Link = offer, link
		}
		entryHost = displayHostName(inv.Offer.Hostname, localName, info.ServerID)
		entryID = cmp.Or(inv.Offer.ServerID, info.ServerID)
	}

	fleetHosts := collectFleetHostNames(info.ServerID, localName, entryID, entryHost, hosts, privateHosts)

	return FleetPairing{
		Invitation: inv.Invitation,
		Offer:      inv.Offer,
		Link:       inv.Link,
		EntryHost:  entryHost,
		EntryID:    entryID,
		Delegated:  delegated,
		Reachable:  OfferReachable(inv.Offer),
		FleetEntry: info.Features.FleetEntry && !privateHosts,
		FleetHosts: fleetHosts,
		Private:    privateHosts,
	}, nil
}

// delegateFleetInvitation finds an online reachable fleet member and issues the invitation on it.
// Each candidate's current pairing offer is checked first so no unused invitation is left on a loopback-only peer.
func delegateFleetInvitation(ctx context.Context, cl *client.Client, hosts []protocol.ConnectedHost, localServerID, controlID string, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, protocol.ConnectedHost, bool) {
	candidates := rankFleetEntryCandidates(hosts, localServerID, controlID)
	for _, h := range candidates {
		ref := cmp.Or(h.ServerID, h.ID)
		var probe protocol.PairingOffer
		if err := cl.RouteCall(ctx, ref, protocol.MsgDaemonPairingReq, nil, &probe); err != nil {
			continue
		}
		if !OfferReachable(probe) {
			continue
		}
		var inv protocol.CreateInvitationResponse
		if err := cl.RouteCall(ctx, ref, protocol.MsgAccessInviteCreateReq, req, &inv); err != nil {
			continue
		}
		if inv.Link != "" && OfferReachable(inv.Offer) {
			return inv, h, true
		}
	}
	return protocol.CreateInvitationResponse{}, protocol.ConnectedHost{}, false
}

// rankFleetEntryCandidates selects online non-disabled fleet peers and orders them by suitability as a phone entry:
// known reachable control computer first, then other peers with advertised entry addresses (Tailscale before LAN),
// then remaining online peers in case entry addresses have not synced yet.
func rankFleetEntryCandidates(hosts []protocol.ConnectedHost, localServerID, controlID string) []protocol.ConnectedHost {
	var out []protocol.ConnectedHost
	seen := map[string]bool{}
	for _, h := range hosts {
		if h.Disabled || h.Status != "online" {
			continue
		}
		key := cmp.Or(h.ServerID, h.ID)
		if key == "" || (localServerID != "" && h.ServerID == localServerID) || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
	}
	rank := func(h protocol.ConnectedHost) int {
		advertised := hasAdvertisedEntry(h)
		isControl := controlID != "" && h.ServerID == controlID
		hasTailscale := advertised && hasTailscaleEntry(h)
		switch {
		case isControl && advertised:
			return 0
		case hasTailscale:
			return 1
		case advertised:
			return 2
		case isControl:
			return 3
		default:
			return 4
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.ConnectedHost) int {
		if ra, rb := rank(a), rank(b); ra != rb {
			return cmp.Compare(ra, rb)
		}
		return cmp.Compare(cmp.Or(a.Name, a.ServerID, a.ID), cmp.Or(b.Name, b.ServerID, b.ID))
	})
	return out
}

func hasAdvertisedEntry(h protocol.ConnectedHost) bool {
	if h.EntryKey == "" || h.EntryAddresses == "" {
		return false
	}
	for _, u := range protocol.SealedURLs(h.EntryAddresses) {
		if urlReachable(u) {
			return true
		}
	}
	return false
}

func hasTailscaleEntry(h protocol.ConnectedHost) bool {
	return slices.ContainsFunc(protocol.SealedURLs(h.EntryAddresses), tailnet.ValidEndpoint)
}

// OfferReachable reports whether a phone on another device can dial at least one endpoint in offer.
func OfferReachable(offer protocol.PairingOffer) bool {
	if offer.TailnetURL != "" {
		return true
	}
	for _, raw := range protocol.SealedURLs(offer.Addresses) {
		if urlReachable(raw) {
			return true
		}
	}
	if offer.DirectURL != "" {
		if anytls.IsURI(offer.DirectURL) {
			return true
		}
		if urlReachable(offer.DirectURL) {
			return true
		}
	}
	return false
}

func urlReachable(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsUnspecified() {
			return false
		}
	}
	return true
}

func displayHostName(names ...string) string {
	for _, n := range names {
		n = strings.TrimSpace(strings.TrimSuffix(n, ".local"))
		if n != "" {
			return n
		}
	}
	return ""
}

func collectFleetHostNames(localID, localName, entryID, entryHost string, hosts []protocol.ConnectedHost, privateHosts bool) []string {
	var out []string
	seenID := map[string]bool{}
	add := func(id, name string) {
		name = displayHostName(name, id)
		if name == "" {
			return
		}
		if id != "" {
			if seenID[id] {
				return
			}
			seenID[id] = true
		} else if slices.Contains(out, name) {
			return
		}
		out = append(out, name)
	}
	if privateHosts {
		add(localID, localName)
		return out
	}
	add(entryID, entryHost)
	add(localID, localName)
	type namedHost struct{ id, name string }
	var rest []namedHost
	for _, h := range hosts {
		if h.Disabled {
			continue
		}
		id := cmp.Or(h.ServerID, h.ID)
		if id != "" && seenID[id] {
			continue
		}
		name := displayHostName(h.Name, h.ServerID, h.ID)
		if name == "" {
			continue
		}
		if id != "" {
			seenID[id] = true
		}
		rest = append(rest, namedHost{id: id, name: name})
	}
	slices.SortFunc(rest, func(a, b namedHost) int {
		if c := cmp.Compare(a.name, b.name); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	for _, r := range rest {
		out = append(out, r.name)
	}
	return out
}

// dialLocalAddr converts a wildcard listen address (0.0.0.0:port or [::]:port) into a loopback dial address so the local CLI can connect across platforms.
func dialLocalAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	switch host {
	case "", "0.0.0.0":
		return net.JoinHostPort("127.0.0.1", port)
	case "::":
		return net.JoinHostPort("::1", port)
	default:
		return addr
	}
}

// PrintFleetPairing renders the terminal QR code, fleet pairing details, and link in table mode.
func PrintFleetPairing(p FleetPairing, showInvitationID bool) {
	if qr, err := cmdutil.TerminalQR(p.Link); err == nil {
		fmt.Print(qr)
	}
	switch {
	case p.Delegated:
		fmt.Printf("This computer only listens locally, so the phone pairs through %s to reach the whole fleet (%d computers: %s).\n",
			p.EntryHost, len(p.FleetHosts), strings.Join(p.FleetHosts, ", "))
	case p.Private:
		fmt.Printf("Scan with the Kaji app on your phone to connect to %s (private_hosts is enabled, so other fleet computers are not shared).\n", p.EntryHost)
	case len(p.FleetHosts) > 1:
		fmt.Printf("Scan with the Kaji app on your phone to connect to the whole fleet (%d computers: %s; entry: %s).\n",
			len(p.FleetHosts), strings.Join(p.FleetHosts, ", "), p.EntryHost)
	case p.FleetEntry:
		fmt.Println("Scan with the Kaji app on your phone to connect to this fleet. Computers added to this fleet later are reached through the same pairing.")
	default:
		fmt.Printf("Scan with the Kaji app on your phone to connect to %s.\n", p.EntryHost)
	}
	if p.Invitation.ID != "" {
		perms := formatPermissions(p.Invitation.Permissions)
		expires := p.Invitation.ExpiresAt.Local().Format(time.RFC3339)
		if showInvitationID {
			fmt.Printf("Invitation %s (%s), expires %s\n", p.Invitation.ID, perms, expires)
		} else {
			fmt.Printf("Access: %s · Expires: %s\n", perms, expires)
		}
	}
	if !p.Reachable {
		fmt.Println("Warning: this daemon only listens on loopback and has no reachable fleet entry, so a phone cannot scan and reach it directly.")
		fmt.Println("Expose a reachable address first, then run `kaji pair` again:")
		fmt.Println("  LAN:       kaji onboard --listen 0.0.0.0:6767 (or kaji daemon config set listen_addr 0.0.0.0:6767 && kaji daemon restart)")
		fmt.Println("  Tailscale: kaji tailscale login")
		fmt.Println("  Proxy/DNS: kaji daemon config set addresses <host-or-url>")
		fmt.Println("  AnyTLS:    kaji pair --anytls -")
	}
	fmt.Println("Pairing link:")
	fmt.Println(p.Link)
}
