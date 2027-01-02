//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	// placementWait is how long new work waits for a host with room.
	placementWait = 30 * time.Second
	// placementBusyWait takes its place while a host that can do the work is only full: its CPU, its memory or its sessions, which passes by itself.
	placementBusyWait = 5 * time.Minute
	// placementCloudWait takes its place while a cloud node is on its way, which takes minutes to start.
	placementCloudWait = 30 * time.Minute
	// placementWakeWait takes its place while a paused host wakes up.
	placementWakeWait = wakeTimeout + wakeOnline
)

const (
	// placementRetry is how often it looks again meanwhile.
	placementRetry = 2 * time.Second
	// placementAskAgain is how often waiting work asks Jev again while the same hosts could take it. Each question costs money.
	placementAskAgain = 30 * time.Second
	// placementNewsAfter is how often the caller hears of the load of the hosts while nothing else about them changes.
	placementNewsAfter = time.Minute
	// reserveTimeout bounds a host's answer to a reservation, which may fetch the base branch.
	reserveTimeout = 45 * time.Second
	// forwardTimeout bounds the creation on another host, whose worktree may be a large checkout.
	forwardTimeout = 10 * time.Minute
	// askTimeout bounds the answer of the control computer, which may let the work wait, clone the project and create the worktree. It ends the wait itself long before.
	askTimeout = time.Hour
)

// startPlacement begins to follow the load of this host and of the connected ones.
func (d *Daemon) startPlacement() {
	ctx, cancel := context.WithCancel(context.Background())
	d.conn.placer, d.conn.stopPlacer = placement.NewPlacer(placementSource{d}), cancel
	go d.conn.placer.Run(ctx)
	go d.watchControl(ctx)
	go d.balanceHosts(ctx)
	go d.finishRelocations()
}

type placementSource struct{ d *Daemon }

func (s placementSource) Hosts() []placement.Host {
	self := s.d.cfgMgr.ServerID()
	out := []placement.Host{{ServerID: self, Name: s.d.ownName(), Online: true}}
	if !s.d.isControl() {
		// The control computer looks after the others.
		return out
	}
	hosts, err := s.d.listHosts()
	if err != nil {
		return out
	}
	overflow := s.d.cloudPool().OverflowOnly
	seen, online := map[string]bool{self: true}, map[string]bool{}
	for _, h := range hosts {
		online[h.ServerID] = online[h.ServerID] || !h.Disabled && h.Status == "online"
	}
	for _, h := range hosts {
		// The same daemon may be saved under several addresses; the one that is connected counts.
		if !s.d.cloud.Placeable(h.ID) || !s.d.nodeCreds.TakesWork(h) || h.Disabled || h.ServerID != "" && (seen[h.ServerID] || online[h.ServerID] && h.Status != "online") {
			continue
		}
		seen[h.ServerID] = true
		node := s.d.cloud.OwnsHost(h.ID)
		out = append(out, placement.Host{ID: h.ID, ServerID: h.ServerID, Name: cmp.Or(h.Name, h.ID), Online: h.Status == hub.LinkOnline, Busy: h.Status == hub.LinkBusy || s.d.conn.links.Reconnecting(h.ID), Overflow: overflow && node, Cloud: node})
	}
	return out
}

func (s placementSource) Load(ctx context.Context, id string) (load protocol.HostLoad, err error) {
	if id == "" {
		return s.d.hostLoad(ctx), nil
	}
	return load, s.d.conn.links.Call(ctx, id, protocol.MsgHostLoadReq, nil, &load)
}

func (d *Daemon) hostLoad(ctx context.Context) protocol.HostLoad {
	// Placement sizing is a daemon-only hot path. It reads machine/session
	// counters and cached provider readiness; it must never start or wait for an
	// agent session or ask a model to decide capacity.
	load := d.gauge.Load(d.loadReading(ctx), d.cfgMgr.Config().Placement)
	load.SandboxJobs = d.sandbox.Active()
	return load
}

func (d *Daemon) loadReading(ctx context.Context) placement.Reading {
	var m protocol.MachineStatus
	if d.opts.MachineLoad != nil {
		m = d.opts.MachineLoad()
	} else {
		m = d.resources.Load(ctx)
	}
	r := placement.Reading{Cores: m.Cores, CPUPercent: m.CPUBusyPercent, CPUStolen: m.CPUStolenPercent, Load1: m.Load1, Draining: d.restartHeld()}
	// The load average only stands in for an unknown CPU reading: it stays high for minutes after a burst, and on Linux it counts processes that wait for a disk, so it would close an idle host.
	if r.CPUPercent == nil && m.Load1 != nil && m.Cores > 0 {
		perCore := 100 * *m.Load1 / float64(m.Cores)
		r.CPUPercent = &perCore
		r.CPUFromLoad = true
	}
	if m.MemoryTotal != nil && m.MemoryAvailable != nil && *m.MemoryTotal > 0 {
		used := 100 * (1 - float64(*m.MemoryAvailable)/float64(*m.MemoryTotal))
		r.MemoryTotal, r.MemoryPercent = *m.MemoryTotal, &used
	}
	if disk, ok := m.LowestDiskFree(); ok {
		r.DiskFree = &disk.Free
	}
	for _, a := range d.sessions.List("", false) {
		if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			r.Running++
			if a.TurnStartedAt == nil || time.Since(*a.TurnStartedAt) < placement.SettleTime {
				r.Starting++
			}
		}
		r.Queued += len(a.QueuedMessages)
	}
	if d.schedules != nil {
		r.Queued += len(d.schedules.Runtime().Waiting)
	}
	if d.agentWorkers != nil {
		r.Workers = d.agentWorkers.Count()
	}
	_, err := exec.LookPath("git")
	r.NoGit, r.NoAgents = err != nil, !d.anyAgentReady(ctx)
	return r
}

// anyAgentReady reports whether a session could start with some provider. One that is still being looked at counts, so that a daemon that just started does not turn work away.
func (d *Daemon) anyAgentReady(ctx context.Context) bool {
	return slices.ContainsFunc(d.providers().Snapshots(ctx), func(p protocol.ProviderSnapshotEntry) bool {
		return p.Enabled && (p.Status == protocol.ProviderStatusReady || p.Status == protocol.ProviderStatusLoading)
	})
}

// placementFromClient reads the placement config out of a daemon config that a client sent. A client that predates it, or its labels, taints, role and session estimates, leaves those out, which must not change them, while a cap the client leaves out is at its default.
func placementFromClient(data json.RawMessage, current protocol.PlacementConfig) (protocol.PlacementConfig, error) {
	var sent struct {
		Placement json.RawMessage `json:"placement"`
	}
	if err := json.Unmarshal(data, &sent); err != nil || len(sent.Placement) == 0 {
		return current, err
	}
	// The current config shares its memory with everyone who reads it, so nothing is decoded into it.
	next := protocol.PlacementConfig{Labels: maps.Clone(current.Labels), Taints: slices.Clone(current.Taints), Role: current.Role, Standby: current.Standby, KeepSessions: current.KeepSessions, BuildsElsewhere: current.BuildsElsewhere, SessionCores: current.SessionCores, SessionMemoryGB: current.SessionMemoryGB, SessionDiskGB: current.SessionDiskGB}
	var lists struct {
		Labels json.RawMessage `json:"labels"`
		Taints json.RawMessage `json:"taints"`
	}
	if err := json.Unmarshal(sent.Placement, &lists); err != nil {
		return current, err
	}
	if lists.Labels != nil {
		next.Labels = nil
	}
	if lists.Taints != nil {
		next.Taints = nil
	}
	return next, json.Unmarshal(sent.Placement, &next)
}

