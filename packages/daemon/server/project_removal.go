//go:build !js

package server

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectAutomations are what starts work in a project by itself.
type projectAutomations struct {
	schedules []protocol.Schedule
	workflows []protocol.WorkflowSpec
	boards    []protocol.Board
}

// projectAutomations returns the active schedules and the workflows with a timer that work in a project: in one of its workspaces, or in a folder that is closer to it than to any other project. A bot's schedule belongs to the bot. The boards are those that start their cards by themselves.
func (d *Daemon) projectAutomations(projectID string) (projectAutomations, error) {
	var out projectAutomations
	if projectID == "" {
		return out, nil
	}
	schedules, err := d.schedules.List()
	if err != nil {
		return out, err
	}
	workflows, err := d.workflows.List()
	if err != nil {
		return out, err
	}
	boards, err := d.store.ListBoards(projectID)
	if err != nil {
		return out, err
	}
	projects, err := d.store.ListProjects()
	if err != nil {
		return out, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return out, err
	}
	folders := map[string]string{}
	projectOf := map[string]string{}
	for _, ws := range workspaces {
		if ws.ProjectID != "" {
			projectOf[ws.ID] = ws.ProjectID
			folders[realPath(ws.Cwd)] = ws.ProjectID
		}
	}
	for _, p := range projects {
		folders[realPath(p.Path)] = p.ID
	}
	closest := func(cwd string) string {
		path, owner, longest := realPath(cwd), "", -1
		for dir, id := range folders {
			if len(dir) > longest && pathWithin(dir, path) {
				owner, longest = id, len(dir)
			}
		}
		return owner
	}
	for _, sc := range schedules {
		if sc.Paused || sc.Completed || sc.BotID != "" {
			continue
		}
		owner := projectOf[sc.WorkspaceID]
		if owner == "" && sc.Cwd != "" {
			owner = closest(sc.Cwd)
		}
		if owner == projectID {
			out.schedules = append(out.schedules, sc)
		}
	}
	for _, wf := range workflows {
		timed := strings.HasPrefix(strings.ToLower(strings.TrimSpace(wf.Trigger)), "cron:")
		if timed && !wf.Paused && wf.Cwd != "" && closest(wf.Cwd) == projectID {
			out.workflows = append(out.workflows, wf)
		}
	}
	for _, b := range boards {
		if b.AutoRun.Enabled {
			out.boards = append(out.boards, b)
		}
	}
	return out, nil
}

// pauseAutomations stops what starts work by itself in a project that was removed. All of it keeps its settings and history, and can be turned on again.
func (d *Daemon) pauseAutomations(list projectAutomations) error {
	var failed error
	for _, sc := range list.schedules {
		if _, err := d.schedules.SetPaused(sc.ID, true); err != nil && !errors.Is(err, schedule.ErrScheduleCompleted) {
			failed = errors.Join(failed, fmt.Errorf("pause schedule %s: %w", sc.ID, err))
		}
	}
	for _, wf := range list.workflows {
		if err := d.workflows.Pause(wf.ID); err != nil {
			failed = errors.Join(failed, fmt.Errorf("pause workflow %s: %w", wf.ID, err))
		}
	}
	for _, b := range list.boards {
		// Otherwise its waiting cards would start by themselves the moment the project is added again.
		if _, err := d.boards.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID}); err != nil {
			failed = errors.Join(failed, fmt.Errorf("stop auto-run of board %s: %w", b.ID, err))
		}
	}
	return failed
}
