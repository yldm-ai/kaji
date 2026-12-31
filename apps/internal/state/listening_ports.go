package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// FollowListeningPorts reads the ports while shown says that the view of cx lists them, again for each connection and for each workspace, whose own come first.
func (s *AppState) FollowListeningPorts(cx *core.Scope, shown func() bool) {
	cx.Effect(func() {
		if shown() && s.ConnStatus.Get() == "connected" {
			s.SelectedWorkspaceID.Get()
			cx.Untrack(s.RefreshListeningPorts)
		}
	})
}

// RefreshListeningPorts scans active TCP listeners on the connected host.
func (s *AppState) RefreshListeningPorts() {
	cl := s.Client()
	if cl == nil {
		return
	}
	wsID := s.SelectedWorkspaceID.GetUntracked()
	cwd := ""
	if ws := s.SelectedWorkspace(); ws != nil {
		cwd = ws.Cwd
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.ListListeningPorts(ctx, wsID, cwd)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() == cl && s.SelectedWorkspaceID.GetUntracked() == wsID {
				s.ListeningPorts.Set(list)
			}
		})
	}()
}
