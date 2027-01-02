//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Every daemon is an entry to the whole fleet: an app that is connected to one lists, opens and answers the sessions of all. The entry passes requests (hub.route.call) and whole sessions (hub.route.open) on, itself or, where it does not reach the host, through the control computer. A device has the rights on every host that it has here. The host that does the work checks them, as much of that depends on what a request holds: a passed-on session says in its hello which rights it is limited to (Envelope.Permissions).
//
// Note: why the rights travel along, and what was rejected, is in .agents/notes/implemented/architecture/2026-12-27-every-computer-opens-the-fleet.md.

const (
	entryDialTimeout = 15 * time.Second
	// entryDirectTimeout is how long a host may take to answer this daemon when the control computer reaches it too.
	entryDirectTimeout = 4 * time.Second
	// entryDetour is how long the way through the control computer goes first after a host did not answer this daemon.
	entryDetour = 5 * time.Minute
	// entrySearchTimeout is how long the hosts have to say whether a session is theirs. It is below the 15 seconds that a command waits for its answer.
	entrySearchTimeout = 10 * time.Second
	// limitedIdle is how long a session with a device's rights stays open after its last request.
	limitedIdle = 5 * time.Minute
)

// fleetEntry is what this daemon keeps to pass devices on.
type fleetEntry struct {
	mu sync.Mutex
	// limited are the open sessions with less than the owner's rights, by host and rights. Devices with the same rights share one.
	limited map[string]*limitedSession
	opening singleflight.Group
	// unreached is when a host last did not answer this daemon, by serverId.
	unreached map[string]time.Time
}

type limitedSession struct {
	cli  *client.Client
	stop *time.Timer
}

// fleetHosts lists the hosts of this daemon, and those that only the control computer reaches.
func (d *Daemon) fleetHosts() ([]protocol.ConnectedHost, error) {
	list, err := d.listHosts()
	if err != nil {
		return nil, err
	}
	list = append(list, d.conn.links.Elsewhere(list)...)
	members, err := d.store.FleetMembers()
	if err != nil {
		return nil, err
	}
	for i := range list {
		m := members[list[i].ServerID]
		list[i].EntryAddresses, list[i].EntryKey = m.EntryAddresses, m.EntryKey
	}
	return list, nil
}

// entryHost finds the host that ref means among fleetHosts.
func (d *Daemon) entryHost(ref string) (protocol.ConnectedHost, error) {
	h, ok := d.conn.links.Resolve(ref)
	if !ok {
		list, err := d.fleetHosts()
		if err != nil {
			return h, err
		}
		if h, err = protocol.FindConnectedHost(list, ref); err != nil {
			return h, err
		}
	}
	if h.Disabled {
		return h, fmt.Errorf("connected host %q %w", h.Name, protocol.ErrHostDisabled)
	}
	return h, nil
}

// errOldHost refuses to pass a device on to a daemon that would give it all rights.
func errOldHost(name string) error {
	return fmt.Errorf("%s runs an older Kaji that does not know the rights of this device; update it", name)
}

// viaControl returns the link to the control computer if that can pass a client on to h.
func (d *Daemon) viaControl(h protocol.ConnectedHost, viaLink bool) *client.Client {
	// One hop at most, so two daemons that disagree about the role cannot send a client in a circle.
	if viaLink || d.isControl() || h.ServerID == "" || h.ServerID == d.conn.fleet.Control() {
		return nil
	}
	cli, _, err := d.controlLink()
	if err != nil || !cli.ServerInfo().Features.FleetEntry {
		return nil
	}
	return cli
}

// onTheWay runs direct with the link to h, or detour with that to the control computer when h does not answer this daemon. direct is not run again and detour not tried once direct has begun.
func (d *Daemon) onTheWay(ctx context.Context, h protocol.ConnectedHost, viaLink bool, direct, detour func(ctx context.Context, cli *client.Client) error) error {
	control := d.viaControl(h, viaLink)
	if h.URL == "" && control == nil {
		return fmt.Errorf("%w: only the control computer reaches %s", hub.ErrHostNotConnected, h.Name)
	}
	e := &d.conn.entry
	e.mu.Lock()
	away := time.Since(e.unreached[h.ServerID]) < entryDetour
	e.mu.Unlock()
	if control != nil && (away || h.URL == "") && d.conn.links.Reachable(h.ServerID) {
		return detour(ctx, control)
	}
	dctx, cancel := ctx, context.CancelFunc(func() {})
	if control != nil && d.conn.links.Reachable(h.ServerID) {
		dctx, cancel = context.WithTimeout(ctx, entryDirectTimeout)
	}
	cli, _, err := d.conn.links.Dial(dctx, h.ID)
	cancel()
	if err == nil {
		e.mu.Lock()
		delete(e.unreached, h.ServerID)
		e.mu.Unlock()
		return direct(ctx, cli)
	}
	if control == nil || ctx.Err() != nil {
		return err
	}
	e.mu.Lock()
	if e.unreached == nil {
		e.unreached = map[string]time.Time{}
	}
	e.unreached[h.ServerID] = time.Now()
	e.mu.Unlock()
	if derr := detour(ctx, control); derr != nil {
		return fmt.Errorf("%w; through the control computer: %w", err, derr)
	}
	return nil
}

