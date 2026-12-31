package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParseOAuthCallbackLink(t *testing.T) {
	link, ok := ParseOAuthCallbackLink("kaji://oauth/callback?provider=cloudflare&state=st-123&code=cd-456")
	if !ok || link == nil {
		t.Fatal("expected valid kaji://oauth/callback link")
	}
	if link.Provider != "cloudflare" || link.State != "st-123" || link.Code != "cd-456" {
		t.Fatalf("unexpected parsed link: %+v", link)
	}

	errLink, ok := ParseOAuthCallbackLink("paseo://oauth/callback?state=st-9&error=access_denied&error_description=User+canceled")
	if !ok || errLink == nil {
		t.Fatal("expected error callback link to parse")
	}
	if errLink.Error != "access_denied" || errLink.ErrorDescription != "User canceled" {
		t.Fatalf("unexpected parsed error link: %+v", errLink)
	}

	for _, other := range []string{
		"kaji://session/abc",
		"kaji://pair?code=123",
		"https://kaji.dev/oauth/callback?code=1",
		"kaji://oauth/other?code=1",
	} {
		if got, ok := ParseOAuthCallbackLink(other); ok || got != nil {
			t.Errorf("ParseOAuthCallbackLink(%q) = (%+v, %v), want (nil, false)", other, got, ok)
		}
	}
}

// What Kaji itself says about a sign-in, a pull request and a side chat is in the language of the user.
func TestSignInMessagesAreInTheLanguageOfTheUser(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetLocale("ja")
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	})
	m := locales.In("ja")
	shown := func(want string) {
		t.Helper()
		app.Settle()
		if app.Find("text:"+want) == nil {
			t.Errorf("%q is not shown", want)
		}
	}
	s.ProviderAuth.sayConnected(protocol.ProviderAuthStatus{Name: "GitHub", Account: "@octo"})
	shown(m.ProviderAuthNowConnectedAs("GitHub", "@octo"))
	s.Toasts.DismissAll()
	s.ProviderAuth.sayConnected(protocol.ProviderAuthStatus{Name: "Cloudflare"})
	shown(m.ProviderAuthNowConnected("Cloudflare"))
	s.Toasts.DismissAll()

	for what, ask := range map[string]func(string, func(error)){
		"a sign-in": func(id string, done func(error)) { s.ProviderAuth.StartOAuth(id, "", done) },
		"a token":   func(id string, done func(error)) { s.ProviderAuth.SaveToken(id, "token", done) },
	} {
		var got error
		ask(protocol.ProviderAuthCloudflare, func(err error) { got = err })
		if want := m.ProviderAuthOfflineHint(); got == nil || got.Error() != want || s.ProviderAuth.Errors.GetUntracked()[protocol.ProviderAuthCloudflare] != want {
			t.Errorf("%s without a computer says %v, want %q", what, got, want)
		}
	}
	if err := s.AddHostFromPairing(" ", ""); err == nil || err.Error() != m.PairingBadLink() {
		t.Errorf("an empty link says %v", err)
	}
	s.TestProxy(func(got ProxyOutcome) {
		if got.Text != m.DaemonNotConnected() {
			t.Errorf("the test of a proxy says %q", got.Text)
		}
	})
	s.StartSideChat("se-1", "why?", nil)
	shown(m.DaemonNotConnected())
}