// handlePlacementRPC serves host.load.* and placement.*.
func (d *Daemon) handlePlacementRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgHostLoadReq:
		d.sendSessionReply(client, protocol.MsgHostLoadResp, sm.RequestID, d.hostLoad(ctx), nil)
	case protocol.MsgPlacementStatusReq:
		status := d.placementStatus
		if client.viaLink() {
			status = d.ownPlacementStatus
		}
		d.sendSessionReply(client, protocol.MsgPlacementStatusResp, sm.RequestID, status(ctx), nil)
	case protocol.MsgFleetStatusReq:
		if client.viaLink() && !d.isControl() {
			d.sendSessionReply(client, protocol.MsgFleetStatusResp, sm.RequestID, d.collectFleetStatus(), nil)
			return true
		}
		res, err := d.fleetStatus(ctx)
		d.sendSessionReply(client, protocol.MsgFleetStatusResp, sm.RequestID, res, err)
	case protocol.MsgPlacementSetReq:
		var req protocol.PlacementChange
		var res protocol.PlacementConfig
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res, err = d.changePlacement(req)
		}
		d.sendSessionReply(client, protocol.MsgPlacementSetResp, sm.RequestID, res, err)
	case protocol.MsgPlacementPlaceReq:
		var req protocol.PlacementPlaceRequest
		var res protocol.PlacementPlaceResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res, err = d.placeFor(ctx, client, req)
		}
		d.sendSessionReply(client, protocol.MsgPlacementPlaceResp, sm.RequestID, res, err)
	case protocol.MsgPlacementGiveUpReq:
		var req protocol.PlacementGiveUpRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			d.conn.asks.giveUp(placeAskKey(req.ServerID, req.IdempotencyKey))
		}
		d.sendSessionReply(client, protocol.MsgPlacementGiveUpResp, sm.RequestID, struct{}{}, err)
	case protocol.MsgPlacementRelieveReq:
		var req protocol.PlacementRelieveRequest
		var res protocol.PlacementRelieveResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			res, err = d.relieve(ctx, req.Hosts)
		}
		d.sendSessionReply(client, protocol.MsgPlacementRelieveResp, sm.RequestID, res, err)
	case protocol.MsgHostReserveReq:
		var req protocol.HostReserveRequest
		var res protocol.HostReserveResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil && req.RemoteURL == "" {
			err = errors.New("remoteUrl is required")
		}
		if err == nil {
			err = req.HostRules.Validate()
		}
		if err == nil {
			res, err = d.reserve(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgHostReserveResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}

// reserve keeps room for a workspace on this host, unless the host cannot do the work or has reached a cap. Without a RemoteURL the project is known to be here.
func (d *Daemon) reserve(ctx context.Context, req protocol.HostReserveRequest) (res protocol.HostReserveResponse, err error) {
	refuse := func(reason string) (protocol.HostReserveResponse, error) {
		return protocol.HostReserveResponse{Reason: reason, Load: d.hostLoad(ctx)}, nil
	}
	// A host that may not take the work, or is full, answers before it looks at repositories. The asking daemon knows the labels and taints from its last reading only.
	load := d.hostLoad(ctx)
	if reason, _ := req.HostRules.Mismatch(load.Caps.Labels, load.Caps.Taints); reason != "" {
		return protocol.HostReserveResponse{Reason: reason, Load: load}, nil
	}
	if !load.Accepting {
		return protocol.HostReserveResponse{Reason: load.Reason, Load: load}, nil
	}
	if req.Provider != "" {
		p, ok := d.providers().Get(req.Provider)
		if !ok {
			return refuse(protocol.PlacementNoProvider)
		}
		if snap := p.Snapshot(ctx); !snap.Enabled || snap.Status != protocol.ProviderStatusReady {
			return refuse(protocol.PlacementNoProvider)
		}
	}
	for _, tool := range req.RequiredTools {
		if _, err := exec.LookPath(tool); err != nil {
			return refuse(protocol.PlacementNoTools)
		}
	}
	if req.RequireKubeconfig {
		config := os.Getenv("KUBECONFIG")
		if config == "" {
			home, homeErr := os.UserHomeDir()
			if homeErr == nil {
				config = filepath.Join(home, ".kube", "config")
			}
		}
		found := false
		for _, path := range strings.Split(config, string(os.PathListSeparator)) {
			if path != "" {
				if _, statErr := os.Stat(path); statErr == nil {
					found = true
					break
				}
			}
		}
		if !found {
			return refuse(protocol.PlacementNoKubeconfig)
		}
	}
	if req.RemoteURL != "" {
		proj, err := d.findMoveProject(ctx, req.RemoteURL)
		if err != nil {
			return res, err
		}
		if proj == nil {
			return refuse(protocol.PlacementNoProject)
		}
		if req.ChangeRequest <= 0 && !d.startsFrom(ctx, proj.Path, req.BaseBranch, req.BaseCommit) {
			return refuse(protocol.PlacementOtherBase)
		}
		res.ProjectID = proj.ID
	}
	res.ID, res.Load = d.gauge.Reserve(d.loadReading(ctx), d.cfgMgr.Config().Placement)
	res.Reason = res.Load.Reason
	if res.ID != "" {
		res.Reason = ""
	}
	return res, nil
}

// startsFrom reports whether a new worktree on base has commit here. The start may be newer, as the branch can move on origin while work waits for a host, but only by commits that origin has: those of this host alone are not part of the work.
func (d *Daemon) startsFrom(ctx context.Context, repo, base, commit string) bool {
	if commit == "" {
		return false
	}
	start := d.git.WorktreeStartCommit(ctx, repo, base)
	return start == commit || start != "" && d.git.IsAncestor(ctx, repo, commit, start) && d.git.IsPushed(ctx, repo, start)
}

// createWorkspaceHere creates a workspace on this host and uses up its reservation.
func (d *Daemon) createWorkspaceHere(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	if req.Reservation != "" {
		// A large checkout takes longer than a reservation that nobody uses.
		d.gauge.Hold(req.Reservation, forwardTimeout)
		defer d.gauge.Release(req.Reservation)
	}
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		return d.createWorkspaceKeyed(ctx, client, req)
	}
	return d.createWorkspace(ctx, req)
}

// createWorkspaceTask is createWorkspaceHere with a record of the task that req is labeled with, also when no session comes of it.
func (d *Daemon) createWorkspaceTask(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	id := d.tasks.dispatch(req)
	resp, err := d.createWorkspaceHere(ctx, client, req)
	d.tasks.settle(id, resp, err)
	return resp, err
}