// openHost opens a new connection to h, on which the first message is the hello. limited says that the hello will limit the session, which the host has to know about.
func (d *Daemon) openHost(ctx context.Context, h protocol.ConnectedHost, viaLink, limited bool) (transport relay.Transport, err error) {
	ctx, cancel := context.WithTimeout(ctx, entryDialTimeout)
	defer cancel()
	err = d.onTheWay(ctx, h, viaLink, func(ctx context.Context, cli *client.Client) (err error) {
		if limited && !cli.ServerInfo().Features.FleetEntry {
			return errOldHost(h.Name)
		}
		transport, err = hub.DialHostTransport(ctx, h)
		return err
	}, func(ctx context.Context, cli *client.Client) error {
		rt, err := cli.OpenRouteWith(ctx, protocol.HostRouteOpenRequest{HostID: h.ServerID, Limited: limited})
		if err != nil {
			return err
		}
		transport = rt
		return nil
	})
	return transport, err
}

// callHost sends one request to the host that ref means, with the rights of client c.
func (d *Daemon) callHost(ctx context.Context, c *wsClient, ref, msgType string, req, out any) error {
	h, err := d.entryHost(ref)
	if err != nil {
		return err
	}
	perms := c.permissions()
	if perms.mayStartWork() {
		if err := d.wakeForWork(ctx, h, msgType); err != nil {
			return err
		}
		d.openReposOf(ctx, h.ID, msgType, req)
	}
	if !perms.isOwner() {
		cli, err := d.limitedSession(ctx, h, perms, c.viaLink())
		if err != nil {
			return err
		}
		return cli.Call(ctx, msgType, req, out)
	}
	return d.onTheWay(ctx, h, c.viaLink(), func(ctx context.Context, cli *client.Client) error {
		return cli.Call(ctx, msgType, req, out)
	}, func(ctx context.Context, cli *client.Client) error {
		return cli.RouteCall(ctx, h.ServerID, msgType, req, out)
	})
}

