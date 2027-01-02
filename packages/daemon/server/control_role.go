//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// One daemon of a fleet is the control computer (hub.Fleet.Control). It places new work, watches the hosts and keeps a link to each. The others hand it the work that can run anywhere and pass on the questions about the fleet that they are asked. While it is away, they start such work themselves.
//
// Note: why one computer, and why a person chooses it, is in .agents/notes/implemented/architecture/2026-12-27-one-control-computer.md.

// controlAnswerTimeout bounds how long this daemon waits for the control computer to tell of the fleet. It is more than that one waits for its slowest host (controlSessionsTimeout), and leaves this daemon the time to answer itself (controlGitTimeout) before the CLI gives up after 15 seconds. A computer that froze keeps its link for up to half a minute.
const controlAnswerTimeout = 8 * time.Second

// isControl reports whether this daemon is the control computer. One without a fleet is its own.
func (d *Daemon) isControl() bool {
	// Parts that start before the hosts ask too.
	f := d.role.Load()
	return f == nil || f.Control() == d.cfgMgr.ServerID()
}

// controlLink returns the link to the control computer, on the others.
func (d *Daemon) controlLink() (*client.Client, protocol.ConnectedHost, error) {
	cli, h, err := d.conn.links.Client(d.conn.fleet.Control())
	if h.Name == "" {
		h.Name = "the control computer"
	}
	return cli, h, err
}

// controlChanged follows a change of the role.
func (d *Daemon) controlChanged() {
	d.control.hostsChanged()
	d.tasks.hostsChanged()
	d.nodeCreds.Wake()
	d.broadcastHostsChanged()
}

// promote makes this daemon the control computer and its control center.
func (d *Daemon) promote() error {
	if !d.sharesHosts() {
		return errors.New("this daemon keeps its hosts to itself, so it has no fleet to control")
	}
	if d.cfgMgr.Config().Placement.Role == protocol.HostRoleWorker {
		return errors.New("this computer has the role worker, so it cannot become the control computer; change placement.role first")
	}
	return d.control.promote()
}

// viaLink reports whether c identifies as another daemon's host link. Its questions are answered here, never passed on, so that two daemons (even paired with non-owner permissions) that disagree about the control role do not forward to each other until timeout. Trust decisions must use viaOwnerLink instead.
func (c *wsClient) viaLink() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.clientType == protocol.ClientCLI && c.meta.clientInfo != nil && c.meta.clientInfo.Name == "Kaji host link"
}

// viaOwnerLink reports whether c is another daemon's host link authenticated with owner privileges, so paired non-owner devices cannot spoof a host link to bypass trust checks.
func (c *wsClient) viaOwnerLink() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.perms.isOwner() && c.clientType == protocol.ClientCLI && c.meta.clientInfo != nil && c.meta.clientInfo.Name == "Kaji host link"
}

// dropUnchosenMode leaves the mode of a new session to its provider when it comes from a command line or an app that sends the mode that asks although nobody chose it. Newer ones announce that they only send it when it is meant, and other daemons always mean it.
// Note: see .agents/notes/implemented/bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md.
func (c *wsClient) dropUnchosenMode(cfg *protocol.SessionConfig) {
	if cfg == nil || c.viaOwnerLink() {
		return
	}
	c.mu.Lock()
	old := (c.clientType == protocol.ClientCLI || c.clientType == protocol.ClientDesktop) && !c.chosenModes
	c.mu.Unlock()
	if !old {
		return
	}
	if mode := protocol.StartModeNamed(cfg.Mode, cfg.ProfileID); mode != cfg.Mode {
		cfg.Mode, cfg.ModeDropped = mode, true
	}
}

// passToControl has the control computer answer sm and reports whether it did. Otherwise this daemon answers for itself.
func (d *Daemon) passToControl(ctx context.Context, c *wsClient, sm protocol.SessionMessage, respType string) bool {
	out, asked, err := d.askControl(ctx, c, sm)
	if asked {
		d.sendSessionReply(c, respType, sm.RequestID, out, err)
	}
	return asked
}

// askControl returns what the control computer answers sm, unless this daemon answers for itself.
func (d *Daemon) askControl(ctx context.Context, c *wsClient, sm protocol.SessionMessage) (out json.RawMessage, asked bool, err error) {
	if d.isControl() || c.viaLink() {
		return nil, false, nil
	}
	cli, h, err := d.controlLink()
	if perms := c.permissions(); err == nil && !perms.isOwner() {
		// The control computer checks the rights of the device itself.
		cli, err = d.limitedSession(ctx, h, perms, c.viaLink())
	}
	if err != nil {
		return nil, false, nil
	}
	var data any
	if len(sm.Data) > 0 {
		data = sm.Data
	}
	actx := ctx
	switch sm.Type {
	case protocol.MsgControlStatusReq, protocol.MsgControlDigestReq, protocol.MsgControlSessionsReq:
		var cancel context.CancelFunc
		actx, cancel = context.WithTimeout(ctx, controlAnswerTimeout)
		defer cancel()
	case protocol.MsgControlEventsReq:
		var cancel context.CancelFunc
		actx, cancel = context.WithTimeout(ctx, protocol.ControlEventsWait+controlAnswerTimeout)
		defer cancel()
	}
	err = cli.Call(actx, sm.Type, data, &out)
	if err != nil && actx.Err() != nil && ctx.Err() == nil {
		return nil, false, nil
	}
	return out, true, err
}