// placeWorkspace creates a workspace on the least loaded host that can do the work. The control computer chooses among the hosts, and any other daemon asks it. The response, the log and placement.get_status say why it was that one.
func (d *Daemon) placeWorkspace(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	rules := req.Placement.HostRules
	if err := errors.Join(rules.Validate(), req.Placement.Tier.Validate()); err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	if req.InitialSession != nil {
		req.IdempotencyKey = cmp.Or(key, newPlacementKey())
		return d.placements.place(ctx, client, store.QueuedPlacement{Key: req.IdempotencyKey, Request: req, CreatedBy: req.CreatedBy, OpenRepos: req.OpenRepos})
	}
	// A workspace without a session is of no use to anyone once its client is gone, so the request is the queue.
	tell := d.tellPlacement(client, req.Subscribe, key)
	if key == "" {
		return d.placeKeyed(ctx, client, tell, req, "")
	}
	// Two requests with one key must not choose two hosts.
	type placed struct {
		resp  protocol.CreateWorkspaceResponse
		rules protocol.HostRules
	}
	place := func() (any, error, bool) {
		return d.placing.Do(key, func() (any, error) {
			resp, err := d.placeKeyed(ctx, client, tell, req, key)
			return placed{resp, rules}, err
		})
	}
	v, err, _ := place()
	// The first request ends with its connection, but this one, sent again over a new connection, goes on.
	for errors.Is(err, context.Canceled) && ctx.Err() == nil && !d.stopping() {
		v, err, _ = place()
	}
	p := v.(placed)
	if !sameRules(p.rules, rules) {
		return protocol.CreateWorkspaceResponse{}, creationKeyConflictError{protocol.CreationKindWorkspace}
	}
	return p.resp, err
}

func sameRules(a, b protocol.HostRules) bool {
	return maps.Equal(a.NodeSelector, b.NodeSelector) && slices.Equal(a.Tolerations, b.Tolerations) && slices.Equal(a.AvoidHosts, b.AvoidHosts)
}

// placeKeyed finds the host and creates the workspace there. tell gets the news for whoever waits. While the daemon stops, the record of the task is left as it is: the next daemon goes on with it or says that it was lost.
func (d *Daemon) placeKeyed(ctx context.Context, client *wsClient, tell func(protocol.PlacementUpdate), req protocol.CreateWorkspaceRequest, key string) (resp protocol.CreateWorkspaceResponse, err error) {
	want := protocol.HostReserveRequest{Provider: req.Placement.Provider, RequiredTools: req.Placement.RequiredTools, RequireKubeconfig: req.Placement.RequireKubeconfig, HostRules: req.Placement.HostRules}
	if req.InitialSession != nil {
		want.Provider = cmp.Or(want.Provider, req.InitialSession.Provider)
		if len(want.RequiredTools) == 0 {
			want.RequiredTools = req.InitialSession.RequiredTools
		}
		want.RequireKubeconfig = want.RequireKubeconfig || req.InitialSession.RequireKubeconfig
	}
	saidTier := req.Placement.Tier
	req.Placement, req.Reservation = nil, ""
	var task string
	var labels map[string]string
	lost := false
	defer func() {
		if err == nil || !d.stopping() {
			d.tasks.settle(task, resp, err)
		}
	}()
	if key != "" {
		r, ok, err := d.store.GetPlacementReceipt(key)
		if err != nil {
			return resp, err
		}
		// Before the task is looked at: the refusal is about this request, not about the work that has the key.
		if ok && !sameRules(r.HostRules, want.HostRules) {
			return resp, creationKeyConflictError{protocol.CreationKindWorkspace}
		}
		if ok {
			// The same labels as the first time, as a creation under a key has to stay the same.
			labels = r.TaskLabels
			labelTask(&req, labels)
			task = d.tasks.dispatch(req)
		}
		if ok && r.HostID == "" {
			resp, err := d.createWorkspaceHere(ctx, client, req)
			resp.PlacedBecause = r.Why
			return resp, err
		}
		if ok && r.ByControl {
			want.Tier = saidTier
			job := &placeJob{want: want, key: key, news: d.placementNews(tell)}
			ask := protocol.PlacementPlaceRequest{ServerID: d.cfgMgr.ServerID(), Workspace: req, Hosts: d.knownHosts(), OpenRepos: req.OpenRepos}
			d.describeMove(ctx, &req, &want)
			ask.Want, ask.Pushed = want, d.isPushed(ctx, req, want)
			resp, err := d.askToPlace(ctx, client, protocol.ConnectedHost{ID: r.HostID, Name: r.HostName}, ask, job)
			if !d.notPlaced(ctx, err, r.HostID, key) {
				return resp, err
			}
			// It goes on below like work that is new.
			ok, want.Tier, lost = false, "", true
		}
		if ok {
			d.describeHead(ctx, &req)
			return d.forwardWorkspace(ctx, req, r, "")
		}
	}
	if s := req.InitialSession; s != nil && s.Labels[protocol.LabelTaskID] == "" {
		labels = d.tasks.taskLabels(req)
		labelTask(&req, labels)
	}
	if task == "" {
		task = d.tasks.dispatch(req)
	}
	movable := d.describeMove(ctx, &req, &want)
	projectTier := d.projectTierFor(req, saidTier)
	if movable {
		want.Tier = cmp.Or(saidTier, projectTier)
	}
	if movable && req.InitialSession != nil && len(want.NodeSelector)+len(want.Tolerations)+len(want.RequiredTools) == 0 && !want.RequireKubeconfig {
		labels = maps.Clone(labels)
		if labels == nil {
			labels = map[string]string{}
		}
		labels[protocol.LabelPlaced] = "true"
		labelTask(&req, labels)
	}
	job := &placeJob{
		movable:        movable,
		prompt:         req.InitialPrompt,
		saidTier:       saidTier,
		projectTier:    projectTier,
		askingServerID: d.cfgMgr.ServerID(),
		key:            key,
		task:           task,
		fleeting:       req.InitialSession != nil && len(req.InitialSession.Env) > 0,
		labels:         labels,
		news:           d.placementNews(tell),
		lost:           lost,
	}
	job.want, job.pushed = want, func() bool { return d.isPushed(ctx, req, want) }
	for {
		away := ""
		if job.movable && !d.isControl() {
			control := d.conn.fleet.Control()
			resp, err := d.placeByControl(ctx, client, req, job)
			if !errors.Is(err, errControlAway) {
				if !d.notPlaced(ctx, err, control, key) {
					return resp, err
				}
				job.lost = true
				// One that is gone may have been replaced while this daemon waited for its link.
				if d.conn.fleet.Control() != control || controlMoved(err) && d.controlAfter(ctx, control) {
					continue
				}
			}
			_, h, _ := d.controlLink()
			away = ", as " + h.Name + ", which places new work, does not answer"
		}
		// While the work waits here, another computer may take the role, or the one that has it may come back.
		if resp, err = d.placeAmongOwn(ctx, client, req, job, away); !errors.Is(err, errControlBack) {
			return resp, err
		}
	}
}

// placeAmongOwn creates the workspace on a host that this daemon chooses itself: the control computer among all, and another one only here. away says why another one does so. It returns errControlBack for work that the control computer can place by now.
func (d *Daemon) placeAmongOwn(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest, job *placeJob, away string) (resp protocol.CreateWorkspaceResponse, err error) {
	job.work = d.hostEvents.place(req, job.want.Provider)
	defer func() {
		job.work.done(resp, err, ctx.Err() != nil || d.stopping() || errors.Is(err, errControlBack))
	}()
	_, receipt, reservation, err := d.chooseHost(ctx, job)
	if err != nil {
		return resp, err
	}
	if receipt.HostID != "" {
		return d.forwardWorkspace(ctx, req, receipt, reservation)
	}
	req.Reservation = reservation
	resp, err = d.createWorkspaceHere(ctx, client, req)
	resp.PlacedBecause = receipt.Why + away
	return resp, err
}

