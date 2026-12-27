//go:build !js

package server

import (
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectSchedules returns the active schedules that work in a project: in one of its workspaces, or in a folder that is closer to it than to any other project. A bot's schedule belongs to the bot.
func (d *Daemon) projectSchedules(projectID string) ([]protocol.Schedule, error) {
	if projectID == "" {
		return nil, nil
	}
	list, err := d.schedules.List()
	if err != nil {
		return nil, err
	}
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return nil, err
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
	var out []protocol.Schedule
	for _, sc := range list {
		if sc.Paused || sc.Completed || sc.BotID != "" {
			continue
		}
		owner := projectOf[sc.WorkspaceID]
		if owner == "" && sc.Cwd != "" {
			owner = closest(sc.Cwd)
		}
		if owner == projectID {
			out = append(out, sc)
		}
	}
	return out, nil
}

// pauseSchedules stops the schedules of a project that was removed. They keep their settings and history, and can be resumed.
func (d *Daemon) pauseSchedules(list []protocol.Schedule) error {
	var failed error
	for _, sc := range list {
		if _, err := d.schedules.SetPaused(sc.ID, true); err != nil && !errors.Is(err, schedule.ErrScheduleCompleted) {
			failed = errors.Join(failed, fmt.Errorf("pause schedule %s: %w", sc.ID, err))
		}
	}
	return failed
}
