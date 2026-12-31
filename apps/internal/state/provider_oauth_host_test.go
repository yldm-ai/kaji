package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The accounts and the sign-ins of a computer do not show on the page of the next one, also when the first one answers late.
func TestAccountsStayWithTheirComputer(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	p := s.ProviderAuth
	gitHub, linear := protocol.ProviderAuthGitHub, protocol.ProviderAuthLinear
	d.reply(protocol.MsgProviderAuthSaveTokenReq, protocol.ProviderAuthSaveTokenResponse{Status: protocol.ProviderAuthStatus{Provider: gitHub, Name: "GitHub", Connected: true, Account: "@octo"}})
	p.upsertStatus(protocol.ProviderAuthStatus{Provider: linear, Name: "Linear", Connected: true})
	p.setError(protocol.ProviderAuthGoogle, "the code expired")
	answerAfter(app, d, protocol.MsgProviderAuthSaveTokenReq, func() { p.SaveToken(gitHub, "token", nil) }, func() {
		s.clearHostChoices()
		s.ActiveHostID.Set("another")
	})
	if p.StatusOf(linear).Connected || p.StatusOf(gitHub).Connected {
		t.Errorf("the next computer shows the accounts %+v", p.Providers.GetUntracked())
	}
	if e := p.Errors.GetUntracked(); len(e) != 0 {
		t.Errorf("the next computer shows the errors %q", e)
	}
	if busy := p.BusyProvider.GetUntracked(); busy != "" {
		t.Errorf("the next computer is busy with %s", busy)
	}
}
