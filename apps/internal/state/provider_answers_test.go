package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A dialog that waits for a provider or a skill is told when there is no connection to ask over, and when the connection goes away meanwhile. Without that it stays busy.
func TestProviderDialogsAlwaysHearBack(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgProviderRefreshReq, protocol.ProviderSnapshotEntry{Provider: "codex", Label: "Codex"})
	lose := func() {
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
	}
	told := 0
	answerAfter(app, d, protocol.MsgProviderRefreshReq, func() { s.RefreshProviderCatalog("codex", func(error) { told++ }) }, lose)
	if told != 1 {
		t.Errorf("a refresh whose connection went away reported back %d times", told)
	}
	if s.ProviderByID("codex") != nil {
		t.Error("the answer of the connection before changed the providers")
	}

	for what, ask := range map[string]func(done func(error)){
		"a refresh": func(done func(error)) { s.RefreshProviderCatalog("codex", done) },
		"a diagnostic": func(done func(error)) {
			s.LoadProviderDiagnostic("codex", func(_ protocol.ProviderDiagnostic, err error) { done(err) })
		},
		"a check": func(done func(error)) {
			s.CheckProviderUpdate("codex", func(_ protocol.ProviderUpdateCheck, err error) { done(err) })
		},
		"an update": func(done func(error)) {
			s.UpdateProviderCLI("codex", func(_ protocol.ProviderUpdateResult, err error) { done(err) })
		},
		"the catalog": func(done func(error)) { s.LoadACPCatalog(func(_ []protocol.ACPCatalogEntry, err error) { done(err) }) },
		"a preset":    func(done func(error)) { s.AddACPPreset("gemini", done) },
		"a skill": func(done func(error)) {
			s.ResolveSkillProposal(protocol.SessionSkillProposalResolveRequest{SessionID: "session-a"}, done)
		},
	} {
		var got error
		ask(func(err error) { got = err })
		app.Settle()
		if got == nil {
			t.Errorf("%s without a connection says nothing", what)
		}
	}
	// It may be asked for without anyone who waits.
	s.RefreshProviderCatalog("codex", nil)
}