// projectTierFor reads cloud.tier from kaji.yaml when the request did not pass an explicit tier.
func (d *Daemon) projectTierFor(req protocol.CreateWorkspaceRequest, said protocol.TaskTier) protocol.TaskTier {
	if said != "" {
		return ""
	}
	cfg, err := worktree.LoadCloud(d.workspaceRequestDir(req))
	if err == nil {
		err = cfg.Tier.Validate()
	}
	if err != nil {
		// The work can go on without it.
		d.logger().Warn("cloud.tier of the project is not used", "err", err)
		return ""
	}
	return cfg.Tier
}

// taskTier classifies how large a machine the work of req needs.
func (d *Daemon) taskTier(ctx context.Context, req protocol.CreateWorkspaceRequest) placement.TierClassification {
	var said protocol.TaskTier
	if req.Placement != nil {
		said = req.Placement.Tier
	}
	return d.taskTierFor(ctx, req, said)
}

func (d *Daemon) taskTierFor(ctx context.Context, req protocol.CreateWorkspaceRequest, said protocol.TaskTier) placement.TierClassification {
	project := d.projectTierFor(req, said)
	tc := d.tiers.Classify(ctx, said, project, req.InitialPrompt)
	d.logger().Info("tier of new work",
		"tier", string(tc.Tier),
		"rule_tier", string(tc.RuleTier),
		"source", tc.Source,
		"ambiguous", tc.Ambiguous,
		"cached", tc.Cached,
		"confidence", tc.Confidence,
		"latency_ms", tc.Latency.Milliseconds(),
		"fallback", tc.Fallback,
		"because", tc.PlainReason(),
	)
	return tc
}

// decidePlacement asks TypeSafe Jev (jev-latest) to evaluate task constraints,
// live host CPU/memory/free slots, and compute tier for --on auto placement,
// falling back to deterministic rules with an explicit logged reason on failure.
func (d *Daemon) decidePlacement(ctx context.Context, job *placeJob, candidates []placement.Candidate) placement.PlacementDecisionResult {
	res := d.tiers.DecidePlacement(ctx, placement.PlacementDecisionInput{
		Prompt:            job.prompt,
		SaidTier:          job.saidTier,
		ProjectTier:       job.projectTier,
		Provider:          job.want.Provider,
		RequiredTools:     job.want.RequiredTools,
		RequireKubeconfig: job.want.RequireKubeconfig,
		ControlServerID:   d.cfgMgr.ServerID(),
		AskingServerID:    job.askingServerID,
		Candidates:        candidates,
		Known:             job.constraint,
		KnownConfidence:   job.constraintConfidence,
	})
	if res.ConstraintAccepted {
		job.constraint, job.constraintConfidence = res.Constraint, res.ConstraintConfidence
	}
	d.logger().Info("placement decision",
		"source", res.Source,
		"model", res.Model,
		"chosen_host", res.ChosenHost,
		"host_confidence", res.HostConfidence,
		"constraint", string(res.Constraint),
		"constraint_confidence", res.ConstraintConfidence,
		"tier", string(res.Tier),
		"tier_source", res.TierSource,
		"tier_confidence", res.TierConfidence,
		"candidates", len(candidates),
		"excluded", len(res.Excluded),
		"latency_ms", res.Latency.Milliseconds(),
		"fallback", res.Fallback,
		"fallback_detail", res.FallbackDetail,
		"reason", res.PlainReason(),
	)
	if res.Source != "jev" {
		d.logger().Warn("placement fell back to rules",
			"fallback", res.Fallback,
			"detail", res.FallbackDetail,
			"model", res.Model,
			"tier", string(res.Tier),
			"latency_ms", res.Latency.Milliseconds(),
			"reason", res.PlainReason(),
		)
	}
	return res
}

// placeJob is work that looks for a host.
type placeJob struct {
	want protocol.HostReserveRequest
	// movable is work that another host can do too.
	movable bool
	// prompt, saidTier, projectTier, and askingServerID feed TypeSafe Jev placement.
	prompt         string
	saidTier       protocol.TaskTier
	projectTier    protocol.TaskTier
	askingServerID string
	// constraint is what Jev found that the task needs of a computer. It holds for as long as the work looks for a host.
	constraint           protocol.TaskConstraint
	constraintConfidence float64
	// tier carries the tier classification telemetry (no prompt or credential).
	tier *protocol.PlacementTierTelemetry
	// jev carries the TypeSafe Jev placement decision or rules fallback telemetry.
	jev *protocol.PlacementJevTelemetry
	// askedBy is set for work that another daemon asked for, whose project may not be here: the serverIds of the hosts that daemon can reach.
	askedBy []string
	// pushed reports whether the base commit is on the remote.
	pushed func() bool
	// key is where the receipt goes, "" for none.
	key string
	// task is its ID in the task ledger, "" for work without a session.
	task string
	// fleeting says that the work is lost with this daemon, because its environment is never written to disk.
	fleeting bool
	// lost says that the work has waited at a control computer which is gone or handed it back.
	lost   bool
	labels map[string]string
	news   *placementNews
	work   *placementWork
}

// tellPlacement returns a function that tells the client what work waits for, if that wants to know.
func (d *Daemon) tellPlacement(client *wsClient, subscribed bool, key string) func(protocol.PlacementUpdate) {
	return func(up protocol.PlacementUpdate) {
		if client != nil && subscribed {
			up.IdempotencyKey = key
			d.sendClientEvent(client, protocol.MsgPlacementUpdate, up)
		}
	}
}

// placementNews logs what becomes of work that is placed and passes it to tell.
type placementNews struct {
	log  *slog.Logger
	tell func(protocol.PlacementUpdate)
	said string
	// starting is called before it passes on that a host was found, and may be nil.
	starting func()
}

func (d *Daemon) placementNews(tell func(protocol.PlacementUpdate)) *placementNews {
	return &placementNews{log: d.logger(), tell: tell}
}

// say is news about what the work waits for.
func (n *placementNews) say(format string, args ...any) {
	n.pass(protocol.PlacementUpdate{Message: fmt.Sprintf(format, args...)})
}

func (n *placementNews) pass(up protocol.PlacementUpdate) {
	if up.Message == n.said {
		return
	}
	n.said = up.Message
	if up.Starting && n.starting != nil {
		n.starting()
	}
	n.log.Info("placing new work", "status", up.Message)
	n.tell(up)
}

