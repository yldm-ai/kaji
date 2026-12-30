//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session/locks"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const hubLockCallTimeout = 5 * time.Second

type workerLockWaits struct {
	mu   sync.Mutex
	byID map[string]string
}

func (w *workerLockWaits) set(sessionID, lockName string) {
	if sessionID == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.byID == nil {
		w.byID = make(map[string]string)
	}
	w.byID[sessionID] = lockName
}

func (w *workerLockWaits) clear(sessionID string) {
	if sessionID == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.byID, sessionID)
}

func (w *workerLockWaits) get(sessionID string) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	name, ok := w.byID[sessionID]
	return name, ok
}

func (d *Daemon) localLockHostName() string {
	host, _ := os.Hostname()
	if host == "" {
		return d.cfgMgr.ServerID()
	}
	return host
}

func (d *Daemon) lockScope() string {
	if !d.isControl() {
		return protocol.SessionLockScopeHub
	}
	if d.conn.links != nil {
		if hosts, err := d.fleetHosts(); err == nil && len(hosts) > 0 {
			return protocol.SessionLockScopeHub
		}
	}
	return protocol.SessionLockScopeLocal
}

func (d *Daemon) canonicalProjectLock(ctx context.Context, serverID, cwd, repoURL string) (key, name, repo string, ok bool) {
	isLocal := serverID == "" || serverID == d.cfgMgr.ServerID()
	if repoURL == "" && isLocal && cwd != "" {
		repoURL = gitremote.WithoutLogin(d.git.RemoteURL(ctx, cwd))
	}
	if repoURL == "" {
		return "", "", "", false
	}
	r, parsed := gitremote.Parse(repoURL)
	if !parsed || r.Path == "" {
		return "", "", "", false
	}
	if r.Local() {
		return "project:file:" + r.Path, r.Repo(), r.Path, true
	}
	if r.Host == "" {
		return "", "", "", false
	}
	normPath := r.Path
	if r.Host == "github.com" {
		normPath = strings.ToLower(normPath)
	}
	canonical := r.Host + "/" + normPath
	return "project:" + canonical, r.Repo(), r.Host + "/" + r.Path, true
}

func (d *Daemon) remoteLockSessionState(ctx context.Context, serverID, sessionID string) (protocol.SessionSnapshot, bool, bool) {
	if d.conn.links == nil || serverID == "" || serverID == d.cfgMgr.ServerID() {
		snap, ok := d.sessions.Get(sessionID)
		return snap, ok && !snap.Archived && snap.Status != protocol.SessionStatusClosed, true
	}
	callCtx, cancel := context.WithTimeout(ctx, hubLockCallTimeout)
	defer cancel()
	var snap protocol.SessionSnapshot
	err := d.conn.links.Call(callCtx, serverID, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &snap)
	if err != nil {
		if strings.Contains(err.Error(), "session not found") {
			return protocol.SessionSnapshot{}, false, true
		}
		if errors.Is(err, protocol.ErrHostNotFound) {
			// Removed from the fleet, so its sessions never come back to release anything. When the hosts cannot be read, nothing is known.
			hosts, err := d.fleetHosts()
			gone := err == nil && !slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == serverID })
			return protocol.SessionSnapshot{}, false, gone
		}
		return protocol.SessionSnapshot{}, false, false
	}
	return snap, !snap.Archived && snap.Status != protocol.SessionStatusClosed, true
}

func (d *Daemon) deliverRemoteLockNotice(ctx context.Context, serverID, sessionID, event, name, text string) error {
	if d.conn.links == nil || serverID == "" || serverID == d.cfgMgr.ServerID() {
		return d.sessions.NotifyLock(sessionID, event, name, text)
	}
	callCtx, cancel := context.WithTimeout(ctx, hubLockCallTimeout)
	defer cancel()
	return d.conn.links.Call(callCtx, serverID, protocol.MsgSessionLockNotifyReq, protocol.SessionLockNotifyRequest{
		SessionID: sessionID,
		Event:     event,
		Name:      name,
		Text:      text,
	}, nil)
}

func (d *Daemon) newLockTable() *locks.Table {
	t := locks.New(locks.Deps{
		Load:            d.store.ListSessionLocks,
		Save:            d.store.SaveSessionLock,
		Delete:          d.store.DeleteSessionLock,
		Session:         d.sessions.Get,
		SessionRemote:   d.remoteLockSessionState,
		Deliver:         d.sessions.NotifyLock,
		DeliverRemote:   d.deliverRemoteLockNotice,
		RepoRoot:        d.git.MainRepoRoot,
		RepoCanonical:   d.canonicalProjectLock,
		LocalServerID:   d.cfgMgr.ServerID(),
		LocalServerName: d.localLockHostName(),
		Scope:           d.lockScope,
		Logf:            log.Printf,
	})
	d.sessions.SetLockWaits(d.lockWaiting)
	return t
}

