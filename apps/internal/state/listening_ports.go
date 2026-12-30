package state

import (
	"context"
	"time"
)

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
		s.Scope.Post(func() { s.ListeningPorts.Set(list) })
	}()
}