// chooseHost reserves room on the host chosen for job (by TypeSafe Jev on --on auto,
// falling back to deterministic rules when Jev is unavailable or low-confidence), and
// waits for one if it has to. An empty receipt.HostID is this host.
func (d *Daemon) chooseHost(ctx context.Context, job *placeJob) (host placement.Host, receipt store.PlacementReceipt, reservation string, err error) {
	want, movable, say, work := job.want, job.movable, job.news.say, job.work
	fail := func(err error) (placement.Host, store.PlacementReceipt, string, error) {
		return host, receipt, "", err
	}
	refused := map[string]string{}
	// noClone holds why a host could not clone the project.
	noClone := map[string]error{}
	// constraintExcluded holds per-host reasons for candidates excluded by a Jev locality constraint.
	constraintExcluded := map[string]string{}
	// waited is the state of the hosts that the caller was last told of.
	waited, waitedAt := "", time.Time{}
	start := time.Now()
	asking := start
	asked, queued := false, false
	// cloned is the host that cloned the project for this work. While it only has no room for the moment, no other host makes a clone too.
	cloned := ""
	hasClone := false
	var skipped []string
	waitKey := cmp.Or(job.key, uuid.NewString())
	// nodes are the cloud nodes seen so far, nil before the first look.
	var nodes map[string]bool
	var lastDec placement.PlacementDecisionResult
	var decidedAt time.Time
	lastHosts := ""
	claim := d.conn.placer.NewClaim()
	defer claim.Release()
	// may leaves out the hosts that the loop below does not ask either.
	may := func(h placement.Host) bool {
		if h.ID != "" && !movable || lasting(refused[h.ID]) {
			return false
		}
		return job.askedBy == nil || h.Cloud || slices.Contains(job.askedBy, h.ServerID)
	}
	for {
		if job.askedBy != nil && !d.isControl() {
			// This daemon follows only itself by now.
			return fail(errControlMoved)
		}
		for _, id := range skipped {
			delete(refused, id)
		}
		skipped = nil
		// What passes is asked again, so that the reason given is not one from the start of a long wait.
		maps.DeleteFunc(refused, func(_, r string) bool { return !lasting(r) })
		rawOrder := claim.Order(ctx, want.HostRules, want.Tier, may)
		order := rawOrder
		allowsCloud := true
		// fresh says that the decision was made from the loads of this look.
		fresh := false
		var fit int
		if movable {
			eligible := make([]placement.Candidate, 0, len(rawOrder))
			for _, c := range rawOrder {
				if r := refused[c.ID]; lasting(r) && r != protocol.PlacementConstraint {
					continue
				}
				if job.askedBy != nil && !slices.Contains(job.askedBy, c.ServerID) && !d.cloud.OwnsHost(c.ID) {
					refused[c.ID] = protocol.PlacementNotKnown
					continue
				}
				eligible = append(eligible, c)
			}
			if hosts := placementHostsKey(eligible); decidedAt.IsZero() || hosts != lastHosts || time.Since(decidedAt) >= placementAskAgain {
				maps.DeleteFunc(refused, func(_, r string) bool { return r == protocol.PlacementConstraint })
				constraintExcluded = map[string]string{}
				lastDec = d.decidePlacement(ctx, job, eligible)
				decidedAt, lastHosts, fresh = time.Now(), hosts, true
				if lastDec.Tier != "" {
					if job.tier == nil || lastDec.TierClass.Source == "jev" || job.tier.Source != "jev" {
						want.Tier = lastDec.Tier
						job.tier = lastDec.TierClass.Telemetry()
					}
				}
				job.jev = lastDec.Telemetry()
				for id, reason := range lastDec.Excluded {
					constraintExcluded[id] = reason
					refused[id] = protocol.PlacementConstraint
				}
			}
			allowsCloud = lastDec.AllowsCloudGrow()
			order = decidedOrder(lastDec, eligible)
			if !allowsCloud {
				fit = len(order)
			} else if lastDec.Source == "jev" {
				for _, c := range order {
					if placement.FitOf(want.Tier, &c.Load) == placement.FitTooSmall {
						break
					}
					fit++
				}
			} else {
				fit = placement.OrderFor(want.Tier, order)
			}
		} else {
			fit = placement.OrderFor(want.Tier, order)
		}
		// crowded is the host that was the first choice until it turned out busier than others of its kind.
		var crowded *string
		if movable && len(order) > 0 {
			first := order[0].ID
			var instead bool
			if order, instead = claim.Settle(order, want.Tier, fresh); instead {
				crowded = &first
			}
		}
		coming, noNode := false, ""
		for i, c := range order {
			h := c.Host
			if i == fit && movable && allowsCloud && time.Since(asking) <= placementCloudWait {
				// The hosts from here on are too small for the work. They take it only when no larger node can be had.
				if coming, noNode = d.growCloud(waitKey, want, d.conn.placer.StatusFor(want.HostRules), refused, true); coming {
					break
				}
			}
			if h.ID != "" && !movable || lasting(refused[h.ID]) {
				continue
			}
			// A worker may ask the control computer to place work, but the
			// control computer can create and reach a pool node itself. Keep
			// ordinary hosts within the asking daemon's reach while allowing
			// those cloud nodes to satisfy the queued work.
			if job.askedBy != nil && !slices.Contains(job.askedBy, h.ServerID) && !d.cloud.OwnsHost(h.ID) {
				refused[h.ID] = protocol.PlacementNotKnown
				continue
			}
			claim.Move(h.ID)
			// ready runs a step that readies a cloud node, and does nothing for another host. Its time does not count as waiting.
			ready := func(step func(ctx context.Context, host, repo string, say func(string)) error) bool {
				began := time.Now()
				if err := step(ctx, h.ID, want.RemoteURL, func(text string) { say("%s: %s", h.Name, text) }); err != nil {
					refused[h.ID], noClone[h.ID] = protocol.PlacementNoRepoAccess, err
					d.logger().Warn("cloud node could not be prepared for new work", "host", h.Name, "err", err)
					return false
				}
				start = start.Add(time.Since(began))
				return true
			}
			if !ready(d.cloud.Prepare) {
				if ctx.Err() != nil {
					return fail(ctx.Err())
				}
				continue
			}
			// Nobody is signed in to a subscription there.
			want := want
			if h.Overflow {
				want.Provider = protocol.OverflowProvider(want.Provider)
			}
			res, err := d.reserveOn(ctx, h, want, job.askedBy != nil)
			if err != nil {
				refused[h.ID] = protocol.PlacementNoAnswer
				d.logger().Warn("host did not answer a reservation", "host", h.Name, "err", err)
				continue
			}
			if res.ID == "" {
				d.conn.placer.Note(h.ID, res.Load)
			}
			if res.Reason == protocol.PlacementNoProject && !job.pushed() {
				// A clone would lack the commit too.
				res.Reason = protocol.PlacementOtherBase
			}
			if res.Reason == protocol.PlacementNoProject && hasClone && h.ID != cloned {
				refused[h.ID] = protocol.PlacementNoProject
				skipped = append(skipped, h.ID)
				continue
			}
			// Without access a node can neither clone the project nor look for its newest commit.
			again := res.Reason == protocol.PlacementOtherBase && d.cloud.ReadsAfterOpening(h.ID, want.RemoteURL) && job.pushed()
			if (again || res.Reason == protocol.PlacementNoProject) && !ready(d.cloud.OpenProject) {
				if ctx.Err() != nil {
					return fail(ctx.Err())
				}
				continue
			}
			if res.Reason == protocol.PlacementNoProject {
				began := time.Now()
				say("%s is cloning the project", h.Name)
				if _, err := d.importProjectOn(ctx, h.ID, want.RemoteURL); err != nil {
					if ctx.Err() != nil {
						return fail(ctx.Err())
					}
					refused[h.ID], noClone[h.ID] = protocol.PlacementNoRepoAccess, err
					d.logger().Warn("host could not clone the project for new work", "host", h.Name, "err", err)
					continue
				}
				cloned, hasClone = h.ID, true
				// The wait is for hosts without room, so the time a clone took does not count.
				start = start.Add(time.Since(began))
				again = true
			}
			if again {
				if res, err = d.reserveOn(ctx, h, want, job.askedBy != nil); err != nil {
					refused[h.ID] = protocol.PlacementNoAnswer
					d.logger().Warn("host did not answer a reservation", "host", h.Name, "err", err)
					continue
				}
			}
			if res.ID == "" {
				d.conn.placer.Note(h.ID, res.Load)
				refused[h.ID] = res.Reason
				continue
			}
			claim.Reserved(res.Load)
			d.conn.placer.NoteChosen(h.ID)
			// The token of a node leaves other work only for work that the node takes.
			if !ready(d.cloud.OpenProject) {
				if ctx.Err() != nil {
					return fail(ctx.Err())
				}
				continue
			}
			receipt = store.PlacementReceipt{HostID: h.ID, HostName: h.Name, ProjectID: res.ProjectID, BaseBranch: want.BaseBranch, Why: "the work can only run on this host", TaskLabels: job.labels, HostRules: want.HostRules}
			if want.Provider != job.want.Provider {
				receipt.Provider = want.Provider
			}
			if movable {
				st := d.conn.placer.StatusFor(want.HostRules)
				passed := passedOverWithConstraints(st, refused, noClone, constraintExcluded, want.HostRules)
				if crowded != nil && passed[*crowded] == "" {
					passed[*crowded] = "it is busier by now than when it was chosen"
				}
				receipt.Why = whyPlacedWithJev(c, rawOrder, st, passed, want.HostRules, want.Tier, job.jev)
				if job.jev != nil && job.jev.Reason != "" {
					receipt.Why += "; " + job.jev.Reason
				}
				if job.tier != nil && job.tier.Reason != "" {
					receipt.Why += "; " + job.tier.Reason
				} else if want.Tier == protocol.TaskTierLight || want.Tier == protocol.TaskTierHeavy {
					receipt.Why += "; this is " + string(want.Tier) + " work"
				}
				if receipt.Provider != "" {
					receipt.Why += "; " + receipt.Provider + " does the work of " + job.want.Provider + " there, as no computer with the subscription takes it now"
				}
			}
			if job.key != "" {
				if err := d.store.SavePlacementReceipt(job.key, receipt); err != nil {
					return fail(err)
				}
			}
			job.news.pass(protocol.PlacementUpdate{Message: "Starting on " + h.Name, Starting: true})
			work.chosen(h.Name, receipt.Why, job.tier, job.jev)
			d.conn.lastPlaced.Store(&protocol.PlacementDecision{At: time.Now().UTC(), Host: h.Name, Why: receipt.Why, Tier: job.tier, Jev: job.jev})
			d.logPlacedWork(h.Name, receipt.Why, job.tier, job.jev)
			return h, receipt, res.ID, nil
		}
		claim.Release()
		st := d.conn.placer.StatusFor(want.HostRules)
		if d.newNode(&nodes, st) {
			// The time it took to come up does not count: right after its setup a node can be busy for a moment.
			start = time.Now()
		}
		waits, barred, busy := false, false, false
		for _, h := range st.Hosts {
			if h.ID == "" || movable {
				r := hostReason(h, refused)
				barred = barred || r == protocol.PlacementLabels || r == protocol.PlacementTaint || r == protocol.PlacementConstraint || protocol.PlacementClosed(r)
				waits = waits || !lasting(r) && !protocol.PlacementClosed(r) && r != protocol.PlacementOutdated
				busy = busy || r == protocol.PlacementCPU || r == protocol.PlacementNoSlot || r == protocol.PlacementMemory || r == protocol.PlacementSessions
				if h.ID == cloned && (lasting(r) || protocol.PlacementClosed(r) || r == protocol.PlacementOffline || r == protocol.PlacementNoAnswer) {
					hasClone = false
				}
			}
		}
		// Labels, taints, the role and the cordon may have been changed since the last reading, so the hosts are asked again before the work is given up at once.
		if !waits && barred && !asked {
			asked = true
			maps.DeleteFunc(refused, func(_, r string) bool { return r == protocol.PlacementLabels || r == protocol.PlacementTaint })
			d.conn.placer.Refresh(ctx)
			continue
		}
		// Work that waited at a control computer which is gone goes on waiting for the next one, also when this computer never takes it. A standby takes over only after this daemon gave up the link.
		waits = waits || job.lost && !d.isControl()
		limit := placementWait
		if busy || job.lost {
			limit = max(limit, placementBusyWait)
		}
		// No host took the work at this look, so a node is asked for at once unless a locality constraint forbids cloud nodes: it takes minutes to come up, and goes again once it was idle for a while. Only this daemon can reach it.
		// A host that is only paused goes before a new node, which costs money. Heavy work asks for the node first: how large a paused host is may not be known, and it would wake for nothing.
		waking, noWake := "", ""
		if movable && !coming && want.Tier != protocol.TaskTierHeavy {
			waking, noWake = d.wakeForPlacement(job, want, lastDec.Constraint, st, refused)
		}
		if movable && !coming && waking == "" {
			if allowsCloud {
				coming, noNode = d.growCloud(waitKey, want, st, refused, false)
			} else if lastDec.Constraint != "" {
				noNode = fmt.Sprintf("task constraint %s cannot run on a cloud node", lastDec.Constraint)
			}
		}
		if movable && !coming && want.Tier == protocol.TaskTierHeavy {
			waking, noWake = d.wakeForPlacement(job, want, lastDec.Constraint, st, refused)
		}
		if coming {
			limit = max(limit, placementCloudWait)
		}
		if waking != "" {
			limit = max(limit, placementWakeWait)
		}
		if !coming && !waits || time.Since(start) > limit {
			err := noHostErrorWithConstraints(st, refused, noClone, constraintExcluded, movable, want.HostRules)
			if noNode != "" {
				err = fmt.Errorf("%w; no cloud node was created either: %s", err, noNode)
			}
			if noWake != "" {
				err = fmt.Errorf("%w; %s", err, noWake)
			}
			return fail(err)
		}
		if job.task != "" && !queued {
			queued = true
			if job.fleeting {
				say("The work is queued as task %s", job.task)
			} else {
				say("The work is queued as task %s and starts by itself, also when nobody waits for it here", job.task)
			}
		}
		if coming {
			node := cmp.Or(d.cloud.Coming(), "asking for its price")
			say("Queued until a new cloud node is ready (%s)", node)
			work.queued([]string{"a new cloud node is on its way (" + node + ")"})
		} else if waking != "" {
			say("Queued until %s wakes up", waking)
			work.queued([]string{waking + " is waking up for it"})
			waited = ""
		} else {
			reasons := hostReasonsWithConstraints(st, refused, noClone, constraintExcluded, movable, want.HostRules)
			if noNode != "" {
				reasons = append(reasons, "no new cloud node: "+noNode)
			}
			if noWake != "" {
				reasons = append(reasons, noWake)
			}
			// The measured load is another one at every look, which alone is no news.
			if state := waitState(st, refused) + noNode + noWake; state != waited || time.Since(waitedAt) > placementNewsAfter {
				waited, waitedAt = state, time.Now()
				say("Queued for up to %s, until a host has room (%s)", limit, strings.Join(reasons, "; "))
			}
			work.queued(reasons)
		}
		if movable && job.askedBy == nil && !d.isControl() {
			if _, _, err := d.controlLink(); err == nil {
				return fail(errControlBack)
			}
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(placementRetry):
		}
	}
}

