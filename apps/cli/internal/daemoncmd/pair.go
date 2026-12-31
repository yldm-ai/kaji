//go:build !js

package daemoncmd

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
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

const (
	// handOnTimeout bounds the search for a computer that issues the invitation instead, so that time is left to issue it here.
	handOnTimeout = 8 * time.Second
	// handOnTry is how long one of them may take.
	handOnTry = 5 * time.Second
)

// pairing is an invitation as a person gets to see it.
type pairing struct {
	protocol.CreateInvitationResponse
	// asked is the computer that was asked for the invitation when another one of its fleet issued it, and otherwise empty.
	asked string
	// computers are those that the paired device sees, the one that it enters by first.
	computers []string
}

// NewDaemonPairCmd returns `kaji daemon pair`, which is also `kaji pair`.
func NewDaemonPairCmd() *cobra.Command {
	var anyTLSLink, pairPreset string
	cmd := &cobra.Command{
		Use:   "pair",
		Short: "Print a QR code and a pairing link that connect a phone to the fleet",
		Long:  "Print a QR code and a pairing link for a phone or another remote client. The link works once, for 15 minutes. The device reaches the whole fleet through the computer it is paired with. When this computer listens only for itself, one of its fleet that other devices can reach issues the link.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if anyTLSLink == "-" {
				line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && (err != io.EOF || line == "") {
					return err
				}
				anyTLSLink = strings.TrimSpace(line)
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			preset := protocol.AccessPreset(strings.TrimSpace(pairPreset))
			if preset == "" {
				preset = protocol.PresetOwner
				if access := cl.ServerInfo().Access; access != nil && protocol.PresetFor(access.Permissions) != protocol.PresetOwner {
					preset = protocol.PresetOperator
				}
			}
			req := protocol.CreateInvitationRequest{Preset: preset}
			var p pairing
			if anyTLSLink == "" {
				p, err = pairWithFleet(ctx, cl, req)
			} else if p, err = pairHere(ctx, cl, req); err == nil {
				// The AnyTLS server stands before this computer, so no other one can issue the link.
				p.Offer, p.Link, err = OfferThroughAnyTLS(p.Offer, anyTLSLink)
			}
			if err != nil {
				return err
			}
			out := map[string]any{"offer": p.Offer, "url": p.Link, "preset": preset, "expiresAt": p.Invitation.ExpiresAt, "reachable": offerReachable(p.Offer)}
			cmdutil.PrintOutputIDs(out, []string{p.Link}, p.print)
			return nil
		},
	}
	cmd.Flags().StringVar(&anyTLSLink, "anytls", "", "Lead the paired device through an AnyTLS server: anytls://password@server:port/?daemon=<this computer's LAN address>, or - to read the link from standard input. The pairing link then holds the AnyTLS password")
	cmd.Flags().StringVar(&pairPreset, "preset", "", "Access preset for the paired device: owner, operator, or viewer (default owner)")
	return cmd
}

// pairHere has the daemon behind cl issue the invitation.
func pairHere(ctx context.Context, cl *client.Client, req protocol.CreateInvitationRequest) (pairing, error) {
	inv, err := cl.CreateInvitation(ctx, req)
	if err != nil {
		return pairing{}, err
	}
	// The names are only told to the person, so the link does not depend on them.
	hosts, _ := cl.ListHubHosts(ctx)
	return pairing{CreateInvitationResponse: inv, computers: fleetNames(inv.Offer, hosts)}, nil
}

// pairWithFleet returns an invitation that a phone can use, if there is a way. When no other device reaches the daemon behind cl, a computer of its fleet that they do reach issues it. The rights of cl hold there too, so the invitation cannot give more than cl has.
func pairWithFleet(ctx context.Context, cl *client.Client, req protocol.CreateInvitationRequest) (pairing, error) {
	if own, err := cl.GetPairingOffer(ctx); err == nil && !offerReachable(own) {
		if p, ok := pairElsewhere(ctx, cl, req); ok {
			p.asked = cmp.Or(own.Hostname, "This computer")
			return p, nil
		}
	}
	return pairHere(ctx, cl, req)
}

// pairElsewhere has the first computer of the fleet that can do it issue the invitation.
func pairElsewhere(ctx context.Context, cl *client.Client, req protocol.CreateInvitationRequest) (pairing, bool) {
	ctx, cancel := context.WithTimeout(ctx, handOnTimeout)
	defer cancel()
	hosts, err := cl.ListHubHosts(ctx)
	if err != nil {
		return pairing{}, false
	}
	for _, h := range entryComputers(hosts) {
		if p, ok := pairAt(ctx, cl, h.ServerID, req); ok {
			return p, true
		}
	}
	return pairing{}, false
}

