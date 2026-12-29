//go:build unix && !js

package server

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGoalCheckRunsInTheFolderOfItsSession(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := startTestDaemon(t, t.TempDir())
	snap := protocol.SessionSnapshot{Cwd: t.TempDir()}
	if r := d.runGoalCheck(t.Context(), snap, `echo "in $PWD"; exit 3`); r.ExitCode != 3 || r.Unfinished != "" || !strings.HasSuffix(strings.TrimSpace(r.Output), snap.Cwd) {
		t.Fatalf("check %+v", r)
	}
	snap.Cwd += "-gone"
	if r := d.runGoalCheck(t.Context(), snap, "true"); r.Unfinished != protocol.ArenaCheckNotStarted {
		t.Fatalf("check in a folder that is gone %+v", r)
	}
}

func TestGoalCheckNeedsThePermissionOfATerminal(t *testing.T) {
	hub := &wsClient{authenticated: true, perms: newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermHubExecute})}
	if err := mayCheck(hub, "a goal's"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a client that may only send prompts: %v", err)
	}
	writer := &wsClient{authenticated: true, perms: newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceWrite})}
	if err := mayCheck(writer, "a goal's"); err != nil {
		t.Fatal(err)
	}
}