// newNode adds the cloud nodes of st to seen, and reports whether one of them came up since the first look.
func (d *Daemon) newNode(seen *map[string]bool, st protocol.PlacementStatus) (came bool) {
	first := *seen == nil
	if first {
		*seen = map[string]bool{}
	}
	for _, h := range st.Hosts {
		if d.cloud.OwnsHost(h.ID) && !(*seen)[h.ID] {
			(*seen)[h.ID], came = true, true
		}
	}
	return came && !first
}

// growCloud asks the pool for a node, if a new one could take the work. With suits only one that is large enough for its tier will do.
func (d *Daemon) growCloud(key string, want protocol.HostReserveRequest, st protocol.PlacementStatus, refused map[string]string, suits bool) (coming bool, why string) {
	if reason, _ := want.HostRules.Mismatch(map[string]string{protocol.HostLabelOS: "linux", protocol.HostLabelArch: "amd64"}, nil); reason != "" {
		return false, ""
	}
	// Only the newest node says what another one would answer. An old one that lost its sign-in or was closed by hand must not keep all work from new nodes.
	newest := d.cloud.Newest()
	for _, h := range st.Hosts {
		if r := hostReason(h, refused); newest != "" && h.ID == newest && lasting(r) && !ownFault(r) {
			return false, h.Name + " could not take it, and another node would be the same"
		}
	}
	provider := want.Provider
	if d.cloudPool().OverflowOnly {
		provider = protocol.OverflowProvider(provider)
	}
	return d.cloud.Grow(cloud.Want{Key: key, Repo: want.RemoteURL, Provider: provider, Tier: want.Tier, Suits: suits})
}

