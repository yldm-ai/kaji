//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A standby (PlacementConfig.Standby) takes over from a control computer that is gone. Only a computer that the user prepared does, and only when more than half of the fleet has lost the control computer too and nobody still reaches it. A fleet of two has no such majority, so there a person promotes.
//
// Note: why it takes a standby and a majority is in .agents/notes/implemented/architecture/2026-12-27-one-control-computer.md.

var (
	// failoverAfter is how long the control computer has to be gone. A restart or an update takes less.
	failoverAfter = 3 * time.Minute
	failoverTick  = 10 * time.Second
)

const controlSeenTimeout = 5 * time.Second

// watchControl has a standby take over when the control computer stays away.
func (d *Daemon) watchControl(ctx context.Context) {
	tick := time.NewTicker(failoverTick)
	defer tick.Stop()
	var lost time.Time
	said := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !d.cfgMgr.Config().Placement.Standby || d.isControl() {
			lost, said = time.Time{}, ""
			continue
		}
		_, h, err := d.controlLink()
		if err == nil {
			lost, said = time.Time{}, ""
			continue
		}
		if lost.IsZero() {
			lost = time.Now()
		}
		if time.Since(lost) < failoverAfter {
			continue
		}
		control := d.conn.fleet.Control()
		err = d.controlGone(ctx, control)
		// Somebody may have been promoted while the others were asked.
		if err == nil && d.conn.fleet.Control() == control && ctx.Err() == nil {
			err = d.promote()
		}
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			d.logger().Warn("took over as the control computer", "from", h.Name, "gone", time.Since(lost).Round(time.Second))
		case err.Error() != said:
			said = err.Error()
			d.logger().Warn("the control computer is gone, but this standby does not take over", "control", h.Name, "why", said)
		}
	}
}

// controlGone returns nil when most of the fleet, this daemon included, has lost the control computer and nobody still reaches it.
func (d *Daemon) controlGone(ctx context.Context, control string) error {
	members, err := d.store.FleetMembers()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, controlSeenTimeout)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	total, lost := 0, 1
	var seen error
	for id, m := range members {
		if m.Left() {
			continue
		}
		total++
		if id == control || d.conn.links.IsLocal(id) {
			continue
		}
		wg.Go(func() {
			var res protocol.PlacementControl
			if d.conn.links.Call(ctx, id, protocol.MsgControlSeenReq, nil, &res) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case res.ServerID != control:
				seen = errors.New("another computer follows a different control computer")
			case res.Online:
				seen = errors.New("another computer still reaches it")
			default:
				lost++
			}
		})
	}
	wg.Wait()
	if seen != nil {
		return seen
	}
	if 2*lost <= total {
		return fmt.Errorf("only %d of %d computers confirm that it is gone, and it takes more than half", lost, total)
	}
	return nil
}

// changePlacement applies a change to this host's placement config.
func (d *Daemon) changePlacement(change protocol.PlacementChange) (protocol.PlacementConfig, error) {
	if change.Role != nil && *change.Role == protocol.HostRoleWorker && d.isControl() && len(d.knownHosts()) > 0 {
		return protocol.PlacementConfig{}, errors.New("this is the control computer of its fleet; run `kaji control promote` on another one before it becomes a worker")
	}
	var bad error
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		var next protocol.PlacementConfig
		if next, bad = change.Apply(c.Placement); bad == nil {
			c.Placement = next
		}
	})
	if err = errors.Join(bad, err); err != nil {
		return protocol.PlacementConfig{}, err
	}
	d.logger().Info("placement changed", "role", saved.Placement.Role, "cordoned", saved.Placement.Disabled, "standby", saved.Placement.Standby)
	return saved.Placement, nil
}
