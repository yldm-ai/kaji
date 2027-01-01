//go:build !js

package usage

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.358 asks for this item when CLAUDE_CONFIG_DIR is the folder below.
func TestClaudeKeychainServiceOfAnAccount(t *testing.T) {
	for dir, want := range map[string]string{"": "Claude Code-credentials", "/tmp/alma3/kc/acct": "Claude Code-credentials-bb55033e"} {
		if got := claudeKeychainService(dir); got != want {
			t.Errorf("keychain item for %q = %q, want %q", dir, got, want)
		}
	}
}

func TestQuotaOfEachAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used := map[string]string{"Bearer home": "10", "Bearer work": "80"}[r.Header.Get("Authorization")]
		if used == "" {
			http.Error(w, "unknown account", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":` + used + `,"limit_window_seconds":18000,"reset_at":4102444800}}}`))
	}))
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("OPENAI_API_KEY", "key")
	for dir, token := range map[string]string{"codex": "home", "codex-work": "work", "codex-new": ""} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if token == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(home, dir, "auth.json"), []byte(`{"tokens":{"access_token":"`+token+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService(nil)
	svc.endpoints.Codex = srv.URL
	svc.SetPluginFilter(func(id string) bool { return strings.HasPrefix(id, "codex-") })
	svc.SetAccounts(func() []Account {
		return []Account{
			{Provider: "codex-new", Agent: "codex", Label: "Codex · New", Dir: filepath.Join(home, "codex-new")},
			{Provider: "codex-work", Agent: "codex", Label: "Codex · Work", Dir: filepath.Join(home, "codex-work")},
		}
	})
	got := map[string]float64{}
	for _, s := range svc.Snapshot(context.Background(), true) {
		got[s.Provider] = s.UsedPercent
		if signedIn := s.Provider != "codex-new"; signedIn != (s.Status == "ok") {
			t.Errorf("%s is %s: %s", s.Provider, s.Status, s.Error)
		}
	}
	if len(got) != 3 || got["codex"] != 10 || got["codex-work"] != 80 {
		t.Errorf("used = %v, want 10 for the default account and 80 for the other", got)
	}
	// What a session on an account observes belongs to that account.
	if snap, ok := svc.Observe(Observation{Provider: "codex-work", Plan: "pro"}); ok && snap.Provider != "codex-work" {
		t.Errorf("observed for %s", snap.Provider)
	}
}

func TestClaudeMultiAccountReadsAccountDirCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used := map[string]string{"Bearer claude-home": "15", "Bearer claude-work": "75"}[r.Header.Get("Authorization")]
		if used == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":` + used + `,"resets_at":"2099-01-01T00:00:00Z"}}`))
	}))
	defer srv.Close()

	home := t.TempDir()
	homeDir := filepath.Join(home, "claude-home")
	workDir := filepath.Join(home, "claude-work")
	t.Setenv("CLAUDE_CONFIG_DIR", homeDir)
	for dir, tok := range map[string]string{homeDir: "claude-home", workDir: "claude-work"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"`+tok+`","subscriptionType":"max"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	svc := NewService(nil)
	svc.endpoints.Claude = srv.URL
	svc.SetAccounts(func() []Account {
		return []Account{
			{Provider: "claude-work", Agent: "claude", Label: "Claude · Work", Dir: workDir},
		}
	})
	got := map[string]float64{}
	for _, s := range svc.Snapshot(context.Background(), true) {
		if s.Provider == "claude" || s.Provider == "claude-work" {
			got[s.Provider] = s.UsedPercent
		}
	}
	if got["claude"] != 15 || got["claude-work"] != 75 {
		t.Fatalf("claude multi-account usage = %v, want claude=15 claude-work=75", got)
	}
}

func TestQuotaOfEachAntigravityAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for agy")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	workDir := filepath.Join(home, ".antigravity-work")
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "antigravity-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "antigravity-cli", "account-id"), []byte("default"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "antigravity-cli", "account-id"), []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	resetAt := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	bin := filepath.Join(home, "agy")
	script := fmt.Sprintf(`#!/bin/sh
acct=$(cat "$HOME/.gemini/antigravity-cli/account-id" 2>/dev/null)
if [ "$acct" = "work" ] && [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = "1" ]; then
  echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini models","buckets":[{"name":"Weekly","window":"weekly","remaining_fraction":0.8,"reset_time":"%s"}]}]}}}'
elif [ "$acct" = "default" ]; then
  echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini models","buckets":[{"name":"Weekly","window":"weekly","remaining_fraction":0.1,"reset_time":"%s"}]}]}}}'
else
  echo '{"status":"ERROR","error":"not signed in"}'
  exit 1
fi
`, resetAt, resetAt)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	svc := NewService(nil)
	svc.SetBinaryLookup(func(string) string { return bin })
	svc.SetPluginFilter(func(id string) bool { return id == "antigravity-provider" })
	svc.SetAccounts(func() []Account {
		return []Account{
			{Provider: "antigravity-work", Agent: "antigravity", Label: "Antigravity · Work", Dir: workDir},
		}
	})
	snaps := svc.Snapshot(context.Background(), true)
	got := map[string]float64{}
	for _, s := range snaps {
		if s.Status != "ok" {
			t.Errorf("%s status = %s (%s)", s.Provider, s.Status, s.Error)
		}
		got[s.Provider] = s.UsedPercent
	}
	if len(got) != 2 || int(got["antigravity"]+0.5) != 90 || int(got["antigravity-work"]+0.5) != 20 {
		t.Errorf("antigravity quotas = %v, want antigravity=90, antigravity-work=20", got)
	}
}

func TestQuotaOfEachClaudeAccountFileCredentials(t *testing.T) {
	resetAt := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used := map[string]string{"Bearer claude-home": "15", "Bearer claude-work": "85"}[r.Header.Get("Authorization")]
		if used == "" {
			http.Error(w, "unknown", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"five_hour":{"utilization":%s,"resets_at":%q}}`, used, resetAt)))
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for dir, tok := range map[string]string{".claude": "claude-home", ".claude-work": "claude-work"} {
		full := filepath.Join(home, dir)
		if err := os.MkdirAll(full, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(full, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"`+tok+`","subscriptionType":"max"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService(nil)
	svc.endpoints.Claude = srv.URL
	svc.SetPluginFilter(func(id string) bool { return id == "claude-usage-source" })
	svc.SetAccounts(func() []Account {
		return []Account{
			{Provider: "claude-work", Agent: "claude", Label: "Claude Code · Work", Dir: filepath.Join(home, ".claude-work")},
		}
	})
	got := map[string]float64{}
	for _, s := range svc.Snapshot(context.Background(), true) {
		if s.Status != "ok" {
			t.Errorf("%s status = %s (%s)", s.Provider, s.Status, s.Error)
		}
		got[s.Provider] = s.UsedPercent
	}
	if len(got) != 2 || got["claude"] != 15 || got["claude-work"] != 85 {
		t.Errorf("claude quotas = %v, want claude=15, claude-work=85", got)
	}
}
