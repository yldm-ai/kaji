//go:build !js

package session

import (
	"fmt"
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
	for caller, want := range map[string]string{
		"default":           "default",
		"plan":              "default",
		"auto":              "auto",
		"full-access":       "",
		"bypassPermissions": "",
		"yolo":              "",
		"allowAll":          "",
	} {
		id := start("free", caller, "").ID
		if got := mgr.RemoteChildMode(id, ""); got != want {
			t.Errorf("another host is asked for %q by a caller in %s, want %q", got, caller, want)
		}
		if got := mgr.RemoteChildMode(id, "plan"); got != "plan" {
			t.Errorf("the mode asked for became %q", got)
		}
	}

	// A swarm child whose caller runs in a full-access alias starts in full-access on a full-access provider.
	aliasCaller := start("free", "bypassPermissions", "").ID
	childCfg, _ := mgr.ChildConfig(aliasCaller, protocol.SessionConfig{Provider: "free"})
	if childCfg.Mode != "bypassPermissions" && childCfg.Mode != protocol.SessionModeFullAccess {
		t.Errorf("ChildConfig under alias caller = %q, want full-access/alias", childCfg.Mode)
	}
}

// Somebody may have wanted to approve each step with a command line that is too old to say so.
func TestSessionSaysThatItsModeWasDropped(t *testing.T) {
	modes := []string{"default", "plan", "auto", "full-access"}
	mgr := newBackupManager(t, nil, &backupProvider{id: "own", modes: modes}, &backupProvider{id: "free", modes: modes, defaultMode: "full-access"})
	for _, c := range []struct {
		provider string
		dropped  bool
		notes    int
	}{{"free", true, 1}, {"free", false, 0}, {"own", true, 0}} {
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: c.provider, ModeDropped: c.dropped}})
		if err != nil {
			t.Fatal(err)
		}
		if ag.LastSequence != int64(c.notes) {
			t.Errorf("%s, dropped %v: %d rows, want %d", c.provider, c.dropped, ag.LastSequence, c.notes)
		}
	}
}

// A session with full access goes on after a move in what the new host starts its provider in, never in more.
func TestMovedSessionStartsInTheModeOfItsNewHost(t *testing.T) {
	modes := []string{"default", "plan", "auto", "full-access"}
	mgr := newBackupManager(t, nil, &backupProvider{id: "own", modes: modes}, &backupProvider{id: "free", modes: modes, defaultMode: "full-access"})
	for i, c := range []struct{ provider, mode, want string }{
		{"free", "full-access", "full-access"},
		{"free", "bypassPermissions", "full-access"},
		{"free", "yolo", "full-access"},
		{"free", "allowAll", "full-access"},
		{"own", "full-access", "default"},
		{"free", "default", "default"},
		{"free", "plan", "plan"},
		{"free", "auto", "default"},
		{"free", "", "default"},
	} {
		got, err := mgr.ImportMoved(MovedSession{SessionID: fmt.Sprintf("se-moved-%d", i), Cwd: t.TempDir(), Source: protocol.SessionSnapshot{ID: "se-source", Provider: c.provider, Mode: c.mode}})
		if err != nil || got.Mode != c.want {
			t.Errorf("%s in %q arrives in %q, want %q (%v)", c.provider, c.mode, got.Mode, c.want, err)
		}
	}
}
