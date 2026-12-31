//go:build !js

package server

import (
	"context"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workflow hook events Kaji dispatches to workflows declaring `trigger: hook:<event>`. Provider hook events forwarded by `kaji hooks <provider> <event>` are dispatched under their own names.
const (
	hookWorktreeCreated = "worktree.created"
	hookSessionFinished = "session.finished"
	hookSessionError    = "session.error"
)

// wireWorkflowHooks lets workflow session states create worktrees through the daemon's git service, resumes interrupted state-machine runs, and dispatches session lifecycle transitions to hook-triggered workflows.
func (d *Daemon) wireWorkflowHooks() {
	d.workflows.SetWorktreeCreator(func(ctx context.Context, req protocol.WorktreeCreateRequest) (string, error) {
		res, err := d.git.CreateWorktreeFromRequest(ctx, req)
		if err != nil {
			return "", err
		}
		if res.UntrustedSource == nil {
			d.runWorktreeSetup(ctx, req.RepoRoot, res.Path, res.Branch, res.BaseBranch)
		}
		return res.Path, nil
	})
	// Resume interrupted runs only now that worktree targets can be served.
	d.workflows.RecoverMachineRuns()
	d.workflows.RecoverStepRuns()

	var mu sync.Mutex
	last := d.sessionStatuses()
	d.unsubHook = d.sessions.Subscribe("daemon-workflow-hooks", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			mu.Lock()
			prev, seen := last[snap.ID]
			last[snap.ID] = snap.Status
			mu.Unlock()
			if !seen || prev == snap.Status {
				return
			}
			// Sessions a workflow started report through the workflow itself; dispatching them again would let a hook workflow trigger itself.
			if snap.Labels[workflows.LabelWorkflowRun] != "" || snap.Labels[workflows.LabelWorkflowState] != "" {
				return
			}
			event := ""
			switch {
			case snap.Status == protocol.SessionStatusError:
				event = hookSessionError
			case snap.Status == protocol.SessionStatusIdle && prev == protocol.SessionStatusRunning:
				event = hookSessionFinished
			default:
				return
			}
			go d.dispatchWorkflowHook(event, snap.Cwd, map[string]string{
				"sessionId": snap.ID,
				"provider":  snap.Provider,
				"title":     snap.Title,
				"cwd":       snap.Cwd,
				"status":    string(snap.Status),
				"error":     snap.LastError,
			})
		},
		OnDeleted: func(sessionID string) {
			mu.Lock()
			delete(last, sessionID)
			mu.Unlock()
		},
	})
}

// sessionStatuses is what the sessions do now, for whoever follows how that changes from the start of the daemon on. A turn that went on in its worker while the daemon was replaced is running by then, and its end may be the first change that is told.
func (d *Daemon) sessionStatuses() map[string]protocol.SessionStatus {
	last := map[string]protocol.SessionStatus{}
	for _, s := range d.sessions.List("", true) {
		last[s.ID] = s.Status
	}
	return last
}

// dispatchWorkflowHook starts the workflows triggered by event.
func (d *Daemon) dispatchWorkflowHook(event, cwd string, payload map[string]string) {
	if d.workflows == nil || event == "" {
		return
	}
	d.workflows.DispatchHook(event, cwd, payload)
}
