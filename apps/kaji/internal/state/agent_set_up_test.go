package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAgentsToSetUp(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	entry := func(id string, status protocol.ProviderStatus) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: status}
	}
	missing := []protocol.ProviderSnapshotEntry{entry("demo", protocol.ProviderStatusReady), entry("claude", protocol.ProviderStatusUnavailable), entry("codex", protocol.ProviderStatusUnavailable), entry(protocol.KajiAgentProviderID, protocol.ProviderStatusUnavailable)}
	s := &AppState{Scope: cx, Providers: core.NewSignalFunc(cx, missing, nil), ConnStatus: core.NewSignal(cx, "connected"), ServerInfo: core.NewSignalFunc(cx, protocol.ServerInfoPayload{}, nil)}
	order := func() []string {
		var ids []string
		for _, p := range s.AgentsToSetUp() {
			ids = append(ids, p.Provider)
		}
		return ids
	}
	if got := order(); !slices.Equal(got, []string{protocol.KajiAgentProviderID, "claude", "codex", "demo"}) {
		t.Errorf("with nothing installed the order is %v", got)
	}
	installed := slices.Clone(missing)
	installed[2].Status = protocol.ProviderStatusReady
	s.Providers.Set(installed)
	if got := order(); !slices.Equal(got, []string{"codex", protocol.KajiAgentProviderID, "claude", "demo"}) {
		t.Errorf("with Codex installed the order is %v", got)
	}
	if s.NoAgentReady() {
		t.Error("Codex is ready, yet no agent is said to be")
	}
}
