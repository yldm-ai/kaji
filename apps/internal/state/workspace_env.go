package state

import (
	"context"
	"maps"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RefreshWorkspaceEnv fetches the active workspace's merged .env key-value pairs.
func (s *AppState) RefreshWorkspaceEnv(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resp, err := cl.GetWorkspaceEnv(ctx, workspaceID)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.SelectedWorkspaceID.GetUntracked() == workspaceID {
				if resp.Env == nil {
					resp.Env = map[string]string{}
				}
				s.WorkspaceEnv.Set(resp.Env)
				s.WorkspaceEnvPath.Set(resp.DotEnvPath)
				s.WorkspaceEnvUnused.Set(resp.Unused)
				s.WorkspaceSecrets.Set(resp.Secrets)
			}
		})
	}()
}

// SaveWorkspaceEnv gives the workspace's variable key a value, or removes it when value is nil. It keeps the variables in Kaji, or writes them to the .env file with syncDotEnv. failed, when set, runs if that did not work.
func (s *AppState) SaveWorkspaceEnv(ws protocol.Workspace, key string, value *string, syncDotEnv bool, failed func()) {
	if ws.ID == "" {
		return
	}
	refused := func(why string) {
		if failed != nil {
			failed()
		}
		s.NotifyError(why)
	}
	cl := s.Client()
	if cl == nil {
		refused(locales.DaemonNotConnected(s.Scope))
		return
	}
	env := map[string]string{}
	maps.Copy(env, ws.Env)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if syncDotEnv {
			// An older daemon replaces the file, so start from what it holds now, not from what the pane last showed.
			cur, err := cl.GetWorkspaceEnv(ctx, ws.ID)
			if err != nil {
				s.Scope.Post(func() { refused(err.Error()) })
				return
			}
			clear(env)
			maps.Copy(env, cur.Env)
		}
		if value != nil {
			env[key] = *value
		} else {
			delete(env, key)
		}
		resp, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{
			WorkspaceID: ws.ID,
			Env:         env,
			SyncDotEnv:  syncDotEnv,
			Names:       []string{key},
		})
		if err != nil {
			s.Scope.Post(func() { refused(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			if s.SelectedWorkspaceID.GetUntracked() == ws.ID {
				if resp.Env == nil {
					resp.Env = map[string]string{}
				}
				s.WorkspaceEnv.Set(resp.Env)
				s.WorkspaceEnvPath.Set(resp.DotEnvPath)
				s.WorkspaceEnvUnused.Set(resp.Unused)
				s.WorkspaceSecrets.Set(resp.Secrets)
			}
			s.NotifyInfo(locales.WorkspaceEnvSaved(s.Scope))
		})
	}()
}
