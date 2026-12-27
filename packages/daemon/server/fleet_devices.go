//go:build !js

package server

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A device that is paired with one computer of a fleet can enter by any, so it does not lose the fleet with the computer it was paired with. The daemons tell each other the digests of the credentials, the rights and what was revoked, and where each can be reached.
//
// Note: whose word counts for that is in .agents/notes/implemented/architecture/2026-12-27-the-fleet-outlives-its-entry.md.

// maxFleetDevices bounds what one exchange can bring.
const maxFleetDevices = 10000

// tailnetStartsWithin is how long the fleet keeps the last addresses of a daemon whose Tailscale node starts. One that is signed out does not get further than that.
const tailnetStartsWithin = 2 * time.Minute

// selfEntry are the addresses at which paired devices reach this daemon with its key, that of its own Tailscale node first. ok is false while the node starts, so that a restart does not take its address back.
func (d *Daemon) selfEntry(ctx context.Context) (addresses, key string, ok bool) {
	addresses, key = d.addresses(), d.cfgMgr.PairingOffer("").DaemonPublicKey
	if d.conn.tailnet == nil {
		return addresses, key, true
	}
	st, err := d.conn.tailnet.Manage(ctx, protocol.TailnetRequest{Action: "status"})
	if err == nil && st.IP != "" {
		return strings.TrimSpace(net.JoinHostPort(st.IP, protocol.DefaultDaemonPort) + " " + addresses), key, true
	}
	return addresses, key, err == nil && !d.conn.tailnet.Enabled() || time.Since(d.startedAt) > tailnetStartsWithin
}

// takeFleetDevices takes over the devices that another daemon knows. Sessions of a device whose rights changed get the new ones, and those of a revoked one end.
func (d *Daemon) takeFleetDevices(devices []protocol.FleetDevice) error {
	if len(devices) > maxFleetDevices {
		return errors.New("the other daemon has too many paired devices")
	}
	// What has to end does so without accessMu.
	var after []func()
	defer func() {
		for _, fn := range after {
			fn()
		}
	}()
	d.accessMu.Lock()
	defer d.accessMu.Unlock()
	for _, dev := range devices {
		if !strings.HasPrefix(dev.ID, "pr-") {
			return fmt.Errorf("%q is no paired device", dev.ID)
		}
		if digest, err := hex.DecodeString(dev.TokenHash); !dev.Revoked && (err != nil || len(digest) != 32) {
			return fmt.Errorf("the device %s has no digest of a credential", dev.ID)
		}
		news, err := d.store.MergeFleetDevice(dev)
		if err != nil {
			return err
		}
		if !news {
			continue
		}
		if dev.Revoked {
			live := d.lockOut(dev.ID)
			after = append(after, func() { d.endRevoked(dev.ID, live, "credential revoked") })
		} else if p, ok, err := d.store.GetPrincipal(dev.ID); err == nil && ok {
			live := d.applyGrants(p)
			after = append(after, func() { d.endNarrowed(p, live) })
		}
	}
	return nil
}

// forgetFleetDevices takes the devices of the fleet that this daemon left their access here.
func (d *Daemon) forgetFleetDevices() {
	d.accessMu.Lock()
	ids, err := d.store.ForgetFleetDevices()
	live := map[string][]*wsClient{}
	for _, id := range ids {
		live[id] = d.lockOut(id)
	}
	d.accessMu.Unlock()
	if err != nil {
		d.logger().Error("forget the devices of the fleet", "error", err)
	}
	for id, sessions := range live {
		d.endRevoked(id, sessions, "this computer left the fleet")
	}
}
