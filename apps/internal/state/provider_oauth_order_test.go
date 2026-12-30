package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What arrives late from the daemon does not undo what the user has seen since.
func TestALateListKeepsTheCodeOfASignIn(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	p := newProviderAuthState(cx, &AppState{})
	before := p.changesNow()
	code := protocol.GitHubDeviceCode{UserCode: "KAJI-1234"}
	p.ApplyChanged(protocol.ProviderAuthChangedEvent{Status: protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthGitHub, Pending: true, Device: &code}})
	p.adopt([]protocol.ProviderAuthStatus{{Provider: protocol.ProviderAuthGitHub}, {Provider: protocol.ProviderAuthLinear, Connected: true}}, before)
	if st := p.StatusOf(protocol.ProviderAuthGitHub); st.Device == nil {
		t.Error("the list took the code away")
	}
	if st := p.StatusOf(protocol.ProviderAuthLinear); !st.Connected {
		t.Error("the list was not adopted for the others")
	}
}
