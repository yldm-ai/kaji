//go:build !js

package server

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// snoozeWaker wakes snoozed workspaces when their time comes: one timer set to the earliest wake time, so wake times survive restarts by living in the store, not in the timer (Cindy task inbox: "离线、关闭应用后再打开，按保存的时间重新计算").
type snoozeWaker struct {
	mu    sync.Mutex
	timer *time.Timer
}

// snoozeRetry is how long workspaces stay snoozed when the store failed at their wake time.
const snoozeRetry = time.Minute

// setWorkspaceSnooze snoozes, re-snoozes or wakes a workspace as req says.
func (d *Daemon) setWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error) {
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	wake, err := req.WakeTime(time.Now())
	if err != nil {
		return ws, err
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.SnoozedUntil = wake })
	if err != nil {
		return ws, err
	}
	d.scheduleSnoozeWake()
	return saved, nil
}

// wakeWorkspace ends the workspace's snooze early, as new input, a question, a permission prompt or an error do. It reports whether the workspace was snoozed.
func (d *Daemon) wakeWorkspace(workspaceID string) bool {
	if workspaceID == "" {
		return false
	}
	woken, err := d.endSnooze(workspaceID, func(time.Time) bool { return true })
	return woken && err == nil
}

// endSnooze ends the workspace's snooze when ends says so of its wake time.
func (d *Daemon) endSnooze(workspaceID string, ends func(until time.Time) bool) (bool, error) {
	saved, ok, err := d.store.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		if ws.SnoozedUntil == nil || !ends(*ws.SnoozedUntil) {
			return false
		}
		ws.SnoozedUntil = nil
		return true
	})
	if err != nil || !ok {
		return false, err
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return true, nil
}

// workspaceSnoozed reports whether the workspace is snoozed right now.
func (d *Daemon) workspaceSnoozed(workspaceID string) bool {
	if workspaceID == "" {
		return false
	}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	return err == nil && ok && ws.IsSnoozed(time.Now())
}

// scheduleSnoozeWake wakes every workspace whose snooze has passed and sets the timer to the next wake time.
func (d *Daemon) scheduleSnoozeWake() {
	w := &d.snooze
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	d.mu.RLock()
	closed := d.closed
	d.mu.RUnlock()
	if closed {
		return
	}
	list, err := d.store.ListWorkspaces(false)
	if err != nil {
		w.timer = time.AfterFunc(snoozeRetry, d.scheduleSnoozeWake)
		return
	}
	now := time.Now()
	var next time.Time
	var back []protocol.Workspace
	for _, ws := range list {
		at := ws.SnoozedUntil
		if at == nil || protocol.IsSnoozeIndefinite(at) {
			continue
		}
		if !at.After(now) {
			// The user may have snoozed it again since the list was read, and that request sets the timer once this is done.
			woken, err := d.endSnooze(ws.ID, func(until time.Time) bool { return !until.After(now) })
			if woken {
				back = append(back, ws)
			}
			if err == nil {
				continue
			}
			at = new(now.Add(snoozeRetry))
		}
		if next.IsZero() || at.Before(next) {
			next = *at
		}
	}
	if len(back) > 0 {
		d.goAttention(func() { d.announceBack(back) })
	}
	if next.IsZero() {
		return
	}
	w.timer = time.AfterFunc(snoozeWait(now, next), d.scheduleSnoozeWake)
}

// announceBack tells the user that the snooze of workspaces is over: one notification that opens the first of them that has a session and names the others.
func (d *Daemon) announceBack(back []protocol.Workspace) {
	for i, ws := range back {
		var last *protocol.SessionSnapshot
		for _, s := range d.sessions.List(ws.ID, false) {
			if s.ParentSessionID == "" && (last == nil || s.UpdatedAt.After(last.UpdatedAt)) {
				last = &s
			}
		}
		if last == nil {
			continue
		}
		var others []string
		for _, o := range slices.Delete(slices.Clone(back), i, i+1) {
			others = append(others, cmp.Or(strings.TrimSpace(o.Title), filepath.Base(o.Cwd)))
		}
		d.dispatchSessionAttention(session.AttentionSignal{Session: *last, Reason: protocol.AttentionBack, Message: strings.Join(others, ", ")})
		return
	}
}

// snoozeWait is how long the timer waits for the wake time next. A timer stands still while a Mac sleeps, so a long wait is cut into short ones that read the clock again.
func snoozeWait(now, next time.Time) time.Duration {
	return min(next.Sub(now), time.Minute)
}

// stopSnoozeWake stops the wake timer when the daemon closes.
func (d *Daemon) stopSnoozeWake() {
	w := &d.snooze
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

// wakesSnooze reports whether a session attention reason ends its workspace's snooze: the session now waits on the user (question, permission) or failed. A plain finish does not: the user asked to see the workspace later, and it comes back at its wake time showing the unread finish (Cindy task inbox; T3 Code wakes on approvals, questions and errors).
func wakesSnooze(reason string) bool {
	return reason != protocol.AttentionFinished
}

// wakeOnUserInput ends the snooze of the workspace a client just sent a prompt into (a message, a steer, or a new session's first prompt), and tells the schedule runner the session is in a conversation so its heartbeats wait. It hooks the client requests rather than the session's timeline, so the prompts a schedule round or a PR watch sends a session do not wake the workspace: a quiet automated round stays snoozed, and only an error, a question or a permission prompt from it wakes the workspace (Cindy task inbox).
func (d *Daemon) wakeOnUserInput(ag protocol.SessionSnapshot, err error, prompt string) {
	if err != nil || strings.TrimSpace(prompt) == "" {
		return
	}
	d.wakeWorkspace(ag.WorkspaceID)
	d.schedules.NoteUserInput(ag.ID)
}
