//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// computerApps knows which apps of this computer the user let sessions use while DaemonConfig.ComputerUseAsks is on.
type computerApps struct {
	mu sync.Mutex
	// once are the IDs of the apps allowed for one session, by session ID.
	once map[string]map[string]bool
	// asking has two calls of a session for one app share the question.
	asking singleflight.Group
}

func (c *computerApps) allowOnce(sessionID, app string) {
	app = strings.ToLower(app)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.once == nil {
		c.once = map[string]map[string]bool{}
	}
	if c.once[sessionID] == nil {
		c.once[sessionID] = map[string]bool{}
	}
	c.once[sessionID][app] = true
}

func (c *computerApps) allowedOnce(sessionID, app string) bool {
	app = strings.ToLower(app)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.once[sessionID][app]
}

func (c *computerApps) forget(app string) {
	app = strings.ToLower(app)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, apps := range c.once {
		delete(apps, app)
	}
}

func (c *computerApps) forgetAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.once)
}

// forgetSession drops what was allowed for a session that is gone.
func (c *computerApps) forgetSession(sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.once, sessionID)
}

func sameApp(id string) func(protocol.ComputerApp) bool {
	return func(a protocol.ComputerApp) bool { return strings.EqualFold(a.ID, id) }
}

func (d *Daemon) computerAppAllowed(a remotedesktop.Controller, app remotedesktop.App) bool {
	return d.computerApps.allowedOnce(a.ID, app.ID()) || slices.ContainsFunc(d.cfgMgr.Config().ComputerUseApps, sameApp(app.ID()))
}

// AskForApps implements mcp.ComputerTools.
func (c daemonComputerTools) AskForApps(ctx context.Context, a remotedesktop.Controller, step func() error) error {
	// A drag has an app at each end, and another one may have come to the front since.
	for range 4 {
		err := step()
		var need *remotedesktop.AppNotAllowedError
		if !errors.As(err, &need) {
			return err
		}
		if err := c.d.askForComputerApp(ctx, a, need.App); err != nil {
			return err
		}
		c.d.remoteDesktop.BringForward(need.App)
	}
	return errors.New("the apps on this screen keep changing; take a computer_screenshot and try again")
}

func (d *Daemon) askForComputerApp(ctx context.Context, a remotedesktop.Controller, app remotedesktop.App) error {
	_, err, _ := d.computerApps.asking.Do(a.ID+"\x00"+strings.ToLower(app.ID()), func() (any, error) {
		if d.computerAppAllowed(a, app) {
			return nil, nil
		}
		want := protocol.ComputerApp{ID: app.ID(), Name: app.Name}
		decision, err := d.sessions.AskApp(ctx, a.ID, want)
		switch {
		case err != nil:
			return nil, err
		case decision == protocol.PermissionAllowAlways:
			_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				if !slices.ContainsFunc(c.ComputerUseApps, sameApp(want.ID)) {
					c.ComputerUseApps = append(slices.Clone(c.ComputerUseApps), want)
				}
			})
			return nil, err
		case decision == protocol.PermissionAllowOnce:
			d.computerApps.allowOnce(a.ID, want.ID)
			return nil, nil
		}
		return nil, fmt.Errorf("the user did not let this session use %s; do not try again unless the user asks you to", app.Name)
	})
	return err
}

// forgetComputerApp has sessions ask again before they use the app id.
func (d *Daemon) forgetComputerApp(id string) error {
	known := false
	_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		kept := slices.DeleteFunc(slices.Clone(c.ComputerUseApps), sameApp(id))
		known = len(kept) < len(c.ComputerUseApps)
		c.ComputerUseApps = kept
	})
	if err != nil {
		return err
	}
	if !known {
		return fmt.Errorf("no app %q is allowed for sessions", id)
	}
	d.computerApps.forget(id)
	return nil
}

// remoteDesktopStatus is the service's status with the apps the user allowed.
func (d *Daemon) remoteDesktopStatus() protocol.RemoteDesktopStatus {
	st := d.remoteDesktop.Status()
	st.Apps = d.cfgMgr.Config().ComputerUseApps
	st.Simulators = !st.Supported && d.canSimulate()
	return st
}
