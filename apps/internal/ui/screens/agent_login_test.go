//go:build !js && !windows

package screens

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLeavingASignInCheckFreesTheButtons takes the sign-in away while the agent's own command is asked about the account, as happens when the host looks for the agent again.
func TestLeavingASignInCheckFreesTheButtons(t *testing.T) {
	bin, gate := t.TempDir(), filepath.Join(t.TempDir(), "go")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nwhile [ ! -e '"+gate+"' ]; do sleep 0.05; done\necho 'Logged in using ChatGPT'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var shown, busy *core.Signal[bool]
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgProvidersListReq, []protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, BinaryPath: filepath.Join(bin, "codex")}})
	}, func(cx *core.Scope, app *state.AppState) core.Node {
		shown, busy = core.NewSignal(cx, false), core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node {
			return AgentLogin(cx, app, *app.ProviderByID("codex"), busy.Set, busy.Get, func() {}, func() {})
		}}
	})
	r.Post(func() { shown.Set(true) })
	r.WaitFor("id:onboarding-agent-auth-status", 5*time.Second)
	r.Press("id:onboarding-agent-auth-status")
	r.Settle()
	if !busy.GetUntracked() {
		t.Fatal("the check does not keep the buttons busy")
	}
	r.Post(func() { shown.Set(false) })
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.WaitUntil(5*time.Second, func() bool { return r.State.SignInOf("codex") == state.SignedIn })
	r.Settle()
	if busy.GetUntracked() {
		t.Error("the buttons stay busy after the sign-in is gone")
	}
}
