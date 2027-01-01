//go:build !js

package providers

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestApplyLaunchWrapAndEnv(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	cmd := exec.Command("sh", "-c", `printf '%s|%s' "$PLUGIN_ENV" "$WRAPPED"`)
	applyLaunch(cmd, TurnRequest{LaunchEnv: map[string]string{"PLUGIN_ENV": "on"}, Wrap: []string{"/usr/bin/env", "WRAPPED=yes"}})
	if cmd.Path != "/usr/bin/env" || cmd.Args[0] != "/usr/bin/env" || !strings.HasSuffix(cmd.Args[2], "sh") {
		t.Fatalf("wrap not applied: path=%s args=%v", cmd.Path, cmd.Args)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run wrapped command: %v", err)
	}
	if string(out) != "on|yes" {
		t.Fatalf("unexpected output %q", out)
	}

	plain := exec.Command("sh", "-c", "true")
	applyLaunch(plain, TurnRequest{})
	if plain.Env != nil || len(plain.Args) != 3 {
		t.Fatalf("a turn without plugin launch state must leave the command alone: %+v", plain.Args)
	}
	if !SupportsLaunchWrap(NewClaudeProvider(protocol.ProviderUserConf{})) || SupportsLaunchWrap(NewMockProvider()) {
		t.Fatal("unexpected launch wrap support")
	}
}

func TestBaseSubprocessEnvStripsPasswordsAndDedupesOverrides(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "super-secret-daemon-pw")
	t.Setenv("PASEO_PASSWORD", "legacy-secret-daemon-pw")
	t.Setenv("CODEX_HOME", "/host/codex")

	base := baseSubprocessEnv()
	for _, entry := range base {
		if strings.HasPrefix(entry, "KAJI_PASSWORD=") || strings.HasPrefix(entry, "PASEO_PASSWORD=") {
			t.Fatalf("daemon password leaked into baseSubprocessEnv: %q", entry)
		}
	}

	env := (LaunchOverride{Env: map[string]string{"CODEX_HOME": "/override/codex"}}).environ(nil)
	matches := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "CODEX_HOME=") {
			matches++
			if entry != "CODEX_HOME=/override/codex" {
				t.Fatalf("unexpected CODEX_HOME entry: %q", entry)
			}
		}
		if strings.HasPrefix(entry, "KAJI_PASSWORD=") || strings.HasPrefix(entry, "PASEO_PASSWORD=") {
			t.Fatalf("daemon password leaked into LaunchOverride.environ: %q", entry)
		}
	}
	if matches != 1 {
		t.Fatalf("expected deduplicated CODEX_HOME count 1, got %d", matches)
	}
}

func TestIsSignInErrorNil(t *testing.T) {
	if IsSignInError(nil) {
		t.Fatal("IsSignInError(nil) must return false")
	}
}

func TestKajiServiceKeyHashesSecrets(t *testing.T) {
	svc := kajiService{
		baseURL: "https://api.example.com/v1",
		apiKey:  "sk-plaintext-secret-must-not-appear",
		headers: map[string]string{"X-Api-Key": "hdr-plaintext-secret-must-not-appear"},
	}
	k := svc.key()
	if strings.Contains(k, "sk-plaintext-secret") || strings.Contains(k, "hdr-plaintext-secret") {
		t.Fatalf("kajiService.key() leaked plaintext secret: %q", k)
	}
	if len(k) != 64 {
		t.Fatalf("expected sha256 hex key of length 64, got %d (%q)", len(k), k)
	}
}
