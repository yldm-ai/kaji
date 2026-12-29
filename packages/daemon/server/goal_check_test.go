//go:build unix && !js

package server

import (
	"strconv"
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

// TestGoalCheckHidesASecretThatItsOutputCuts prints more than the end that is kept, which begins in the middle of a secret.
func TestGoalCheckHidesASecretThatItsOutputCuts(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d := startTestDaemon(t, t.TempDir())
	for name, value := range map[string]string{"SHORT_KEY": "k3y-" + strings.Repeat("AbC9", 8), "LONG_KEY": strings.Repeat("Zx81-", 800)} {
		if _, err := d.secrets.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: "ws-1", Name: name, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	snap := protocol.SessionSnapshot{WorkspaceID: "ws-1", Cwd: t.TempDir()}
	for _, name := range []string{"SHORT_KEY", "LONG_KEY"} {
		// The rest of the output leaves room for the last 20 bytes of the secret.
		r := d.runGoalCheck(t.Context(), snap, `printf %s "$`+name+`"; printf "%0`+strconv.Itoa(arenaCheckOutput-20)+`d" 7; test ${#`+name+`} -gt 20 && exit 5`)
		if r.ExitCode != 5 || strings.Trim(r.Output, "0") != "7" {
			t.Fatalf("%s: check %+v", name, r)
		}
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