// errNotControl refuses what only the control computer does.
func (d *Daemon) errNotControl() error {
	if d.isControl() {
		// A cloud node, or another host that is not told of the fleet, takes itself for its own control computer. As a control center it would follow only itself, and whoever reads there would take that for a quiet fleet.
		if slices.ContainsFunc(d.clientsSnapshot(), func(c *wsClient) bool { return c.isAuthenticated() && c.viaLink() }) {
			return fmt.Errorf("%w: it is a host of another computer, which it cannot ask; run this on the control computer of that fleet", errNoControlCenter)
		}
		return fmt.Errorf("%w; set control_center.enabled to true in its config.yaml", errNoControlCenter)
	}
	_, h, _ := d.controlLink()
	return fmt.Errorf("%w: that is %s, which does not answer; `kaji control promote` gives the role to this computer", errNoControlCenter, h.Name)
}

// hostIDOf is what this daemon calls the host with serverID, "" for itself.
func (d *Daemon) hostIDOf(serverID string) string {
	if d.conn.links.IsLocal(serverID) {
		return ""
	}
	if h, ok := d.conn.links.Resolve(serverID); ok {
		return h.ID
	}
	return serverID
}

// controlPlacement asks the control computer for the state of all hosts, and returns it with this daemon's names for them and itself first.
func (d *Daemon) controlPlacement(ctx context.Context) (st protocol.PlacementStatus, err error) {
	cli, _, err := d.controlLink()
	if err == nil {
		err = cli.Call(ctx, protocol.MsgPlacementStatusReq, nil, &st)
	}
	if err != nil {
		return st, err
	}
	for i := range st.Hosts {
		st.Hosts[i].ID = d.hostIDOf(st.Hosts[i].ServerID)
	}
	slices.SortStableFunc(st.Hosts, func(a, b protocol.PlacementHost) int { return selfFirst(a.ID, b.ID) })
	return st, nil
}

// controlFleet is controlPlacement for the status page.
func (d *Daemon) controlFleet(ctx context.Context) (st protocol.FleetStatus, err error) {
	cli, _, err := d.controlLink()
	if err == nil {
		err = cli.Call(ctx, protocol.MsgFleetStatusReq, nil, &st)
	}
	if err != nil {
		return st, err
	}
	for i := range st.Nodes {
		st.Nodes[i].ID = d.hostIDOf(st.Nodes[i].ServerID)
	}
	slices.SortStableFunc(st.Nodes, func(a, b protocol.FleetNode) int { return selfFirst(a.ID, b.ID) })
	return st, nil
}

func selfFirst(a, b string) int {
	switch {
	case a == b || a != "" && b != "":
		return 0
	case a == "":
		return -1
	}
	return 1
}

// placeByControl has the control computer choose a host for job and start the work there. When it chooses this one, the work starts here. It returns errControlAway when the control computer was not asked, and then nothing was started.
func (d *Daemon) placeByControl(ctx context.Context, c *wsClient, req protocol.CreateWorkspaceRequest, job *placeJob) (resp protocol.CreateWorkspaceResponse, err error) {
	_, h, err := d.controlLink()
	if err != nil {
		return resp, errControlAway
	}
	ask := protocol.PlacementPlaceRequest{ServerID: d.cfgMgr.ServerID(), Workspace: req, Want: job.want, Hosts: d.knownHosts(), Pushed: job.pushed(), OpenRepos: req.OpenRepos, TierDecision: job.tier}
	ask.Workspace.IdempotencyKey = job.key
	if job.key == "" {
		ask.Workspace.IdempotencyKey = newPlacementKey()
	} else if err := d.store.SavePlacementReceipt(job.key, store.PlacementReceipt{HostID: h.ID, HostName: h.Name, ByControl: true, TaskLabels: job.labels, HostRules: job.want.HostRules}); err != nil {
		// Asked again, the same work has to go to the same computer.
		return resp, err
	}
	return d.askToPlace(ctx, c, h, ask, job)
}

