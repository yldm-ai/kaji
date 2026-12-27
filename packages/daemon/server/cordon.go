//go:build !js

package server

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The control computer of a fleet is cordoned: it has protocol.ControlTaint unless placement.control_work is set, so what keeps the fleet going is not slowed down by the work of the fleet.
//
// Note: what the cordon holds back and what it lets through is in .agents/notes/implemented/architecture/2026-12-27-the-control-computer-is-cordoned.md.

const (
	// heldBackRetry is how often sessions that were held back ask again, and how often the build slots follow the load.
	heldBackRetry = 5 * time.Second
	// admissionWarmUp is how long a session that goes on keeps its reservation, until its work shows in the readings.
	admissionWarmUp = 30 * time.Second
	// overloaded is the load average per core from which builds get half of their slots. A single build that uses all cores stays below it.
	overloaded = 1.5
)

// cordoned reports whether this computer takes no work because it controls others. One that is alone has nobody to leave the work to.
func (d *Daemon) cordoned(cfg protocol.PlacementConfig) bool {
	if cfg.ControlWork || !d.isControl() {
		return false
	}
	hosts, err := d.listHosts()
	return err == nil && slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool { return !h.Disabled })
}

// placementConfig is the placement config in effect.
func (d *Daemon) placementConfig() protocol.PlacementConfig {
	cfg := d.cfgMgr.Config().Placement
	if d.cordoned(cfg) && !slices.Contains(cfg.Taints, protocol.ControlTaint) {
		cfg.Taints = append(slices.Clone(cfg.Taints), protocol.ControlTaint)
	}
	return cfg
}

// admitSession says why a session may not go on by itself now, "" when it may, and then keeps room for it.
func (d *Daemon) admitSession(snap protocol.SessionSnapshot, byPerson bool) string {
	cfg := d.placementConfig()
	if !byPerson && slices.Contains(cfg.Taints, protocol.ControlTaint) && !protocol.SessionTolerates(snap.Labels, protocol.ControlTaint) {
		return "this is the control computer, and the session does not tolerate " + protocol.ControlTaint
	}
	ctx, cancel := context.WithTimeout(context.Background(), heldBackRetry)
	defer cancel()
	// The session is here already, so only the load counts, and not what keeps new work away.
	r := d.loadReading(ctx)
	r.DiskFree, r.Draining, r.NoGit, r.NoAgents = nil, false, false, false
	cfg.Disabled = false
	id, load := d.gauge.Reserve(r, cfg)
	if id == "" {
		return "the host " + placementReason(load.Reason, &load, protocol.HostRules{})
	}
	time.AfterFunc(admissionWarmUp, func() { d.gauge.Release(id) })
	return ""
}

// followLoad lets held sessions go on once there is room and fits the build slots to the load, until ctx ends.
func (d *Daemon) followLoad(ctx context.Context) {
	t := time.NewTicker(heldBackRetry)
	defer t.Stop()
	for {
		d.fitBuildSlots(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.sessions.RetryHeldBack()
		}
	}
}

// fitBuildSlots sets how many build tools may run at once: one while the memory is at its cap, and half as many as usual while far more processes want the cores than there are.
func (d *Daemon) fitBuildSlots(ctx context.Context) {
	cfg := d.placementConfig()
	r := d.loadReading(ctx)
	load := d.gauge.Load(r, cfg)
	n := cfg.BuildSlots(r.Cores, r.MemoryTotal)
	switch {
	case load.MemoryPercent != nil && *load.MemoryPercent >= float64(load.Caps.MaxMemoryPercent):
		n = 1
	case load.LoadPerCore() > overloaded:
		n = max(n/2, 1)
	}
	d.setBuildSlots(n, fmt.Sprintf("load average %.1f per core", load.LoadPerCore()))
}

func (d *Daemon) setBuildSlots(n int, why string) {
	was, err := d.buildSlots.Set(n)
	if err != nil {
		d.logger().Warn("set how many build tools may run at once", "err", err)
	} else if was != n {
		d.logger().Info("build tools that may run at once", "slots", n, "before", was, "why", why)
	}
}
