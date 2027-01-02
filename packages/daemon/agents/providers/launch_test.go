//go:build !js

package providers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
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

	base := childenv.Environ()
	for _, entry := range base {
		if strings.HasPrefix(entry, "KAJI_PASSWORD=") || strings.HasPrefix(entry, "PASEO_PASSWORD=") {
			t.Fatalf("daemon password leaked into childenv.Environ: %q", entry)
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

// Claude Code, Muse and Kaji's own agent build their environment before the launch override is applied, and the daemon's password has to stay out of it there too.
func TestAgentsDoNotGetTheDaemonsPassword(t *testing.T) {
	skipKajiShell(t)
	t.Setenv("KAJI_PASSWORD", "super-secret-daemon-pw")
	t.Setenv("PASEO_PASSWORD", "legacy-secret-daemon-pw")
	check := func(t *testing.T, env string) {
		t.Helper()
		if !strings.Contains(env, "PATH=") {
			t.Fatalf("no environment was seen: %q", env)
		}
		if strings.Contains(env, "secret-daemon-pw") {
			t.Error("the agent sees the daemon's password")
		}
	}
	seen := func(t *testing.T, out string) string {
		t.Helper()
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Run("claude", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "env")
		bin := scriptedAgent(t, "env > '"+out+"'\necho '{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"s\"}'\n")
		p := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
		if _, err := p.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); err != nil {
			t.Fatal(err)
		}
		check(t, seen(t, out))
	})
	t.Run("claude session", func(t *testing.T) {
		bin := scriptedAgent(t, "read -r line\n")
		s, err := NewClaudeProvider(protocol.ProviderUserConf{}).startSession(bin, nil, "a", TurnRequest{SessionID: "a", Cwd: t.TempDir()}, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.cancel)
		check(t, strings.Join(s.cmd.Env, "\n"))
	})
	t.Run("muse", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "env")
		bin := filepath.Join(t.TempDir(), "muse")
		if err := writeProgram(bin, "#!/bin/sh\nenv >'"+out+"'\nexec "+writeHelperWrapper(t, "muse")+" \"$@\"\n"); err != nil {
			t.Fatal(err)
		}
		p := NewMuseProvider(protocol.ProviderUserConf{BinaryPath: bin})
		if _, err := p.ListProviderSessions(t.Context(), "/work/demo"); err != nil {
			t.Fatal(err)
		}
		check(t, seen(t, out))
	})
	t.Run("kaji", func(t *testing.T) {
		srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
			if n == 1 {
				return kajiRuns("env")
			}
			return kajiSays("ok")
		})
		p, _ := kajiTestProvider(t, srv)
		if _, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Mode: "full-access", Background: noBackground{}}, newRecordingSink()); err != nil {
			t.Fatal(err)
		}
		check(t, srv.request(t, 1).text("tool"))
	})
	// An agent in a folder of the PATH needs no other PATH, so nothing else sets its environment.
	t.Run("version", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "env")
		bin := scriptedAgent(t, "env > '"+out+"'\necho 1.2.3\n")
		t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
		if v := readVersion(t.Context(), bin, []string{"--version"}); v != "1.2.3" {
			t.Fatalf("version %q", v)
		}
		check(t, seen(t, out))
	})
	t.Run("version in the background", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "env")
		bin := scriptedAgent(t, "env > '"+out+"'\necho 1.2.3\n")
		t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
		eventually(t, "the version", func() bool { return probeBinaryVersion(t.Context(), bin) == "1.2.3" })
		check(t, seen(t, out))
	})
	t.Run("package manager", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeScript(t, filepath.Join(root, "bin", "npm"), "#!/bin/sh\n")
		cmd, err := (packageSource{manager: "npm", name: "x", root: root}).updateCommand(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		check(t, strings.Join(cmd.Env, "\n"))
	})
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
