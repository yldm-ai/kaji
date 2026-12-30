package state

import "testing"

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