// noteStarting notes in the receipt of key that the control computer chose a host for the work.
func (d *Daemon) noteStarting(key string) {
	r, ok, err := d.store.GetPlacementReceipt(key)
	if err == nil && ok && r.ByControl && !r.Starting {
		r.Starting = true
		err = d.store.SavePlacementReceipt(key, r)
	}
	if err != nil {
		d.logger().Error("note that work has a host", "key", key, "error", err)
	}
}

// knownHosts lists the serverIds of the hosts that this daemon can reach, by itself or through the control computer.
func (d *Daemon) knownHosts() (ids []string) {
	list, err := d.fleetHosts()
	if err != nil {
		return nil
	}
	for _, h := range list {
		if h.ServerID != "" && !h.Disabled && (h.URL != "" || d.viaControl(h, false) != nil) {
			ids = append(ids, h.ServerID)
		}
	}
	return ids
}

func (d *Daemon) askToPlace(ctx context.Context, c *wsClient, h protocol.ConnectedHost, ask protocol.PlacementPlaceRequest, job *placeJob) (resp protocol.CreateWorkspaceResponse, err error) {
	key := ask.Workspace.IdempotencyKey
	if job.key != "" {
		job.news.starting = func() { d.noteStarting(job.key) }
	}
	d.conn.placeNews.Store(key, job.news)
	defer d.conn.placeNews.Delete(key)
	var res protocol.PlacementPlaceResponse
	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	if err := d.callAcrossRelink(actx, h.ID, protocol.MsgPlacementPlaceReq, ask, &res); err != nil {
		if actx.Err() != nil && !d.stopping() {
			// Otherwise the work would start for nobody once a host has room.
			gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), giveUpTimeout)
			defer cancel()
			if err := d.conn.links.Call(gctx, h.ID, protocol.MsgPlacementGiveUpReq, protocol.PlacementGiveUpRequest{ServerID: ask.ServerID, IdempotencyKey: key}, nil); err != nil {
				d.logger().Warn("give up a wait for a host", "control", h.Name, "err", err)
			}
		}
		return resp, fmt.Errorf("%s was asked for a host: %w", h.Name, err)
	}
	if !res.Here {
		resp = res.CreateWorkspaceResponse
		if resp.Host != nil {
			resp.Host.ID = d.hostIDOf(resp.Host.ServerID)
		}
		return resp, nil
	}
	req := ask.Workspace
	req.IdempotencyKey, req.Reservation = job.key, res.Reservation
	resp, err = d.createWorkspaceHere(ctx, c, req)
	resp.PlacedBecause = res.PlacedBecause
	return resp, err
}

var (
	// errControlAway means that the control computer was not asked, so nothing was started.
	errControlAway = errors.New("the control computer does not answer")
	// errControlMoved is the answer to a daemon whose work was not started before the role moved to another computer.
	errControlMoved = errors.New(protocol.ControlMovedText)
	// errControlBack means that there is a control computer again for work that was placed without one.
	errControlBack = errors.New("the control computer answers again")
)

// controlMoved reports whether err is errControlMoved of another daemon.
func controlMoved(err error) bool {
	return err != nil && strings.Contains(err.Error(), protocol.ControlMovedText)
}

// notPlaced reports whether work that the control computer with the ID control was asked to place can be placed anew: that one says that it did not start it, or is gone for good without having told of a host for it. When it told of one, the work may be at work there, and starting it again could do it twice.
func (d *Daemon) notPlaced(ctx context.Context, err error, control, key string) bool {
	switch {
	case err == nil || ctx.Err() != nil || d.stopping():
		return false
	case controlMoved(err):
		return true
	case !errors.Is(err, hub.ErrHostNotConnected) && !errors.Is(err, client.ErrConnectionLost):
		return false
	}
	r, ok, rerr := d.store.GetPlacementReceipt(key)
	if rerr != nil || !ok || r.Starting {
		return false
	}
	d.logger().Warn("the control computer is gone, so work that it had not started is placed without it", "control", control, "key", key)
	return true
}

// controlAfter waits until this daemon knows of another control computer than before, and reports whether it does.
func (d *Daemon) controlAfter(ctx context.Context, before string) bool {
	if h, ok := d.conn.links.Resolve(before); ok {
		d.conn.fleet.Pull(h.ID)
	}
	for end := time.Now().Add(hostRelink); d.conn.fleet.Control() == before; {
		if time.Now().After(end) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(hostResend):
		}
	}
	return true
}

// giveUpTimeout bounds the word to the control computer that nobody waits for a host any more.
const giveUpTimeout = 5 * time.Second

// placeAsks are the requests of other daemons for a host that are under way, by placeAskKey. Several can have one key, as a request is sent again over a new link.
type placeAsks struct {
	mu   sync.Mutex
	next int
	ends map[string]map[int]context.CancelFunc
}

// placeAskKey is unique for the work of every daemon, as two may use the same idempotency key.
func placeAskKey(serverID, key string) string { return serverID + "\x00" + key }

