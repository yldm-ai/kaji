package state

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A workspace is one delivery even when several conversations work on it.
type ProjectTeamTask struct {
	WorkspaceID, SessionID, Title, Handle string
	Status                                protocol.WorkspaceBoardStatus
	Reviewable                            bool
}

func (s *AppState) ProjectTeamTasks(team protocol.BotGroup) []ProjectTeamTask {
	projectKey := team.ProjectKey()
	if projectKey == "" || team.ID == "" {
		return nil
	}
	sessions := s.Sessions.Get()
	workspaces := s.Workspaces.Get()
	if len(sessions) == 0 || len(workspaces) == 0 {
		return nil
	}
	latest := make(map[string]int, min(len(sessions), len(workspaces)))
	blocked := make(map[string]bool, min(len(sessions), len(workspaces)))
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		role := a.Labels["kaji.bot_role"]
		if role == "studio" || role == "worker" || sessionNeedsInputPtr(a) || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.Status == protocol.SessionStatusError {
			blocked[a.WorkspaceID] = true
		}
		if a.Labels["kaji.project_team"] != team.ID {
			continue
		}
		if priorIdx, ok := latest[a.WorkspaceID]; !ok || a.UpdatedAt.After(sessions[priorIdx].UpdatedAt) {
			latest[a.WorkspaceID] = i
		}
	}
	if len(latest) == 0 {
		return nil
	}
	out := make([]ProjectTeamTask, 0, len(latest))
	for i := range workspaces {
		w := &workspaces[i]
		if w.Archived || w.ProjectID != projectKey {
			continue
		}
		si, ok := latest[w.ID]
		if !ok {
			continue
		}
		a := &sessions[si]
		status := s.EffectiveBoardStatus(*w)
		title := WorkTitle(*w, a.Title)
		out = append(out, ProjectTeamTask{WorkspaceID: w.ID, SessionID: a.ID, Title: title, Handle: a.Labels["kaji.bot_handle"], Status: status, Reviewable: w.BoardCardID == "" && !blocked[w.ID] && status == protocol.BoardInReview})
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b ProjectTeamTask) int { return boardColumnRank(a.Status) - boardColumnRank(b.Status) })
	}
	return out
}
