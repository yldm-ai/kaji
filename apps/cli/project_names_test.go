//go:build !js

package main

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon can run on Windows while the command runs somewhere else, where a backslash separates nothing.
func TestResetTheNameOfAProjectOnAWindowsHost(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgProjectListReq: []protocol.Project{{ID: "proj-1", Name: "Till", Path: `C:\Users\ann\src\shop`}},
		protocol.MsgProjectRenameReq: scriptedReply(func(req json.RawMessage) (any, error) {
			var rename struct{ ProjectID, Name string }
			if err := json.Unmarshal(req, &rename); err != nil {
				return nil, err
			}
			return protocol.Project{ID: rename.ProjectID, Name: rename.Name}, nil
		}),
	})
	if projects := cliJSON[[]protocol.Project](t, addr, "project", "rename", "proj-1", "--reset"); len(projects) != 1 || projects[0].Name != "shop" {
		t.Fatalf("the name after the reset: %+v", projects)
	}
}