// begin returns a context that ends with giveUp too, and what to call when the request has its answer.
func (a *placeAsks) begin(ctx context.Context, key string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	id := a.next
	if a.ends == nil {
		a.ends = map[string]map[int]context.CancelFunc{}
	}
	if a.ends[key] == nil {
		a.ends[key] = map[int]context.CancelFunc{}
	}
	a.ends[key][id] = cancel
	return ctx, func() {
		cancel()
		a.mu.Lock()
		defer a.mu.Unlock()
		if delete(a.ends[key], id); len(a.ends[key]) == 0 {
			delete(a.ends, key)
		}
	}
}

func (a *placeAsks) giveUp(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, cancel := range a.ends[key] {
		cancel()
	}
}

// placeFor chooses a host for the work of another daemon and starts it there, or tells that daemon to start it itself.
func (d *Daemon) placeFor(ctx context.Context, c *wsClient, ask protocol.PlacementPlaceRequest) (res protocol.PlacementPlaceResponse, err error) {
	req := ask.Workspace
	req.OpenRepos = ask.OpenRepos && c.permissions().mayStartWork()
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	switch {
	case err != nil:
		return res, err
	case ask.ServerID == "" || key == "" || ask.Want.RemoteURL == "":
		return res, errors.New("serverId, idempotencyKey and want.remoteUrl are required")
	}
	if err := ask.Want.HostRules.Validate(); err != nil {
		return res, err
	}
	receiptKey := placeAskKey(ask.ServerID, key)
	ctx, done := d.conn.asks.begin(ctx, receiptKey)
	defer done()
	place := func() (any, error, bool) {
		return d.placing.Do(receiptKey, func() (any, error) { return d.placeForKeyed(ctx, c, ask, req, receiptKey) })
	}
	v, err, _ := place()
	// The first request ends with its link, but this one, sent again over a new link, goes on.
	for errors.Is(err, context.Canceled) && ctx.Err() == nil && !d.stopping() {
		v, err, _ = place()
	}
	return v.(protocol.PlacementPlaceResponse), err
}

func (d *Daemon) placeForKeyed(ctx context.Context, c *wsClient, ask protocol.PlacementPlaceRequest, req protocol.CreateWorkspaceRequest, receiptKey string) (res protocol.PlacementPlaceResponse, err error) {
	reservation := ""
	r, ok, err := d.store.GetPlacementReceipt(receiptKey)
	if err != nil {
		return res, err
	}
	if !ok && !d.isControl() {
		// What was started before the role moved is still answered from its receipt.
		return res, errControlMoved
	}
	if !ok {
		tier := ask.TierDecision
		if tier != nil {
			d.tiers.RecordObserved(tier)
		}
		var saidTier protocol.TaskTier
		if ask.Want.Tier != "" && (tier == nil || !tier.Ambiguous) {
			saidTier = ask.Want.Tier
		}
		job := &placeJob{
			want:           ask.Want,
			movable:        true,
			prompt:         req.InitialPrompt,
			saidTier:       saidTier,
			askingServerID: ask.ServerID,
			tier:           tier,
			askedBy:        append(slices.Clone(ask.Hosts), ask.ServerID, d.cfgMgr.ServerID()),
			pushed:         func() bool { return ask.Pushed },
			key:            receiptKey,
			news:           d.placementNews(d.tellPlacement(c, true, req.IdempotencyKey)),
		}
		if s := req.InitialSession; s != nil {
			job.task = s.Labels[protocol.LabelTaskID]
		}
		job.work = d.hostEvents.place(req, ask.Want.Provider)
		defer func() { job.work.done(res.CreateWorkspaceResponse, err, ctx.Err() != nil) }()
		var h placement.Host
		if h, r, reservation, err = d.chooseHost(ctx, job); err != nil {
			return res, err
		}
		if h.ServerID == ask.ServerID {
			res.Host = &protocol.PlacedHost{ID: h.ID, ServerID: h.ServerID, Name: h.Name}
		}
	}
	if d.conn.links.IsLocal(ask.ServerID) || r.HostID != "" && d.serverIDOf(r.HostID) == ask.ServerID {
		res.Here, res.Reservation, res.PlacedBecause = true, reservation, r.Why
		return res, nil
	}
	if r.HostID != "" {
		res.CreateWorkspaceResponse, err = d.forwardWorkspace(ctx, req, r, reservation)
		return res, err
	}
	res.CreateWorkspaceResponse, err = d.createWorkspaceHere(ctx, c, placedElsewhere(req, r, reservation))
	res.PlacedBecause = r.Why
	res.Host = &protocol.PlacedHost{ServerID: d.cfgMgr.ServerID(), Name: r.HostName}
	return res, err
}

func (d *Daemon) serverIDOf(hostID string) string {
	h, _ := d.conn.links.Resolve(hostID)
	return h.ServerID
}
