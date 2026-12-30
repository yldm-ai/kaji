//go:build !js

package server

import (
	"context"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Moving work off overloaded hosts: the control computer, which reads the load of all hosts anyway, sees a host stay overloaded while another one has room, and asks it to give one session away. That host knows its sessions, so it chooses the session, cuts its turn, moves it as a user would (handlers_move.go) and has it go on over there. One session moves at a time, and no session moves twice by itself.

var (
	// balanceEvery is how often the control computer looks for overloaded hosts.
	balanceEvery = 15 * time.Second
	// balanceHold is how long a host has to be overloaded, so that a build or a test run moves nothing.
	balanceHold = 3 * time.Minute
	// balancePause is how long a host is left alone after a session left it or none could.
	balancePause = 5 * time.Minute
	// relieveMinTurn is how long a session has to be at work to be moved. Its placement just took the load into account.
	relieveMinTurn = time.Minute
)

const (
	// relieveTimeout bounds the choice of a session, which packs its checkout to measure it.
	relieveTimeout = 5 * time.Minute
	// relieveStop bounds the wait for a cut turn to end.
	relieveStop = time.Minute
	// relieveTries is how many sessions are looked at, since each one packs a checkout on a host that is short of CPU.
	relieveTries = 3
	// followEvery is how often a wait that follows a moved session looks whether the session needs an answer.
	followEvery = 5 * time.Second
)

const (
	movedPrompt  = "This computer took over your work, because the one you worked on was overloaded. Your turn was cut for the move, so a command that ran then did not finish, and processes and files outside the worktree stayed behind. Look at the state of the worktree and go on with the task."
	stayedPrompt = "Your turn was cut to move this session to a computer with more room, but the move did not work, so you go on here. A command that ran then did not finish. Look at the state of the worktree and go on with the task."
)

// balanceHosts relieves overloaded hosts until ctx ends, while this daemon is the control computer.
func (d *Daemon) balanceHosts(ctx context.Context) {
	var strain placement.Strain
	t := time.NewTicker(balanceEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !d.isControl() || len(d.conn.placer.StatusFor(protocol.HostRules{}).Hosts) < 2 {
			strain = placement.Strain{}
			continue
		}
		d.balance(ctx, &strain, time.Now())
	}
}

// balance has at most one overloaded host give a session away.
func (d *Daemon) balance(ctx context.Context, strain *placement.Strain, now time.Time) {
	st := d.conn.placer.Status(ctx)
	hosts := strain.Observe(st.Hosts, now, balanceHold)
	// Work that waits for a host gets the room first.
	if len(hosts) == 0 || d.placements.waiting() || d.conn.asks.waiting() {
		return
	}
	for _, h := range hosts {
		var room []string
		for _, c := range d.conn.placer.Order(ctx, protocol.HostRules{}) {
			if c.ID != h.ID && placement.Relieves(&c.Load) {
				room = append(room, c.ServerID)
			}
		}
		if len(room) == 0 {
			return
		}
		res, err := d.relieveHost(ctx, h.ID, room)
		strain.Leave(h.ID, time.Now().Add(balancePause))
		switch {
		case protocol.IsUnsupportedRPCError(err):
			continue
		case err != nil:
			d.logger().Warn("an overloaded host could not give work away", "host", h.Name, "err", err)
			continue
		case res.SessionID == "":
			d.logger().Info("no session can leave an overloaded host", "host", h.Name, "why", res.Reason)
			continue
		}
		d.logger().Info("moving a session off an overloaded host", "host", h.Name, "session", res.SessionID, "to", res.ServerID)
		return
	}
}

func (d *Daemon) relieveHost(ctx context.Context, id string, room []string) (res protocol.PlacementRelieveResponse, err error) {
	if id == "" {
		return d.relieve(ctx, room)
	}
	ctx, cancel := context.WithTimeout(ctx, relieveTimeout)
	defer cancel()
	return res, d.conn.links.Call(ctx, id, protocol.MsgPlacementRelieveReq, protocol.PlacementRelieveRequest{Hosts: room}, &res)
}

// relieve chooses a session of this host that can go on on one of hosts, serverIds with the best first, and begins to move it.
func (d *Daemon) relieve(ctx context.Context, hosts []string) (res protocol.PlacementRelieveResponse, err error) {
	if d.cfgMgr.Config().Placement.KeepSessions {
		res.Reason = "placement.keep_sessions is on"
		return res, nil
	}
	if d.restartHeld() || d.stopping() {
		return res, errRestartHold
	}
	if !d.relieving.TryLock() {
		res.Reason = "a session is already leaving"
		return res, nil
	}
	started := false
	defer func() {
		if !started {
			d.relieving.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, relieveTimeout)
	defer cancel()
	list := d.sessions.Relocatable(relieveMinTurn)
	res.Reason = "no session was placed here automatically, or all of them wait for somebody, are followed or are tied to this host"
	for _, a := range list[:min(len(list), relieveTries)] {
		for _, serverID := range hosts {
			if d.conn.links.IsLocal(serverID) {
				continue
			}
			est, err := d.estimateSessionMove(ctx, protocol.SessionMoveRequest{SessionID: a.ID, HostID: serverID})
			if err != nil {
				res.Reason = err.Error()
				continue
			}
			if b := relieveBlocker(a, est); b != "" {
				res.Reason = b
				continue
			}
			started = true
			go func() {
				defer d.relieving.Unlock()
				d.relocate(a.ID, serverID)
			}()
			return protocol.PlacementRelieveResponse{SessionID: a.ID, ServerID: serverID}, nil
		}
	}
	return res, nil
}

// relieveBlocker says why the session cannot go to the host of est, or "". It is at work, which its relocation ends, and a missing project is cloned.
func relieveBlocker(a protocol.SessionSnapshot, est protocol.SessionMoveEstimate) string {
	for _, b := range est.Blockers {
		if b.Code != protocol.SessionMoveBlockBusy && b.Code != protocol.SessionMoveBlockProjectMissing {
			return moveBlockerError(b).Error()
		}
	}
	if a.Mode == protocol.SessionModeFullAccess && !est.FullAccess {
		return est.HostName + " gives new sessions no full access, so the session would stop to ask there"
	}
	return ""
}

// relocate cuts the session's turn, moves the session and has it go on there, or here when that fails.
func (d *Daemon) relocate(sessionID, serverID string) {
	log := d.logger().With("session", sessionID, "to", serverID)
	ctx, cancel := context.WithTimeout(context.Background(), relieveStop)
	err := d.sessions.BeginRelocation(ctx, sessionID)
	cancel()
	if err == nil {
		err = d.moveNow(sessionID, serverID)
	}
	if err == nil {
		d.goOnThere(sessionID)
		// Those who wait for the session go on there only now, as it was idle there before.
		if err := d.sessions.MovedOn(sessionID, false); err != nil {
			log.Warn("end the move of a session off this host", "err", err)
		}
		return
	}
	log.Warn("a session could not leave this overloaded host", "err", err)
	if err := d.sessions.StayHere(context.Background(), sessionID, stayedPrompt); err != nil {
		log.Error("a session does not go on after a failed move", "err", err)
	}
}

// moveNow moves an idle session and waits until that is done.
func (d *Daemon) moveNow(sessionID, serverID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := make(chan protocol.SessionMoveSnapshot, 1)
	if _, err := d.startSessionMoveThen(ctx, protocol.SessionMoveRequest{SessionID: sessionID, HostID: serverID, AddProject: true}, func(s protocol.SessionMoveSnapshot) { done <- s }); err != nil {
		return err
	}
	s := <-done
	switch s.Phase {
	case protocol.SessionMoveDone:
		return nil
	case protocol.SessionMoveCanceled:
		return errors.New("the move was canceled")
	}
	return errors.New(s.Error)
}

// goOnThere tells the session that continues a relocated one to go on. The message has an ID of its own, so that it arrives once however often it is sent.
func (d *Daemon) goOnThere(sessionID string) {
	snap, ok := d.sessions.Get(sessionID)
	serverID, there, _, moved := protocol.SessionMovedTo(snap)
	if !ok || !moved || snap.Labels[protocol.LabelGoOnThere] == "" {
		return
	}
	// Somebody who stopped it on the way does not want it to go on.
	if !d.sessions.Stopped(sessionID) {
		ctx, cancel := context.WithTimeout(context.Background(), sessionImportTimeout)
		defer cancel()
		req := protocol.SendSessionMessageRequest{SessionID: there, Text: movedPrompt, ClientMessageID: "go-on-" + sessionID, SentFor: protocol.SentForDaemon, GoOn: true, TurnStallMinutes: snap.TurnStallMinutes}
		if err := d.callAcrossRelink(ctx, d.hostIDOf(serverID), protocol.MsgSendSessionMsgReq, req, nil); err != nil {
			// The mark stays, and the next daemon tries again.
			d.logger().Error("a moved session was not told to go on", "session", sessionID, "on", serverID, "err", err)
			return
		}
	}
	if err := d.sessions.MovedOn(sessionID, true); err != nil {
		d.logger().Warn("end the move of a session off this host", "session", sessionID, "err", err)
	}
}

// followMoved goes on with a wait for a session that moved in the middle of its turn, at the host it is on now. It ends too when the session there needs an answer, which clients of this host do not hear of.
func (d *Daemon) followMoved(ctx context.Context, res protocol.WaitForFinishResponse) (protocol.WaitForFinishResponse, error) {
	for res.Canceled && ctx.Err() == nil {
		serverID, there, _, moved := protocol.SessionMovedTo(res.Session)
		if !moved || res.Session.Labels[protocol.LabelGoOnThere] != "" {
			break
		}
		cctx, cancel := context.WithTimeout(ctx, 2*followEvery)
		var far protocol.WaitForFinishResponse
		err := d.callPeer(cctx, d.hostIDOf(serverID), protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: there, TimeoutMs: int(followEvery / time.Millisecond)}, &far)
		cancel()
		switch {
		case err != nil && !errors.Is(err, hub.ErrHostNotConnected) && !errors.Is(err, client.ErrConnectionLost) && !errors.Is(err, context.DeadlineExceeded):
			return res, err
		case err != nil:
			// The link comes back, or the wait ends.
			select {
			case <-ctx.Done():
			case <-time.After(hostResend):
			}
		case !far.TimedOut || protocol.SessionNeedsInput(far.Session):
			far.TimedOut = false
			return far, nil
		}
	}
	if ctx.Err() != nil {
		res.TimedOut = true
	}
	return res, nil
}

// finishRelocations tells the sessions to go on that the last daemon moved and could not tell any more.
func (d *Daemon) finishRelocations() {
	for _, a := range d.sessions.List("", true) {
		if a.Labels[protocol.LabelGoOnThere] != "" {
			go d.goOnThere(a.ID)
		}
	}
}

// waiting reports whether work waits for a host.
func (q *placementQueue) waiting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.runs) > 0
}

// waiting reports whether another daemon waits for a host.
func (a *placeAsks) waiting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.ends) > 0
}
