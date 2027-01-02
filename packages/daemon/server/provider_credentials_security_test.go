//go:build !js

package server

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRedactDiagnosticMasksJSONAndKnownSecrets(t *testing.T) {
	raw := `{"access_token":"tok_abc123456","api_key":"sk-ant-api03-1234567890abcdef1234567890","refresh_token":"ref_xyz987654"}`
	got := redactDiagnostic(raw)
	for _, secret := range []string{"tok_abc123456", "sk-ant-api03-1234567890abcdef1234567890", "ref_xyz987654"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redactDiagnostic leaked %q in %q", secret, got)
		}
	}
}

func TestRedactDiagnosticMasksNamesWithAPrefix(t *testing.T) {
	for _, line := range []string{"KAJI_PASSWORD=hunter2", "CLOUDFLARE_API_TOKEN=hunter2", "db_password: hunter2", "sessionToken=hunter2", `{"CF_API_TOKEN":"hunter2"}`, `{'password': 'hunter2'}`, `msg="reply {\"access_token\":\"hunter2\",\"n\":1}"`, `{\\\"client_secret\\\": \\\"hunter2\\\"}`, "Authorization: Bearer hunter2", "authorization=Basic hunter2", "Authorization: token hunter2", "map[Authorization:[Bearer hunter2]]", `msg="{\"password\":\"ab\\\\c hunter2\"}"`, `msg="{\"password\":\"a\\\"b hunter2\"}"`} {
		if got := redactDiagnostic(line); strings.Contains(got, "hunter2") {
			t.Errorf("redactDiagnostic(%q) = %q", line, got)
		}
	}
}

func TestValidateMcpSignInRedirectRejectsUserinfoQueryFragment(t *testing.T) {
	for _, bad := range []string{
		"http://user:pass@127.0.0.1:8080/cb",
		"http://127.0.0.1:8080/cb?extra=1",
		"http://127.0.0.1:8080/cb#frag",
		"http://example.com:8080/cb",
		"http://127.0.0.1/cb",
		"https://127.0.0.1:8080/cb",
	} {
		if validMcpSignInRedirect(bad) {
			t.Errorf("validMcpSignInRedirect(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{
		"http://127.0.0.1:8080/cb",
		"http://localhost:8080/cb",
	} {
		if !validMcpSignInRedirect(good) {
			t.Errorf("validMcpSignInRedirect(%q) = false, want true", good)
		}
	}
}

func TestNonSubscriptionProfileDetection(t *testing.T) {
	if !nonSubscriptionProfile(protocol.EveryAPIClaudeProviderID, protocol.ProviderUserConf{}) {
		t.Fatal("everyapi-claude must be treated as non-subscription")
	}
	if !nonSubscriptionProfile(protocol.MagpieClaudeProviderID, protocol.ProviderUserConf{}) {
		t.Fatal("magpie-claude must be treated as non-subscription")
	}
	if !nonSubscriptionProfile("claude-apikey", protocol.ProviderUserConf{Extends: "claude", Env: map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"}}) {
		t.Fatal("API-key profile must be treated as non-subscription")
	}
	if nonSubscriptionProfile("claude-sub", protocol.ProviderUserConf{Extends: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/tmp/claude-sub"}}) {
		t.Fatal("subscription profile with CLAUDE_CONFIG_DIR must not be treated as non-subscription")
	}
	if nonSubscriptionProfile("claude", protocol.ProviderUserConf{}) {
		t.Fatal("default claude must not be treated as non-subscription")
	}
}