func (d *Daemon) lockWaiting(sessionID string) (string, bool) {
	if name, ok := d.locks.Waiting(sessionID); ok {
		return name, true
	}
	return d.workerLockWaits.get(sessionID)
}

// startLocks restores the saved locks and follows the sessions that hold them.
func (d *Daemon) startLocks() {
	d.sessions.Subscribe("session-locks", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			d.locks.SessionUpdated(snap)
			if snap.Archived || snap.Status == protocol.SessionStatusClosed {
				d.workerLockWaits.clear(snap.ID)
				d.dropSessionOnHub(snap.ID)
			}
		},
		OnDeleted: func(sessionID string) {
			d.locks.Drop(sessionID)
			d.workerLockWaits.clear(sessionID)
			d.dropSessionOnHub(sessionID)
		},
	})
	if err := d.locks.Start(); err != nil {
		log.Printf("session locks could not recover: %v", err)
	}
}

func (d *Daemon) dropSessionOnHub(sessionID string) {
	if d.isControl() || sessionID == "" {
		return
	}
	cli, _, err := d.controlLink()
	if err != nil {
		return
	}
	req := protocol.SessionLockDropRequest{ServerID: d.cfgMgr.ServerID(), SessionID: sessionID}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hubLockCallTimeout)
		defer cancel()
		_ = cli.Call(ctx, protocol.MsgSessionLockDropReq, req, nil)
	}()
}

// enrichLockRequest fills in local host, session, device host, and repository identity before handling or forwarding to the hub control computer.
func (d *Daemon) enrichLockRequest(ctx context.Context, req protocol.SessionLockRequest) protocol.SessionLockRequest {
	if req.ServerID == "" {
		req.ServerID = d.cfgMgr.ServerID()
	}
	isLocalOrigin := req.ServerID == d.cfgMgr.ServerID()
	if isLocalOrigin && req.ServerName == "" {
		req.ServerName = d.localLockHostName()
	}
	if isLocalOrigin && req.SessionID != "" {
		if snap, ok := d.sessions.Get(req.SessionID); ok {
			if req.SessionTitle == "" {
				req.SessionTitle = snap.Title
			}
			if req.Cwd == "" {
				req.Cwd = snap.Cwd
			}
		}
	}
	if req.DeviceHost != "" && d.conn.links != nil {
		if d.conn.links.IsLocal(req.DeviceHost) {
			req.DeviceHost = d.cfgMgr.ServerID()
		} else if h, ok := d.conn.links.Resolve(req.DeviceHost); ok && h.ServerID != "" {
			req.DeviceHost = h.ServerID
		}
	}
	if strings.TrimSpace(req.Device) == "" && strings.TrimSpace(req.Resource) == "" && isLocalOrigin && req.Cwd != "" {
		if req.RepoURL == "" {
			req.RepoURL = gitremote.WithoutLogin(d.git.RemoteURL(ctx, req.Cwd))
		}
		if root, ok := d.git.MainRepoRoot(ctx, req.Cwd); ok {
			req.Cwd = root
		}
	}
	return req
}

