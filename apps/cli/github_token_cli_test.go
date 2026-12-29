//go:build !js

package main

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The commands for GitHub tokens print data for scripts as all others do.
func TestGitHubTokensAsData(t *testing.T) {
	left := 4999
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgGitHubTokenListReq:   protocol.GitHubTokenListResponse{Tokens: []protocol.GitHubTokenInfo{{ID: "gt-1", Label: "work", Remaining: &left}}},
		protocol.MsgGitHubTokenRemoveReq: protocol.GitHubTokenRemoveResponse{Removed: true},
	})
	if list := cliJSON[[]protocol.GitHubTokenInfo](t, addr, "github-token", "ls"); len(list) != 1 || list[0].ID != "gt-1" || list[0].Remaining == nil || *list[0].Remaining != left {
		t.Errorf("ls = %+v", list)
	}
	if got := cliJSON[map[string]string](t, addr, "github-token", "rm", "gt-1"); got["action"] != "removed" || got["id"] != "gt-1" {
		t.Errorf("rm = %v", got)
	}
	if out, err := runCLI(t, "--host", addr, "github-token", "ls", "-o", "table"); err != nil || !strings.Contains(out, "REMAINING") || !strings.Contains(out, "4999") {
		t.Errorf("ls as a table: %v\n%s", err, out)
	}
}