// describeMove fills in what another host needs to start the same work, and reports whether another host can: the work has to begin in a new worktree of a project with an origin, on a new branch or on a pull request, and to need nothing else from this host.
func (d *Daemon) describeMove(ctx context.Context, req *protocol.CreateWorkspaceRequest, want *protocol.HostReserveRequest) bool {
	number, checkout := changeRequestOf(*req)
	if !req.CreateWorktree || req.ParentWorkspaceID != "" {
		return false
	}
	// Another ref or branch may exist only here. A pull request is on the remote.
	if number == 0 && (req.RefName != "" || req.CheckoutSource != nil || req.WorktreeAction != "" && req.WorktreeAction != protocol.WorktreeActionBranchOff) {
		return false
	}
	// Profiles and uploaded files are this host's.
	if a := req.InitialSession; a != nil && a.ProfileID != "" {
		return false
	}
	for _, a := range req.InitialAttachments {
		if a.Path != "" {
			return false
		}
	}
	dir := d.workspaceRequestDir(*req)
	remote := d.git.RemoteURL(ctx, dir)
	// The checkout of a pull request takes another name when the branch exists.
	if remote == "" || req.BranchName != "" && !checkout && d.git.LocalBranchExists(ctx, dir, req.BranchName) {
		return false
	}
	want.RemoteURL = remote
	want.BaseBranch = cmp.Or(req.BaseBranch, d.git.BaseBranch(ctx, dir))
	want.BaseCommit = d.git.WorktreeStartCommit(ctx, dir, want.BaseBranch)
	want.ChangeRequest = number
	d.describeHead(ctx, req)
	return want.BaseCommit != "" || number > 0
}

// changeRequestOf returns the pull request that the worktree of req starts from, 0 for none, and whether it is checked out rather than branched off.
func changeRequestOf(req protocol.CreateWorkspaceRequest) (number int, checkout bool) {
	if req.CheckoutSource != nil {
		return max(req.CheckoutSource.Number, 0), req.WorktreeAction != protocol.WorktreeActionBranchOff
	}
	return max(req.PRNumber, 0), true
}

// describeHead adds what the forge says about the pull request of req, for a host without an account there. Without an answer that host looks it up itself.
func (d *Daemon) describeHead(ctx context.Context, req *protocol.CreateWorkspaceRequest) {
	number, _ := changeRequestOf(*req)
	if number == 0 || req.ChangeRequestHead != nil {
		return
	}
	t, err := d.git.PRCheckoutTarget(ctx, d.workspaceRequestDir(*req), number)
	if err != nil {
		d.logger().Info("a pull request goes to its host without its branch", "number", number, "err", err)
		return
	}
	if !slices.Contains(t.RemoteNames, "origin") {
		// The other host finds the project by its origin, where the number belongs to another pull request.
		return
	}
	req.ChangeRequestHead = t.Head()
}

// isPushed reports whether a clone has what the worktree of req starts from.
func (d *Daemon) isPushed(ctx context.Context, req protocol.CreateWorkspaceRequest, want protocol.HostReserveRequest) bool {
	return want.ChangeRequest > 0 || d.git.IsPushed(ctx, d.workspaceRequestDir(req), want.BaseCommit)
}

func (d *Daemon) reserveOn(ctx context.Context, h placement.Host, want protocol.HostReserveRequest, foreign bool) (res protocol.HostReserveResponse, err error) {
	ctx, cancel := context.WithTimeout(ctx, reserveTimeout)
	defer cancel()
	if h.ID == "" && foreign {
		return d.reserve(ctx, want)
	}
	if h.ID == "" {
		return d.reserve(ctx, protocol.HostReserveRequest{
			Provider:          want.Provider,
			RequiredTools:     want.RequiredTools,
			RequireKubeconfig: want.RequireKubeconfig,
			HostRules:         want.HostRules,
		})
	}
	return res, d.conn.links.Call(ctx, h.ID, protocol.MsgHostReserveReq, want, &res)
}

// placedElsewhere is req as the host that r names gets it. What belongs to the daemon that was asked stays out.
func placedElsewhere(req protocol.CreateWorkspaceRequest, r store.PlacementReceipt, reservation string) protocol.CreateWorkspaceRequest {
	req.ProjectID, req.Cwd, req.BaseBranch, req.Reservation = r.ProjectID, "", r.BaseBranch, reservation
	req.Subscribe, req.CallerSessionID, req.Issue = false, "", nil
	if r.Provider != "" && req.InitialSession != nil {
		initial := *req.InitialSession
		initial.Provider = r.Provider
		req.InitialSession = &initial
	}
	return req
}