// sessionHost finds the other host that has a session. The host that the ID names is asked first. An ID without one, or one of a host that was renamed since, goes to all hosts at once, so that one that does not answer holds nobody up.
func (d *Daemon) sessionHost(ctx context.Context, c *wsClient, sessionID string) (protocol.ConnectedHost, bool) {
	// A request that came over a link is where its sender wanted it. Asking on from here could go round in a circle. What is no ID is a title or the start of an ID, which only this daemon's own sessions are searched for.
	if c.viaLink() || !protocol.IsSessionID(sessionID) {
		return protocol.ConnectedHost{}, false
	}
	if _, ok := d.sessions.Get(sessionID); ok {
		return protocol.ConnectedHost{}, false
	}
	hosts, err := d.fleetHosts()
	if err != nil {
		return protocol.ConnectedHost{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, entrySearchTimeout)
	defer cancel()
	var named, others []protocol.ConnectedHost
	for _, h := range hosts {
		switch {
		case h.ServerID == "" || h.ServerID == d.cfgMgr.ServerID() || h.Disabled:
		case strings.HasPrefix(sessionID, protocol.SessionIDPrefix(h.Name)):
			named = append(named, h)
		default:
			others = append(others, h)
		}
	}
	for _, group := range [][]protocol.ConnectedHost{named, others} {
		if h, ok := d.askForSession(ctx, c, group, sessionID); ok {
			return h, true
		}
	}
	return protocol.ConnectedHost{}, false
}

// askForSession asks all hosts at once for a session and returns the first that has it.
func (d *Daemon) askForSession(ctx context.Context, c *wsClient, hosts []protocol.ConnectedHost, sessionID string) (protocol.ConnectedHost, bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	found := make(chan *protocol.ConnectedHost, len(hosts))
	for _, h := range hosts {
		go func() {
			var snap protocol.SessionSnapshot
			err := d.callHost(ctx, c, h.ServerID, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &snap)
			if err != nil || snap.ID != sessionID {
				found <- nil
				return
			}
			found <- &h
		}()
	}
	for range hosts {
		select {
		case h := <-found:
			if h != nil {
				return *h, true
			}
		case <-ctx.Done():
			return protocol.ConnectedHost{}, false
		}
	}
	return protocol.ConnectedHost{}, false
}

// limitedSession returns a session with h that has the rights perms and no more.
func (d *Daemon) limitedSession(ctx context.Context, h protocol.ConnectedHost, perms sessionPermissions, viaLink bool) (*client.Client, error) {
	e := &d.conn.entry
	key := fmt.Sprintf("%s\x00%x", cmp.Or(h.ServerID, h.ID), uint32(perms))
	open := func() *client.Client {
		e.mu.Lock()
		defer e.mu.Unlock()
		if s := e.limited[key]; s != nil && s.cli.Connected() {
			s.stop.Reset(limitedIdle)
			return s.cli
		}
		return nil
	}
	if cli := open(); cli != nil {
		return cli, nil
	}
	ch := e.opening.DoChan(key, func() (any, error) {
		if cli := open(); cli != nil {
			return cli, nil
		}
		// Others wait for it too, so it does not end with the first request.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), entryDialTimeout)
		defer cancel()
		cli := client.New(client.Options{
			ClientType:  protocol.ClientCLI,
			ClientName:  "Kaji device session",
			Permissions: perms.list(),
			// Without one here, the control computer adds the credential that it has for the host.
			AuthToken: h.AuthToken,
			Dialer:    func(ctx context.Context) (relay.Transport, error) { return d.openHost(ctx, h, viaLink, true) },
		}, client.EventHandlers{})
		if err := cli.Connect(ctx); err != nil {
			return nil, err
		}
		if a := cli.ServerInfo().Access; a == nil || !perms.covers(a.Permissions) {
			_ = cli.Close()
			return nil, errOldHost(h.Name)
		}
		s := &limitedSession{cli: cli}
		e.mu.Lock()
		defer e.mu.Unlock()
		if d.stopping() {
			_ = cli.Close()
			return nil, errors.New("the daemon is closing")
		}
		if e.limited == nil {
			e.limited = map[string]*limitedSession{}
		}
		if old := e.limited[key]; old != nil {
			old.stop.Stop()
			_ = old.cli.Close()
		}
		e.limited[key] = s
		s.stop = time.AfterFunc(limitedIdle, func() { e.endIdle(key, s) })
		return cli, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(*client.Client), nil
	}
}

// peer returns a connection with the owner's rights to the host that ref means. A host that only the control computer reaches, such as a cloud node, is reached through that one.
func (d *Daemon) peer(ctx context.Context, ref string) (*client.Client, error) {
	if h, ok := d.conn.links.Resolve(ref); ok {
		cli, _, err := d.conn.links.Dial(ctx, h.ID)
		return cli, err
	}
	h, err := d.entryHost(ref)
	if err != nil {
		return nil, err
	}
	cli, err := d.limitedSession(ctx, h, sessionPermissions(allPermsMask), false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", hub.ErrHostNotConnected, err)
	}
	return cli, nil
}

// callPeer sends one request to the host that ref means, on the way that peer takes.
func (d *Daemon) callPeer(ctx context.Context, ref, msgType string, req, out any) error {
	if _, ok := d.conn.links.Resolve(ref); ok {
		return d.conn.links.Call(ctx, ref, msgType, req, out)
	}
	cli, err := d.peer(ctx, ref)
	if err != nil {
		return err
	}
	return cli.Call(ctx, msgType, req, out)
}

// endIdle closes s, unless a request is still under way.
func (e *fleetEntry) endIdle(key string, s *limitedSession) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.limited[key] != s {
		return
	}
	if s.cli.Connected() && !s.cli.Idle() {
		s.stop.Reset(limitedIdle)
		return
	}
	delete(e.limited, key)
	_ = s.cli.Close()
}

func (e *fleetEntry) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, s := range e.limited {
		s.stop.Stop()
		_ = s.cli.Close()
		delete(e.limited, key)
	}
}

// limitHello returns the hello of a passed-on session with its rights cut down to perms. Anything but a hello is refused: a daemon takes a connection from its own computer, as one through SSH is, for the owner until the hello says otherwise.
func limitHello(hello string, perms sessionPermissions) (string, error) {
	var env map[string]json.RawMessage
	if err := unmarshalWireJSON([]byte(hello), &env); err != nil {
		return "", errors.New("a session has to begin with a hello")
	}
	// encoding/json takes a field in any case, so a second spelling of one would count too.
	take := func(name string) (raw json.RawMessage, err error) {
		for key, v := range env {
			if !strings.EqualFold(key, name) {
				continue
			}
			if key != name {
				return nil, fmt.Errorf("the hello has the unknown field %q", key)
			}
			raw = v
		}
		return raw, nil
	}
	typ, err := take("type")
	if err != nil {
		return "", err
	}
	if string(typ) != `"`+string(protocol.EnvelopeHello)+`"` {
		return "", errors.New("a session has to begin with a hello")
	}
	raw, err := take("permissions")
	if err != nil {
		return "", err
	}
	if len(raw) > 0 && string(raw) != "null" {
		var asked []protocol.DaemonPermission
		if err := unmarshalWireJSON(raw, &asked); err != nil {
			return "", err
		}
		perms &= newSessionPermissions(asked)
	}
	permRaw, err := marshalWireJSON(perms.cachedList())
	if err != nil {
		return "", err
	}
	env["permissions"] = json.RawMessage(permRaw)
	out, err := marshalWireJSON(env)
	return string(out), err
}
