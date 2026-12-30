package protocol

import "testing"

func TestValidateProviderAuthRedirectURI(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", ProviderAuthCallbackURI},
		{"kaji://oauth/callback", "kaji://oauth/callback"},
		{"KAJI://OAUTH/callback", "kaji://oauth/callback"},
		{"paseo://oauth/callback", "paseo://oauth/callback"},
		{"http://127.0.0.1:8765/callback", "http://127.0.0.1:8765/callback"},
		{"http://localhost:8976/oauth/callback", "http://localhost:8976/oauth/callback"},
		{"http://[::1]:9000/callback", "http://[::1]:9000/callback"},
	}
	for _, tc := range valid {
		got, err := ValidateProviderAuthRedirectURI(tc.in)
		if err != nil {
			t.Errorf("ValidateProviderAuthRedirectURI(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateProviderAuthRedirectURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"https://evil.example.com/callback",
		"javascript:alert(1)",
		"kaji://session/123",
		"kaji://oauth/callback?extra=1",
		"kaji://oauth/callback#frag",
		"http://example.com:8080/callback",
		"http://127.0.0.1/callback",
		"http://127.0.0.1:8080/other",
		"http://user@127.0.0.1:8080/callback",
	}
	for _, raw := range invalid {
		if got, err := ValidateProviderAuthRedirectURI(raw); err == nil {
			t.Errorf("ValidateProviderAuthRedirectURI(%q) = %q, want error", raw, got)
		}
	}
}

func TestValidProviderAuthID(t *testing.T) {
	for _, id := range ProviderAuthOrder {
		if !ValidProviderAuthID(id) {
			t.Errorf("ValidProviderAuthID(%q) = false, want true", id)
		}
	}
	if ValidProviderAuthID("unknown") || ValidProviderAuthID("") {
		t.Error("expected unknown/empty provider IDs to be rejected")
	}
}
