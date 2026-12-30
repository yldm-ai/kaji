//go:build !js

package server

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// envEdits serializes changes of variables, so two made at the same time both last, also in a .env file that two workspaces share.
var envEdits sync.Mutex

// setWorkspaceEnv gives a workspace the variables of req, or changes only req.Names, in Kaji or with SyncDotEnv in its .env file.
func (d *Daemon) setWorkspaceEnv(req protocol.WorkspaceEnvRequest) (protocol.WorkspaceEnvResponse, error) {
	envEdits.Lock()
	defer envEdits.Unlock()
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err == nil && !ok {
		err = fmt.Errorf("workspace %q not found", req.WorkspaceID)
	}
	if err != nil {
		return protocol.WorkspaceEnvResponse{}, err
	}
	current, inFile, dotEnvPath, readErr := mergeWorkspaceEnvWith(&ws, ws.Cwd, realpath.Plain)
	wanted := req.Env
	if len(req.Names) > 0 {
		wanted = make(map[string]string, len(current)+len(req.Names))
		if req.SyncDotEnv {
			maps.Copy(wanted, current)
		} else {
			maps.Copy(wanted, ws.Env)
		}
		for _, name := range req.Names {
			if value, ok := req.Env[name]; ok {
				wanted[name] = value
			} else {
				delete(wanted, name)
			}
		}
	}
	clean := make(map[string]string, len(wanted))
	for k, v := range wanted {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		// A bad name that is there already must not block every other change.
		if _, known := current[k]; !known && !envNameRe.MatchString(k) {
			return protocol.WorkspaceEnvResponse{}, fmt.Errorf("%q is not a valid variable name: use letters, digits and _, and no digit first", k)
		}
		clean[k] = v
	}
	// brought reports a variable that steers programs and is in clean only because the .env file has it: saving the others does not make it the user's.
	brought := func(k string) bool {
		_, before := ws.Env[k]
		was, inIt := inFile[k]
		return steersPrograms(k) && inIt && was == clean[k] && !before && !slices.Contains(req.Names, k)
	}
	kept := maps.Clone(clean)
	maps.DeleteFunc(kept, func(k, _ string) bool { return brought(k) })
	var dotEnvErr error
	var finalEnv map[string]string
	if ws.Cwd != "" && req.SyncDotEnv {
		if dotEnvErr = readErr; dotEnvErr == nil {
			dotEnvErr = writeDotEnvFile(dotEnvPath, clean)
		}
		// A second copy here would win over later edits of the file, so only what no process takes from the file stays here too: what the user just set, and not what the file brought.
		if dotEnvErr == nil {
			kept = nil
			for k, v := range clean {
				if steersPrograms(k) && !brought(k) {
					if kept == nil {
						kept = map[string]string{}
					}
					kept[k] = v
				}
			}
			finalEnv = clean
		} else {
			maps.DeleteFunc(kept, func(k, v string) bool { cur, ok := inFile[k]; return ok && cur == v })
		}
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.Env = kept })
	if err != nil {
		return protocol.WorkspaceEnvResponse{}, err
	}
	if dotEnvErr != nil {
		return protocol.WorkspaceEnvResponse{}, fmt.Errorf("the variables are saved, but .env is not: %w", dotEnvErr)
	}
	unused := unusedOf(inFile, saved.Env)
	if finalEnv != nil {
		unused = unusedOf(clean, saved.Env)
	} else {
		finalEnv = make(map[string]string, len(inFile)+len(saved.Env))
		maps.Copy(finalEnv, inFile)
		maps.Copy(finalEnv, saved.Env)
	}
	return protocol.WorkspaceEnvResponse{WorkspaceID: saved.ID, Env: finalEnv, DotEnvPath: dotEnvPath, Unused: unused}, nil
}

