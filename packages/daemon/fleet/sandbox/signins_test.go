//go:build !js

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSignIns(t *testing.T) {
	for _, tc := range []struct {
		name, file, text string
		found            bool
	}{
		{"claude subscription", ".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"x"}}`, true},
		{"claude profile", ".claude-work/.credentials.json", `{"claudeAiOauth":{"accessToken":"x"}}`, true},
		{"claude signed out", ".claude/.credentials.json", `{"claudeAiOauth":null}`, false},
		{"codex subscription", ".codex/auth.json", `{"OPENAI_API_KEY":null,"tokens":{"refresh_token":"x"}}`, true},
		{"codex key", ".codex/auth.json", `{"OPENAI_API_KEY":"sk","tokens":null}`, false},
		{"google account", ".gemini/oauth_creds.json", `{"refresh_token":"x"}`, true},
		{"antigravity", ".gemini/antigravity-cli/antigravity-oauth-token", `{"token":{"refresh_token":"x"}}`, true},
		{"antigravity unified", ".gemini/antigravity-cli/antigravity-oauth-token-unified", `{"token":{"refresh_token":"x"}}`, true},
		{"antigravity signed out", ".gemini/antigravity-cli/antigravity-oauth-token", "", false},
		{"antigravity key", ".gemini/antigravity-cli/cache/acp-auth-state.json", `{"method":"gemini-api-key"}`, false},
		{"antigravity profile token", ".antigravity-work/antigravity-cli/antigravity-oauth-token", "opaque-token", true},
		{"antigravity profile unified session", ".antigravity-work/antigravity-cli/antigravity-oauth-token-unified-session", "opaque-session", true},
		{"antigravity profile oauth creds", ".antigravity-work/oauth_creds.json", `{"refresh_token":"x"}`, true},
		{"antigravity empty token", ".antigravity-empty/antigravity-cli/antigravity-oauth-token", "   \n", false},
		{"opencode subscription", ".local/share/opencode/auth.json", `{"everyapi":{"type":"api"},"anthropic":{"type":"oauth"}}`, true},
		{"opencode key", ".local/share/opencode/auth.json", `{"everyapi":{"type":"api"}}`, false},
		{"grok account", ".grok/auth.json", `{"https://auth.x.ai::1":{"key":"x","auth_mode":"oidc"}}`, true},
		{"grok further account", ".grok-work/auth.json", `{"https://auth.x.ai::1":{"key":"x","auth_mode":"oidc"}}`, true},
		{"grok signed out", ".grok/auth.json", `{}`, false},
		{"grok through everyapi", ".config/everyapi/grok-home/auth.json", `{"a":{"key":"x","auth_mode":"oidc"}}`, false},
		{"broken file", ".codex/auth.json", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME", "ANTIGRAVITY_GEMINI_DIR", "CLAUDE_CODE_OAUTH_TOKEN"} {
				t.Setenv(name, "")
			}
			home := t.TempDir()
			file := filepath.Join(home, tc.file)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := SignIns(home); slices.Contains(got, file) != tc.found || len(got) > 1 {
				t.Errorf("found %v", got)
			}
		})
	}
	t.Run("antigravity dir in environment", func(t *testing.T) {
		dir := t.TempDir()
		token := filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token")
		if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(token, []byte("secret-token"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ANTIGRAVITY_GEMINI_DIR", dir)
		if got := SignIns(t.TempDir()); !slices.Contains(got, token) {
			t.Errorf("found %v, want %s", got, token)
		}
	})
	t.Run("token in the environment", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "x")
		if got := SignIns(t.TempDir()); !slices.Contains(got, "$CLAUDE_CODE_OAUTH_TOKEN") {
			t.Errorf("found %v", got)
		}
	})
}