func pairAt(ctx context.Context, cl *client.Client, serverID string, req protocol.CreateInvitationRequest) (pairing, bool) {
	ctx, cancel := context.WithTimeout(ctx, handOnTry)
	defer cancel()
	// A computer that does not list the one behind cl, as when one of them keeps its hosts to itself, would lead the phone past it.
	var hosts []protocol.ConnectedHost
	if err := cl.RouteCall(ctx, serverID, protocol.MsgHubHostsReq, nil, &hosts); err != nil {
		return pairing{}, false
	}
	self := cl.ServerInfo().ServerID
	if !slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == self && !h.Disabled }) {
		return pairing{}, false
	}
	var inv protocol.CreateInvitationResponse
	if err := cl.RouteCall(ctx, serverID, protocol.MsgAccessInviteCreateReq, req, &inv); err != nil {
		return pairing{}, false
	}
	if !offerReachable(inv.Offer) {
		// Its addresses have changed since the fleet heard of them.
		_ = cl.RouteCall(ctx, serverID, protocol.MsgAccessInviteRevokeReq, protocol.AccessIDRequest{ID: inv.Invitation.ID}, nil)
		return pairing{}, false
	}
	return pairing{CreateInvitationResponse: inv, computers: fleetNames(inv.Offer, hosts)}, true
}

// entryComputers returns the hosts that take paired devices, those on Tailscale first because a phone reaches them from any network.
func entryComputers(hosts []protocol.ConnectedHost) []protocol.ConnectedHost {
	var tailscale, others []protocol.ConnectedHost
	for _, h := range hosts {
		urls := protocol.SealedURLs(h.EntryAddresses)
		if h.ServerID == "" || h.Disabled || h.Status != "online" || h.EntryKey == "" || !slices.ContainsFunc(urls, urlReachable) {
			continue
		}
		if slices.ContainsFunc(urls, tailnet.ValidEndpoint) {
			tailscale = append(tailscale, h)
		} else {
			others = append(others, h)
		}
	}
	return append(tailscale, others...)
}

// fleetNames names the computer that offer leads to, and the hosts that it passes devices on to.
func fleetNames(offer protocol.PairingOffer, hosts []protocol.ConnectedHost) []string {
	out := []string{cmp.Or(offer.Hostname, "this computer")}
	for _, h := range hosts {
		if !h.Disabled && (h.ServerID == "" || h.ServerID != offer.ServerID) {
			out = append(out, cmp.Or(h.Name, h.ServerID, h.ID))
		}
	}
	return out
}

// offerReachable reports whether offer has an address that leads to the daemon from another device.
func offerReachable(offer protocol.PairingOffer) bool {
	return offer.TailnetURL != "" || anytls.IsURI(offer.DirectURL) || urlReachable(offer.DirectURL) || slices.ContainsFunc(protocol.SealedURLs(offer.Addresses), urlReachable)
}

func urlReachable(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.Unmap().IsLoopback() && !ip.IsUnspecified()
	}
	return host != "" && host != "localhost" && !strings.HasSuffix(host, ".localhost")
}

// print shows the QR code and the link, where they lead and what they allow.
func (p pairing) print() {
	if qr, err := cmdutil.TerminalQR(p.Link); err == nil {
		fmt.Print(qr)
	}
	if p.asked != "" {
		fmt.Printf("%s listens only for itself, so this link leads to %s, which passes the phone on.\n", p.asked, p.computers[0])
	}
	if len(p.computers) > 1 {
		fmt.Printf("Scan it with Kaji on a phone to connect to the whole fleet, %d computers: %s.\n", len(p.computers), strings.Join(p.computers, ", "))
	} else {
		fmt.Printf("Scan it with Kaji on a phone to connect to %s.\n", p.computers[0])
	}
	fmt.Println(linkAllows(p.Invitation.Permissions))
	fmt.Printf("It works once, until %s.\n", p.Invitation.ExpiresAt.Local().Format("2006-01-02 15:04"))
	if !offerReachable(p.Offer) {
		fmt.Println("Warning: no phone can reach this link, because the daemon listens only for its own computer. Do one of these and pair again:")
		fmt.Printf("  %-48s %s\n", "kaji tailscale login", "reach it from anywhere over Tailscale")
		fmt.Printf("  %-48s %s\n", "kaji daemon config set listen_addr 0.0.0.0:6767", "listen on the local network, after kaji daemon restart")
		fmt.Printf("  %-48s %s\n", "kaji daemon config set addresses <host:port>", "name the proxy or forwarded port in front of it")
	}
	fmt.Println("Pairing link:")
	fmt.Println(p.Link)
}

// linkAllows says what a link with perms gives to the person who opens it.
func linkAllows(perms []protocol.DaemonPermission) string {
	switch protocol.PresetFor(perms) {
	case protocol.PresetOwner:
		return "Whoever opens this link gets owner access: full control of this computer and the computers connected to it, with their screens and settings. --preset operator or --preset viewer gives less."
	case protocol.PresetOperator:
		return "Whoever opens this link gets operator access: sessions, files, terminals and workspaces, but no screens or settings."
	case protocol.PresetViewer:
		return "Whoever opens this link gets viewer access: it reads workspaces and sessions and changes nothing."
	}
	return "Whoever opens this link gets these rights: " + strings.Join(permissionNames(perms), ", ") + "."
}