// mergeWorkspaceEnvInPlace reads a workspace's .env file, as far as place finds it, computes unused keys against ws.Env,
// and overlays ws.Env directly into the parsed .env map to avoid allocating a duplicate map.
func mergeWorkspaceEnvInPlace(ws *protocol.Workspace, cwd string, place realpath.Place) (merged map[string]string, unused []string, dotEnvPath string, dotEnvErr error) {
	if cwd == "" && ws != nil {
		cwd = ws.Cwd
	}
	var dotEnv map[string]string
	if cwd != "" {
		dotEnvPath = filepath.Join(cwd, ".env")
		dotEnv, dotEnvErr = readDotEnvFile(dotEnvPath, place)
	}
	var wsEnv map[string]string
	if ws != nil {
		wsEnv = ws.Env
	}
	unused = unusedOf(dotEnv, wsEnv)
	if dotEnv != nil {
		maps.Copy(dotEnv, wsEnv)
		return dotEnv, unused, dotEnvPath, dotEnvErr
	}
	merged = make(map[string]string, len(wsEnv))
	maps.Copy(merged, wsEnv)
	return merged, unused, dotEnvPath, dotEnvErr
}

// mergeWorkspaceEnvWith merges a workspace's .env file, as far as place finds it, and saved Env overrides in a single disk read and without re-fetching ws from the store.
func mergeWorkspaceEnvWith(ws *protocol.Workspace, cwd string, place realpath.Place) (merged, dotEnv map[string]string, dotEnvPath string, dotEnvErr error) {
	if cwd == "" && ws != nil {
		cwd = ws.Cwd
	}
	if cwd != "" {
		dotEnvPath = filepath.Join(cwd, ".env")
		dotEnv, dotEnvErr = readDotEnvFile(dotEnvPath, place)
	}
	var wsEnv map[string]string
	if ws != nil {
		wsEnv = ws.Env
	}
	merged = make(map[string]string, len(dotEnv)+len(wsEnv))
	maps.Copy(merged, dotEnv)
	maps.Copy(merged, wsEnv)
	return merged, dotEnv, dotEnvPath, dotEnvErr
}

func (d *Daemon) mergedWorkspaceEnv(workspaceID, cwd string) map[string]string {
	var ws *protocol.Workspace
	if workspaceID != "" {
		if found, ok, _ := d.store.GetWorkspace(workspaceID); ok {
			ws = &found
		}
	}
	merged, _, _, _ := mergeWorkspaceEnvWith(ws, cwd, realpath.Plain)
	return merged
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// handleWorkspaceEnvRPC reads and changes the environment variables of a workspace, in Kaji and in its .env file.
func (d *Daemon) handleWorkspaceEnvRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceEnvGetReq:
		var req protocol.WorkspaceEnvRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("workspace %q not found", req.WorkspaceID)
			}
			d.sendSessionReply(client, protocol.MsgWorkspaceEnvGetResp, sm.RequestID, nil, err)
			return true
		}
		merged, unused, dotEnvPath, dotEnvErr := mergeWorkspaceEnvInPlace(&ws, ws.Cwd, d.readableTo(ctx, client))
		dotEnvError := ""
		if dotEnvErr != nil {
			dotEnvError = dotEnvErr.Error()
		}
		d.sendSessionReply(client, protocol.MsgWorkspaceEnvGetResp, sm.RequestID, &protocol.WorkspaceEnvResponse{
			WorkspaceID: ws.ID,
			Env:         merged,
			DotEnvPath:  dotEnvPath,
			DotEnvError: dotEnvError,
			Unused:      unused,
			Secrets:     d.effectiveSecretNames(client, ws.ID),
		}, nil)
		return true

	case protocol.MsgWorkspaceEnvSetReq:
		var req protocol.WorkspaceEnvRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceEnvSetResp, sm.RequestID, nil, err)
			return true
		}
		env, err := d.setWorkspaceEnv(req)
		if err == nil {
			env.Secrets = d.effectiveSecretNames(client, env.WorkspaceID)
		}
		d.sendSessionReply(client, protocol.MsgWorkspaceEnvSetResp, sm.RequestID, env, err)
		return true
	}
	return false
}
