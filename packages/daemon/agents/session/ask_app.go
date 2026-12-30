//go:build !js

package session

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnCheck is how often a question for an app looks whether its turn is over.
const turnCheck = time.Second

// AskApp asks the user whether session sessionID may use app on this computer. Only the user answers: no mode of the session, no earlier answer about a tool and no plugin does.
func (m *Manager) AskApp(ctx context.Context, sessionID string, app protocol.ComputerApp) (protocol.PermissionDecision, error) {
	la, err := m.liveSession(sessionID)
	if err != nil {
		return protocol.PermissionDeny, err
	}
	use := "Use " + app.Name + " on this computer"
	req := protocol.SessionPermissionRequest{ID: "perm-" + uuid.NewString()[:8], SessionID: sessionID, ToolName: app.Name, Title: use, Description: use, CreatedAt: time.Now().UTC(), App: &app}
	// The tool call comes in over HTTP and may outlive the turn it belongs to, which takes the card away.
	asking, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		tick := time.NewTicker(turnCheck)
		defer tick.Stop()
		for {
			select {
			case <-asking.Done():
				return
			case <-tick.C:
				if m.permissionDropped(la, req.ID) {
					stop()
					return
				}
			}
		}
	}()
	resp, err := m.askPermission(asking, la, req)
	if err != nil && ctx.Err() == nil {
		return protocol.PermissionDeny, errors.New("the turn ended before the user answered")
	}
	return resp.Decision, err
}

// permissionDropped reports whether nobody can answer permission id any more although it waits for an answer.
func (m *Manager) permissionDropped(la *liveSession, id string) bool {
	la.mu.Lock()
	defer la.mu.Unlock()
	if _, waits := la.permWaiters[id]; !waits {
		return false
	}
	for i := range la.snap.PendingPermissions {
		if la.snap.PendingPermissions[i].ID == id {
			return false
		}
	}
	return true
}
