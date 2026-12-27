//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestImportedSessionIsNotOfferedAgain(t *testing.T) {
	mgr, _ := newRetryManager(t, 0, retryTry{say: "ok"})
	list := func() []protocol.ProviderSessionSummary {
		return mgr.WithoutHeldSessions([]protocol.ProviderSessionSummary{{Provider: "limit-test", ProviderSessionID: "past-1"}, {Provider: "limit-test", ProviderSessionID: "past-2"}, {Provider: "other", ProviderSessionID: "past-1"}})
	}
	if got := list(); len(got) != 3 {
		t.Fatalf("before the import: %+v", got)
	}
	createLimitSession(t, mgr, protocol.CreateSessionRequest{ResumeFrom: &protocol.SessionPersistenceHandle{Provider: "limit-test", ProviderSessionID: "past-1"}})
	if got := list(); len(got) != 2 || got[0].ProviderSessionID != "past-2" || got[1].Provider != "other" {
		t.Errorf("after the import: %+v", got)
	}
}
