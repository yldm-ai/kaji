//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session whose request names no mode starts in its provider's default one, but a child never gets more authority that way than its caller has.
func TestSessionStartsInTheModeOfItsProvider(t *testing.T) {
	own := &backupProvider{id: "own", modes: []string{"default", "plan", "auto", "full-access"}}
	free := &backupProvider{id: "free", modes: own.modes, defaultMode: "full-access"}
	build := &backupProvider{id: "build", modes: []string{"build", "plan"}, defaultMode: "build"}
	mgr := newBackupManager(t, nil, own, free, build)
	start := func(provider, mode, caller string) protocol.SessionSnapshot {
		t.Helper()
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), CallerSessionID: caller, Config: protocol.SessionConfig{Provider: provider, Mode: mode}})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	for _, c := range []struct{ provider, mode, caller, want string }{
		{"own", "", "", "default"},
		{"free", "", "", "full-access"},
		{"free", "default", "", "default"},
		{"free", "plan", "", "plan"},
		{"build", "", "", "default"},
		{"free", "", "full-access", "full-access"},
		{"free", "", "auto", "auto"},
		{"free", "", "default", "default"},
		{"free", "", "plan", "default"},
		{"own", "", "full-access", "default"},
	} {
		caller := ""
		if c.caller != "" {
			caller = start("free", c.caller, "").ID
		}
		if got := start(c.provider, c.mode, caller).Mode; got != c.want {
			t.Errorf("%s asked for %q by a caller in %q starts in %q, want %q", c.provider, c.mode, c.caller, got, c.want)
		}
	}
	for caller, want := range map[string]string{"default": "default", "plan": "default", "auto": "auto", "full-access": ""} {
		id := start("free", caller, "").ID
		if got := mgr.RemoteChildMode(id, ""); got != want {
			t.Errorf("another host is asked for %q by a caller in %s, want %q", got, caller, want)
		}
		if got := mgr.RemoteChildMode(id, "plan"); got != "plan" {
			t.Errorf("the mode asked for became %q", got)
		}
	}
}
