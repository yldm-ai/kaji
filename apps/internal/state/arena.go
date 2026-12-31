package state

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func arenaReceipt(host, workspace string) string { return fmt.Sprintf("%q/%q", host, workspace) }

func (s *AppState) PendingArena(workspace string) (protocol.ArenaLaunchRequest, bool) {
	key := arenaReceipt(s.ActiveHostID.GetUntracked(), workspace)
	req, ok := s.Home.dispatches.GetUntracked().Arenas[key]
	return req, ok
}

func (s *AppState) reserveArena(req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchRequest, bool) {
	h := s.Home
	key := arenaReceipt(s.ActiveHostID.GetUntracked(), req.BaseWorkspaceID)
	b := h.dispatches.GetUntracked().copy()
	if prev, ok := b.Arenas[key]; ok {
		if h.Running(prev.IdempotencyKey) {
			return prev, false
		}
		if prev.Prompt == req.Prompt && prev.Check == req.Check && slices.Equal(prev.Slots, req.Slots) {
			return prev, true
		}
	}
	req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	req.Rules = s.taskRules(s.projectForTask(req.BaseWorkspaceID, req.Cwd))
	b.Arenas[key] = req
	return req, h.save(b)
}

// LaunchArena uses the same key after a partial launch or lost response. A late reply may update its own workspaces but cannot dismiss a newer draft.
func (s *AppState) LaunchArena(req protocol.ArenaLaunchRequest, finish func() bool) {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if !cl.ServerInfo().Features.IdempotentArena {
		s.NotifyError(locales.DaemonUpdateIncompatible(s.Scope))
		return
	}
	host := s.ActiveHostID.GetUntracked()
	req, ok := s.reserveArena(req)
	if !ok {
		return
	}
	active := maps.Clone(s.Home.running.GetUntracked())
	active[req.IdempotencyKey] = true
	s.Home.running.Set(active)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), creationTimeout*time.Duration(len(req.Slots)))
		defer cancel()
		resp, err := cl.LaunchArena(ctx, req)
		s.Scope.Post(func() {
			active := maps.Clone(s.Home.running.GetUntracked())
			delete(active, req.IdempotencyKey)
			s.Home.running.Set(active)
			same := host == s.ActiveHostID.GetUntracked() && s.Client() == cl
			if err != nil {
				if same {
					s.NotifyError(err.Error())
				}
				return
			}
			complete := len(resp.Failures) == 0 && len(resp.Lanes) == len(req.Slots)
			if complete {
				b := s.Home.dispatches.GetUntracked().copy()
				delete(b.Arenas, arenaReceipt(host, req.BaseWorkspaceID))
				s.Home.save(b)
			}
			if !same {
				return
			}
			if !complete {
				for _, failure := range resp.Failures {
					s.NotifyError(failure.Label + " · " + failure.Error)
				}
			}
			if len(resp.Lanes) > 0 {
				s.applyArenaLaunch(resp, complete && finish())
			}
			s.RefreshAll()
		})
	}()
}

// applyArenaLaunch lists the lanes of a launched arena and, when open, shows them in Fleet's lanes view.
func (s *AppState) applyArenaLaunch(resp protocol.ArenaLaunchResponse, open bool) {
	for _, lane := range resp.Lanes {
		s.upsertWorkspace(lane.Workspace)
		if lane.Session != nil {
			s.upsertSession(*lane.Session)
		}
	}
	if open {
		s.ActiveNav.Set(NavFleet)
		s.FleetViewMode.Set("lanes")
	}
	s.NotifyInfo(locales.ArenaLaunched(s.Scope, len(resp.Lanes)))
}

// AdoptArenaWinner merges the winning worktree branch back into the base repository and archives losing lanes.
func (s *AppState) AdoptArenaWinner(winnerWorkspaceID string, archiveLosers bool) {
	cl := s.askedClient()
	if cl == nil || winnerWorkspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := cl.AdoptArenaWinner(ctx, winnerWorkspaceID, archiveLosers)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.NotifyInfo(resp.Message)
		})
		s.RefreshAll()
	}()
}

// CheckArenaLane runs an arena lane's check again; the workspace shows the outcome.
func (s *AppState) CheckArenaLane(workspaceID string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.RunArenaCheck(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// LoadArenaStandings asks the host how the agents did in its decided arenas.
func (s *AppState) LoadArenaStandings() {
	cl := s.Client()
	if cl == nil || !cl.ServerInfo().Features.ArenaChecks {
		s.ArenaStandings.Set(nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := cl.ArenaStandings(ctx, "")
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.ArenaStandings.Set(list)
		})
	}()
}

// ArenaStanding is how the model did in the host's decided arenas; ok is false for one that never entered.
func (s *AppState) ArenaStanding(provider, model string) (st protocol.ArenaStanding, ok bool) {
	for _, st := range s.ArenaStandings.Get() {
		if st.Provider == provider && st.Model == model {
			return st, true
		}
	}
	return protocol.ArenaStanding{}, false
}

// LastArenaCheck is the check of the latest arena in the project of a workspace, which the next one there probably wants too.
func (s *AppState) LastArenaCheck(workspaceID string) string {
	list := s.Workspaces.GetUntracked()
	project := ""
	for _, ws := range list {
		if ws.ID == workspaceID {
			project = ws.ProjectID
		}
	}
	check, at := "", time.Time{}
	for _, ws := range list {
		if project != "" && ws.ProjectID == project && ws.ArenaCheck != nil && ws.CreatedAt.After(at) {
			check, at = ws.ArenaCheck.Command, ws.CreatedAt
		}
	}
	return check
}
