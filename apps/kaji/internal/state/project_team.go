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
	if team.ProjectKey() == "" || team.ID == "" {
		return nil
	}
	latest := map[string]protocol.SessionSnapshot{}
	blocked := map[string]bool{}
	for _, a := range s.Sessions.Get() {
		if a.Archived {
			continue
		}
		if a.Labels["kaji.bot_role"] == "studio" || a.Labels["kaji.bot_role"] == "worker" || protocol.SessionNeedsInput(a) || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.Status == protocol.SessionStatusError {
			blocked[a.WorkspaceID] = true
		}
		if a.Labels["kaji.project_team"] != team.ID {
			continue
		}
		if prior, ok := latest[a.WorkspaceID]; !ok || a.UpdatedAt.After(prior.UpdatedAt) {
			latest[a.WorkspaceID] = a
		}
	}
	var out []ProjectTeamTask
	for _, w := range s.Workspaces.Get() {
		a, ok := latest[w.ID]
		if !ok || w.Archived || w.ProjectID != team.ProjectKey() {
			continue
		}
		status := s.EffectiveBoardStatus(w)
		title := w.Title
		if title == "" {
			title = a.Title
		}
		out = append(out, ProjectTeamTask{WorkspaceID: w.ID, SessionID: a.ID, Title: title, Handle: a.Labels["kaji.bot_handle"], Status: status, Reviewable: w.BoardCardID == "" && !blocked[w.ID] && status == protocol.BoardInReview})
	}
	slices.SortStableFunc(out, func(a, b ProjectTeamTask) int { return boardColumnRank(a.Status) - boardColumnRank(b.Status) })
	return out
}