// forwardWorkspace creates the workspace on a connected host.
func (d *Daemon) forwardWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest, r store.PlacementReceipt, reservation string) (resp protocol.CreateWorkspaceResponse, err error) {
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = newPlacementKey()
	}
	if req.OpenRepos {
		d.openNamedRepos(ctx, r.HostID, req.InitialPrompt)
	}
	if !d.cloud.OwnsHost(r.HostID) && d.nodeCreds != nil {
		if dir := d.workspaceRequestDir(req); dir != "" {
			if remote := d.git.RemoteURL(ctx, dir); remote != "" {
				if err := d.nodeCreds.Prepare(ctx, r.HostID, remote); err != nil {
					d.logger().Warn("a connected host could not refresh repository access before placement", "host", r.HostID, "err", err)
				}
			}
		}
	}
	req = placedElsewhere(req, r, reservation)
	ctx, cancel := context.WithTimeout(ctx, forwardTimeout)
	defer cancel()
	if err := d.callAcrossRelink(ctx, r.HostID, protocol.MsgCreateWorkspaceReq, req, &resp); err != nil {
		return resp, fmt.Errorf("the work was sent to %s: %w", cmp.Or(r.HostName, r.HostID), err)
	}
	h, _ := d.conn.links.Resolve(r.HostID)
	resp.PlacedBecause = r.Why
	resp.Host = &protocol.PlacedHost{ID: r.HostID, ServerID: h.ServerID, Name: cmp.Or(h.Name, r.HostName)}
	return resp, nil
}

// ownFault reports whether a lasting refusal is about the state of that one host, which a new cloud node does not share.
func ownFault(reason string) bool {
	switch reason {
	case protocol.PlacementNoAgents, protocol.PlacementNoGit, protocol.PlacementLabels, protocol.PlacementTaint:
		return true
	}
	return false
}

// lasting reports whether a refusal is about the work itself, which waiting does not change.
func lasting(reason string) bool {
	switch reason {
	case protocol.PlacementNoProject, protocol.PlacementNoRepoAccess, protocol.PlacementNoTools, protocol.PlacementNoKubeconfig, protocol.PlacementNoProvider, protocol.PlacementNoAgents, protocol.PlacementNoGit, protocol.PlacementOtherBase, protocol.PlacementNotKnown, protocol.PlacementLabels, protocol.PlacementTaint, protocol.PlacementConstraint:
		return true
	}
	return false
}

// placementHostsKey names the hosts that could take the work now. The load of each is another one at every look, which alone is no reason to ask Jev again.
func placementHostsKey(candidates []placement.Candidate) string {
	keys := make([]string, len(candidates))
	for i, c := range candidates {
		keys[i] = fmt.Sprintf("%s:%t:%t", c.ID, c.Cloud, c.Overflow)
	}
	slices.Sort(keys)
	return strings.Join(keys, ";")
}

// decidedOrder is the order of dec with what the hosts use at this look. Without an answer of Jev the loads make the order.
func decidedOrder(dec placement.PlacementDecisionResult, now []placement.Candidate) []placement.Candidate {
	place := make(map[string]int, len(dec.Ordered))
	for i, c := range dec.Ordered {
		place[c.ID] = i
	}
	order := slices.DeleteFunc(slices.Clone(now), func(c placement.Candidate) bool {
		_, ok := place[c.ID]
		return !ok
	})
	if dec.Source == "jev" {
		slices.SortStableFunc(order, func(a, b placement.Candidate) int { return cmp.Compare(place[a.ID], place[b.ID]) })
	}
	return order
}

func (d *Daemon) logPlacedWork(host, why string, tier *protocol.PlacementTierTelemetry, jev *protocol.PlacementJevTelemetry) {
	args := []any{"host", host}
	if jev != nil {
		args = append(args,
			"placement_source", jev.Source,
			"placement_model", jev.Model,
			"placement_chosen_host", jev.ChosenHost,
			"placement_host_confidence", jev.HostConfidence,
			"placement_constraint", string(jev.Constraint),
			"placement_constraint_confidence", jev.ConstraintConfidence,
			"placement_latency_ms", jev.LatencyMs,
			"placement_fallback", jev.Fallback,
			"placement_fallback_detail", jev.FallbackDetail,
			"placement_reason", jev.Reason,
		)
	}
	if tier != nil {
		args = append(args,
			"tier", string(tier.Tier),
			"tier_source", tier.Source,
			"tier_confidence", tier.Confidence,
			"tier_latency_ms", tier.LatencyMs,
			"tier_cached", tier.Cached,
			"tier_fallback", tier.Fallback,
		)
	}
	args = append(args, "why", why)
	d.logger().Info("placed new work", args...)
}

// hostReason is why a host did not get the work. What the host itself answered counts more than its last reading, unless that says that the host may never take the work.
func hostReason(h protocol.PlacementHost, refused map[string]string) string {
	if lasting(h.Reason) {
		return h.Reason
	}
	return cmp.Or(refused[h.ID], h.Reason)
}

// waitState tells apart what the hosts of st answer, without the load they measure.
func waitState(st protocol.PlacementStatus, refused map[string]string) string {
	var b strings.Builder
	for _, h := range st.Hosts {
		b.WriteString(h.ID + "=" + hostReason(h, refused) + ";")
	}
	return b.String()
}

// hostReasons says of each host why it does not get the work.
func hostReasons(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, movable bool, rules protocol.HostRules) []string {
	return hostReasonsWithConstraints(st, refused, noClone, nil, movable, rules)
}

func hostReasonsWithConstraints(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, constraintExcluded map[string]string, movable bool, rules protocol.HostRules) []string {
	var why []string
	here := "the computer it was started from"
	if i := slices.IndexFunc(st.Hosts, func(h protocol.PlacementHost) bool { return h.ID == "" }); i >= 0 {
		here = st.Hosts[i].Name
	}
	for _, h := range st.Hosts {
		words := "not asked, as this work can only start on " + here
		if h.ID == "" || movable {
			reason := hostReason(h, refused)
			words = placementReason(reason, h.Load, rules)
			if reason == protocol.PlacementConstraint && constraintExcluded[h.ID] != "" {
				words = constraintExcluded[h.ID]
			} else if err := noClone[h.ID]; err != nil && (reason == protocol.PlacementNoProject || reason == protocol.PlacementNoRepoAccess) {
				words = "could not clone the project: " + err.Error()
			}
		}
		why = append(why, h.Name+": "+words)
	}
	return why
}

func noHostError(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, movable bool, rules protocol.HostRules) error {
	return noHostErrorWithConstraints(st, refused, noClone, nil, movable, rules)
}

func noHostErrorWithConstraints(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, constraintExcluded map[string]string, movable bool, rules protocol.HostRules) error {
	why := hostReasonsWithConstraints(st, refused, noClone, constraintExcluded, movable, rules)
	if !slices.ContainsFunc(st.Hosts, func(h protocol.PlacementHost) bool {
		r := hostReason(h, refused)
		return (h.ID == "" || movable) && r != protocol.PlacementLabels && r != protocol.PlacementTaint
	}) {
		return fmt.Errorf("no host matches the labels and taints of new work (%s); change the node selector, the tolerations or the host's labels and taints, or choose a host yourself to start it anyway", strings.Join(why, "; "))
	}
	if !slices.ContainsFunc(st.Hosts, func(h protocol.PlacementHost) bool {
		r := hostReason(h, refused)
		return (h.ID == "" || movable) && r != protocol.PlacementConstraint && r != protocol.PlacementLabels && r != protocol.PlacementTaint
	}) {
		return fmt.Errorf("no host matches the task constraints of new work (%s); choose a host yourself to start it anyway", strings.Join(why, "; "))
	}
	return fmt.Errorf("no host has room for new work (%s); choose a host yourself to start it anyway", strings.Join(why, "; "))
}

func placementReason(reason string, load *protocol.HostLoad, rules protocol.HostRules) string {
	return protocol.PlacementReasonText(reason, load, rules)
}
