//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// wakeTimeout bounds the command that wakes a host, which waits until the host runs again.
	wakeTimeout = 2 * time.Minute
	// wakeOnline is how long a host whose command succeeded may take to connect.
	wakeOnline = 2 * time.Minute
)

// wakeRetry is how long a command that failed is not run again. Work that goes on waiting asks every few seconds, and a provider can refuse for minutes.
var wakeRetry = time.Minute

// wakesHost are the requests that are work for an agent. Nothing else wakes a host that was asked for by name: to look at it is no reason to have it run.
var wakesHost = map[string]bool{
	protocol.MsgCreateWorkspaceReq: true, protocol.MsgCreateSessionReq: true, protocol.MsgSendSessionMsgReq: true,
}

// hostWaker runs the commands of DaemonConfig.WakeHosts. It has no timer on purpose: a host that pauses while it is idle is left to do so, and only work that waits for it ends the pause.
//
// Note: why nothing keeps such a host awake is in .agents/notes/implemented/feature/2027-01-02-waiting-work-wakes-a-paused-host.md.
type hostWaker struct {
	mu    sync.Mutex
	hosts map[string]*hostWake
}

// hostWake is the last time that a host was woken.
type hostWake struct {
	// done is closed when the command has ended. err and ended are set before.
	done  chan struct{}
	err   error
	ended time.Time
}

// wakeCommand is the command that wakes the host with this ID, "" for a host that has none.
func (d *Daemon) wakeCommand(hostID string) string {
	for name, command := range d.cfgMgr.Config().WakeHosts {
		if h, ok := d.conn.links.Resolve(name); ok && h.ID == hostID {
			return strings.TrimSpace(command)
		}
	}
	return ""
}

// wake runs the command of a host unless that is under way or was just done. With begin false it only reports such a run, nil for none.
func (d *Daemon) wake(hostID, name string, begin bool) *hostWake {
	command := d.wakeCommand(hostID)
	if command == "" {
		return nil
	}
	k := &d.conn.waker
	k.mu.Lock()
	defer k.mu.Unlock()
	if w := k.hosts[hostID]; w != nil {
		select {
		case <-w.done:
			if w.err == nil && time.Since(w.ended) < wakeOnline || w.err != nil && time.Since(w.ended) < wakeRetry {
				return w
			}
		default:
			return w
		}
	}
	if !begin || d.stopping() {
		return nil
	}
	w := &hostWake{done: make(chan struct{})}
	if k.hosts == nil {
		k.hosts = map[string]*hostWake{}
	}
	k.hosts[hostID] = w
	d.logger().Info("waking a paused host for work that waits", "host", name)
	go func() {
		start := time.Now()
		w.err = runWakeCommand(command)
		w.ended = time.Now()
		if w.err != nil {
			d.logger().Warn("a paused host could not be woken", "host", name, "err", w.err)
		} else {
			d.logger().Info("woke a paused host", "host", name, "took", w.ended.Sub(start).Round(time.Millisecond))
		}
		close(w.done)
		if w.err == nil {
			d.conn.links.Retry(hostID)
		}
	}()
	return w
}

// runWakeCommand does not end with the work that asked, as other work may wait for the same host.
func runWakeCommand(command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), wakeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Env = childenv.Environ()
	procgroup.StopSession(cmd)
	cmd.WaitDelay = time.Second
	problem := &gitbin.Messages{}
	cmd.Stderr = problem
	err := cmd.Run()
	if ctx.Err() != nil {
		procgroup.KillSession(cmd)
		return fmt.Errorf("its wake command did not end within %s", wakeTimeout)
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		text := strings.TrimSpace(problem.String())
		return fmt.Errorf("its wake command failed: %w: %s", err, text[max(len(text)-300, 0):])
	}
	return nil
}

// wakeForPlacement wakes one of the paused hosts of st that could take the work of job. waking is the host that is on its way, "" for none, and why says what went wrong with those that are not.
func (d *Daemon) wakeForPlacement(job *placeJob, want protocol.HostReserveRequest, constraint placement.TaskConstraint, st protocol.PlacementStatus, refused map[string]string) (waking, why string) {
	var failed []string
	for _, h := range st.Hosts {
		reason := hostReason(h, refused)
		// A host that just connected has not told its load yet.
		if h.ID == "" || reason != protocol.PlacementOffline && reason != protocol.PlacementNoAnswer {
			continue
		}
		if job.askedBy != nil && !slices.Contains(job.askedBy, h.ServerID) {
			continue
		}
		// Since the start of this daemon the host may never have told its labels, but which host it is, is known.
		if only := want.NodeSelector[protocol.HostLabelHost]; only != "" && only != h.ServerID || d.conn.placer.Closed(h.ID) {
			continue
		}
		// The constraint of the work was only held against the hosts that are online.
		if ok, _ := placement.HostMatchesConstraint(placement.Host{ID: h.ID, ServerID: h.ServerID, Name: h.Name, Cloud: h.Cloud}, d.conn.placer.Last(h.ID), constraint, job.askingServerID); !ok {
			continue
		}
		w := d.wake(h.ID, h.Name, reason == protocol.PlacementOffline)
		if w == nil {
			continue
		}
		select {
		case <-w.done:
			if w.err != nil {
				failed = append(failed, h.Name+" could not be woken: "+w.err.Error())
				continue
			}
		default:
		}
		return h.Name, ""
	}
	return "", strings.Join(failed, "; ")
}

// wakeForWork wakes h and waits until it is connected, if h is paused and a request of this type is work for it.
func (d *Daemon) wakeForWork(ctx context.Context, h protocol.ConnectedHost, msgType string) error {
	// Only the control computer has a standing link to the hosts and knows that one is paused. The others reach such a host through it.
	if !wakesHost[msgType] || h.Disabled || !d.isControl() || d.wakeCommand(h.ID) == "" {
		return nil
	}
	online := func() bool {
		_, _, err := d.conn.links.Client(h.ID)
		return err == nil
	}
	if online() || d.conn.links.Busy(h.ID) {
		return nil
	}
	w := d.wake(h.ID, h.Name, true)
	if w == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.done:
	}
	if w.err != nil {
		return fmt.Errorf("%w: %s could not be woken: %w", hub.ErrHostNotConnected, h.Name, w.err)
	}
	limit := time.NewTimer(time.Until(w.ended.Add(wakeOnline)))
	defer limit.Stop()
	look := time.NewTicker(100 * time.Millisecond)
	defer look.Stop()
	for !online() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-limit.C:
			return fmt.Errorf("%w: %s was woken but did not connect within %s", hub.ErrHostNotConnected, h.Name, wakeOnline)
		case <-look.C:
		}
	}
	return nil
}
