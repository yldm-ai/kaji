//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The hold on new work: while more tasks are In Review than a project allows (acceptance.reviewLimit in its kaji.yaml), sessions, the control center and the auto-run of boards start nothing new in it. Work on what waits for acceptance goes on, and so does what a person starts. Nothing has to end the hold: each start counts again.
//
// Note: what counts as new and who is held, see .agents/notes/implemented/process/2027-01-01-merges-wait-for-evidence.md.

// startsNewWork reports whether req begins a branch of its own, rather than going on with one or with a pull request.
func startsNewWork(req protocol.CreateWorkspaceRequest) bool {
	return req.CreateWorktree && req.PRNumber == 0 && req.CheckoutSource == nil && req.WorktreeAction != "checkout"
}

// holdAgentWork is holdNewWork for a request of a client or a tool, which holds only what a session asks for.
func (d *Daemon) holdAgentWork(ctx context.Context, req protocol.CreateWorkspaceRequest) error {
	if cmp.Or(req.CallerSessionID, req.FromSession) == "" {
		return nil
	}
	return d.holdNewWork(ctx, req)
}

// holdNewWork refuses req while the project has too much work In Review, unless it repairs a task that waits for its acceptance or failed it.
func (d *Daemon) holdNewWork(ctx context.Context, req protocol.CreateWorkspaceRequest) error {
	if !startsNewWork(req) {
		return nil
	}
	waiting, limit, err := d.reviewBacklog(ctx, d.workspaceRequestDir(req))
	if err != nil || limit == 0 || waiting <= limit {
		return err
	}
	if req.FixesTask != "" {
		t, err := d.taskOfFleet(ctx, req.FixesTask)
		if err != nil {
			return err
		}
		if t.AwaitsAcceptance() {
			return nil
		}
		return fmt.Errorf("new work is paused, and the task %s is neither In Review nor rejected, so working on it is new work: %d tasks are In Review and the project allows %d", t.ID, waiting, limit)
	}
	return fmt.Errorf("new work is paused: %d tasks are In Review and the project allows %d (acceptance.reviewLimit in kaji.yaml). Check and accept those first (kaji tasks board --column review). To repair one of them, name it with --fixes or fixesTask, or check out its pull request. Note new work with kaji tasks create; it can start once no more than %d are In Review", waiting, limit, limit)
}

// reviewBacklog counts the tasks In Review on the board of the fleet for the project of dir, and says how many it allows, 0 for no limit, with which nothing is counted.
func (d *Daemon) reviewBacklog(ctx context.Context, dir string) (waiting, limit int, err error) {
	if dir == "" {
		return 0, 0, nil
	}
	policy, err := d.git.AcceptancePolicy(ctx, dir)
	if err != nil || policy.ReviewLimit == 0 {
		return 0, 0, err
	}
	var b protocol.TaskBoard
	if asked, err := d.askControlFor(ctx, protocol.MsgTaskBoardReq, protocol.TaskBoardRequest{}, &b); err != nil {
		return 0, 0, err
	} else if !asked {
		if b, err = d.tasks.board(protocol.TaskBoardRequest{}); err != nil {
			return 0, 0, err
		}
	}
	return b.Column(protocol.TaskColumnReview).Total, policy.ReviewLimit, nil
}

// taskOfFleet is a task by what names it, as the control computer knows it.
func (d *Daemon) taskOfFleet(ctx context.Context, ref string) (protocol.TaskRecord, error) {
	var r protocol.TaskRecord
	if asked, err := d.askControlFor(ctx, protocol.MsgTaskGetReq, protocol.TaskGetRequest{ID: ref}, &r); asked || err != nil {
		return r, err
	}
	return d.tasks.get(ref)
}

// askControlFor asks the control computer, which has the board of the whole fleet. asked is false on that computer, and while it is away: then this daemon goes by what it knows.
func (d *Daemon) askControlFor(ctx context.Context, msgType string, req, out any) (asked bool, err error) {
	if d.isControl() {
		return false, nil
	}
	cli, _, err := d.controlLink()
	if err != nil {
		return false, nil
	}
	actx, cancel := context.WithTimeout(ctx, controlAnswerTimeout)
	defer cancel()
	var raw json.RawMessage
	if err := cli.Call(actx, msgType, req, &raw); err != nil {
		if actx.Err() != nil && ctx.Err() == nil {
			return false, nil
		}
		return true, err
	}
	return true, json.Unmarshal(raw, out)
}