func (d *Daemon) listLocks(ctx context.Context, viaLink bool) ([]protocol.SessionLock, error) {
	if d.isControl() || viaLink {
		return d.locks.List(), nil
	}
	cli, h, err := d.controlLink()
	if err != nil {
		return nil, fmt.Errorf("global lock coordinator (%s) is unreachable: %w", h.Name, err)
	}
	var out []protocol.SessionLock
	if err := cli.Call(ctx, protocol.MsgSessionLockListReq, struct{}{}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *Daemon) acquireLock(ctx context.Context, req protocol.SessionLockRequest, viaLink bool) (protocol.SessionLockAcquireResult, error) {
	req = d.enrichLockRequest(ctx, req)
	if d.isControl() {
		return d.locks.Acquire(ctx, req)
	}
	if viaLink {
		// The two computers disagree about the role. A lock from this table would exclude nobody who asks the control computer.
		return protocol.SessionLockAcquireResult{}, errors.New("this computer is not the control computer, so it gives out no locks: try again in a moment")
	}
	if snap, ok := d.sessions.Get(req.SessionID); !ok || snap.Archived || snap.Status == protocol.SessionStatusClosed {
		return protocol.SessionLockAcquireResult{}, errors.New("locks belong to sessions: the session is unknown or no longer active")
	}
	if strings.TrimSpace(req.Device) == "" && strings.TrimSpace(req.Resource) == "" && req.RepoURL == "" {
		if req.Cwd == "" {
			return protocol.SessionLockAcquireResult{}, errors.New("name a resource, device, or folder of the repository to lock")
		}
		if _, ok := d.git.MainRepoRoot(ctx, req.Cwd); !ok {
			return protocol.SessionLockAcquireResult{}, fmt.Errorf("%s is not in a Git repository; name a resource or device to lock instead", req.Cwd)
		}
	}
	cli, h, err := d.controlLink()
	if err != nil {
		return protocol.SessionLockAcquireResult{}, fmt.Errorf("global lock coordinator (%s) is unreachable: %w", h.Name, err)
	}
	var res protocol.SessionLockAcquireResult
	if err := cli.Call(ctx, protocol.MsgSessionLockAcquireReq, req, &res); err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	if req.SessionID != "" {
		if !res.Acquired && res.Position > 0 {
			d.workerLockWaits.set(req.SessionID, res.Lock.Name)
		} else if res.Acquired {
			d.workerLockWaits.clear(req.SessionID)
		}
	}
	return res, nil
}

func (d *Daemon) releaseLock(ctx context.Context, req protocol.SessionLockRequest, viaLink bool) (protocol.SessionLockReleaseResult, error) {
	req = d.enrichLockRequest(ctx, req)
	if d.isControl() || viaLink {
		return d.locks.Release(ctx, req)
	}
	cli, h, err := d.controlLink()
	if err != nil {
		return protocol.SessionLockReleaseResult{}, fmt.Errorf("global lock coordinator (%s) is unreachable: %w", h.Name, err)
	}
	var res protocol.SessionLockReleaseResult
	if err := cli.Call(ctx, protocol.MsgSessionLockReleaseReq, req, &res); err != nil {
		return protocol.SessionLockReleaseResult{}, err
	}
	if req.SessionID != "" {
		d.workerLockWaits.clear(req.SessionID)
	}
	return res, nil
}

func (d *Daemon) renewLock(ctx context.Context, req protocol.SessionLockRequest, viaLink bool) (protocol.SessionLockRenewResult, error) {
	req = d.enrichLockRequest(ctx, req)
	if d.isControl() || viaLink {
		return d.locks.Renew(ctx, req)
	}
	cli, h, err := d.controlLink()
	if err != nil {
		return protocol.SessionLockRenewResult{}, fmt.Errorf("global lock coordinator (%s) is unreachable: %w", h.Name, err)
	}
	var res protocol.SessionLockRenewResult
	if err := cli.Call(ctx, protocol.MsgSessionLockRenewReq, req, &res); err != nil {
		return protocol.SessionLockRenewResult{}, err
	}
	return res, nil
}

// daemonLockService adapts Daemon's hub-routed lock operations for MCP tools.
type daemonLockService struct{ d *Daemon }

func (s daemonLockService) List(ctx context.Context) ([]protocol.SessionLock, error) {
	return s.d.listLocks(ctx, false)
}

func (s daemonLockService) Acquire(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, error) {
	return s.d.acquireLock(ctx, req, false)
}

func (s daemonLockService) Release(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockReleaseResult, error) {
	return s.d.releaseLock(ctx, req, false)
}

func (s daemonLockService) Renew(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockRenewResult, error) {
	return s.d.renewLock(ctx, req, false)
}

func (s daemonLockService) Waiting(sessionID string) (string, bool) {
	return s.d.lockWaiting(sessionID)
}

// handleLockSessionRPC implements the session lock RPCs.
func (d *Daemon) handleLockSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	viaLink := client != nil && client.viaLink()
	var req protocol.SessionLockRequest
	switch sm.Type {
	case protocol.MsgSessionLockListReq:
		list, err := d.listLocks(ctx, viaLink)
		d.sendSessionReply(client, protocol.MsgSessionLockListResp, sm.RequestID, list, err)
	case protocol.MsgSessionLockAcquireReq:
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.SessionLockAcquireResult
		if err == nil {
			res, err = d.acquireLock(ctx, req, viaLink)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockAcquireResp, sm.RequestID, res, err)
	case protocol.MsgSessionLockReleaseReq:
		// A request that does not parse must not pass for the user's release, which names no session.
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.SessionLockReleaseResult
		if err == nil {
			res, err = d.releaseLock(ctx, req, viaLink)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockReleaseResp, sm.RequestID, res, err)
	case protocol.MsgSessionLockRenewReq:
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.SessionLockRenewResult
		if err == nil {
			res, err = d.renewLock(ctx, req, viaLink)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockRenewResp, sm.RequestID, res, err)
	case protocol.MsgSessionLockNotifyReq:
		var notify protocol.SessionLockNotifyRequest
		err := json.Unmarshal(sm.Data, &notify)
		if err == nil {
			d.workerLockWaits.clear(notify.SessionID)
			err = d.sessions.NotifyLock(notify.SessionID, notify.Event, notify.Name, notify.Text)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockNotifyResp, sm.RequestID, struct{}{}, err)
	case protocol.MsgSessionLockDropReq:
		var drop protocol.SessionLockDropRequest
		err := json.Unmarshal(sm.Data, &drop)
		if err == nil && drop.SessionID != "" {
			d.locks.DropRemote(drop.ServerID, drop.SessionID)
		}
		d.sendSessionReply(client, protocol.MsgSessionLockDropResp, sm.RequestID, struct{}{}, err)
	default:
		return false
	}
	return true
}
