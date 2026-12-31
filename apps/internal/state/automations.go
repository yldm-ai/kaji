package state

import (
	"context"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Automations' tabs (AutomationsTab).
const (
	AutomationsSchedules = "schedules"
	AutomationsWorkflows = "workflows"
	AutomationsResults   = "results"
)

// Projects' tabs (ProjectsTab).
const (
	ProjectsTabList     = "projects"
	ProjectsTabCleanup  = "cleanup"
	ProjectsTabArchived = "archived"
)

// OpenAutomations shows Automations on tab.
func (s *AppState) OpenAutomations(tab string) {
	s.AutomationsTab.Set(tab)
	s.ActiveNav.Set(NavAutomations)
}

// OpenProjects shows Projects on tab.
func (s *AppState) OpenProjects(tab string) {
	s.ProjectsTab.Set(tab)
	s.ActiveNav.Set(NavProjects)
}

// WorkspaceSchedules are the schedules still to run that are bound to workspace wsID, by their own workspace or the session they prompt, soonest next run first and those without one last.
func WorkspaceSchedules(schedules []protocol.Schedule, sessions []protocol.SessionSnapshot, wsID string) []protocol.Schedule {
	if wsID == "" || len(schedules) == 0 {
		return nil
	}
	var targets map[string]struct{}
	for i := range schedules {
		sc := &schedules[i]
		if !sc.Completed && sc.WorkspaceID != wsID && sc.TargetSessionID != "" {
			if targets == nil {
				targets = make(map[string]struct{}, min(len(schedules), 16))
			}
			targets[sc.TargetSessionID] = struct{}{}
		}
	}
	var sessionInWS map[string]bool
	if len(targets) > 0 && len(sessions) > 0 {
		for i := range sessions {
			a := &sessions[i]
			if _, want := targets[a.ID]; want {
				if sessionInWS == nil {
					sessionInWS = make(map[string]bool, len(targets))
				}
				sessionInWS[a.ID] = a.WorkspaceID == wsID
			}
		}
	}
	var out []protocol.Schedule
	for i := range schedules {
		sc := &schedules[i]
		if sc.Completed {
			continue
		}
		if sc.WorkspaceID == wsID || (sc.TargetSessionID != "" && sessionInWS[sc.TargetSessionID]) {
			out = append(out, *sc)
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b protocol.Schedule) int {
			switch {
			case a.NextRunAt == nil && b.NextRunAt == nil:
				return 0
			case a.NextRunAt == nil:
				return 1
			case b.NextRunAt == nil:
				return -1
			}
			return a.NextRunAt.Compare(*b.NextRunAt)
		})
	}
	return out
}

// ArchivedWorkspaces are the archived workspaces among all, the most recently archived first: the list the sidebar's Show archived shows, as Projects' Archived tab lists it.
func ArchivedWorkspaces(all []protocol.Workspace) []protocol.Workspace {
	var out []protocol.Workspace
	for _, w := range all {
		if w.Archived {
			out = append(out, w)
		}
	}
	at := func(w protocol.Workspace) time.Time {
		if w.ArchivedAt != nil {
			return *w.ArchivedAt
		}
		return w.UpdatedAt
	}
	slices.SortStableFunc(out, func(a, b protocol.Workspace) int { return at(b).Compare(at(a)) })
	return out
}

// RunScheduleNow starts a run of schedule id at once and loads its runs.
func (s *AppState) RunScheduleNow(id string) {
	s.scheduleCall(func(ctx context.Context, cl *client.Client) error {
		if _, err := cl.RunScheduleOnce(ctx, id); err != nil {
			return err
		}
		s.Scope.Post(func() { s.LoadScheduleRuns(id) })
		return nil
	})
}

// SetSchedulePaused pauses or resumes schedule sc.
func (s *AppState) SetSchedulePaused(sc protocol.Schedule, paused bool) {
	sc.Paused = paused
	s.scheduleCall(func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpdateSchedule(ctx, sc)
		return err
	})
}

// DeleteSchedule deletes schedule id.
func (s *AppState) DeleteSchedule(id string) {
	s.scheduleCall(func(ctx context.Context, cl *client.Client) error {
		if err := cl.DeleteSchedule(ctx, id); err != nil {
			return err
		}
		s.Scope.Post(func() { s.clearScheduleRuns(id) })
		return nil
	})
}

// scheduleCall runs fn against the connected host in the background and refreshes after it, or reports its error.
func (s *AppState) scheduleCall(fn func(ctx context.Context, cl *client.Client) error) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := fn(ctx, cl); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.RefreshAll()
	}()
}
