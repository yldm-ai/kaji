//go:build !js

package usage

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParseGrokBilling(t *testing.T) {
	// What 1.0.122 passes on.
	m, err := parseGrokBilling([]byte(`{"config":{"creditUsagePercent":42.5,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2027-01-01T00:00:00Z","end":"2027-01-08T00:00:00Z"},"onDemandCap":{"val":0},"prepaidBalance":{"val":0}}}`))
	if err != nil || m.ID != "weekly" || m.UsedPercent != 42.5 || m.ResetAt != "2027-01-08T00:00:00Z" || m.DurationSeconds != 7*86400 || !m.Summary {
		t.Errorf("weekly = %+v, %v", m, err)
	}
	if m, err := parseGrokBilling([]byte(`{"config":{"creditUsagePercent":130,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_MONTHLY","end":"soon"}}}`)); err != nil || m.ID != "monthly" || m.UsedPercent != 100 || m.ResetAt != "" {
		t.Errorf("monthly = %+v, %v", m, err)
	}
	if _, err := parseGrokBilling([]byte(`{"config":{}}`)); err != errGrokNoQuota {
		t.Errorf("an account without a quota: %v", err)
	}
}

func TestQuotaOfEachGrokAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for grok")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GROK_HOME", "")
	t.Setenv("XAI_API_KEY", "a-key-has-no-quota")
	work, empty := filepath.Join(home, ".grok-work"), filepath.Join(home, ".grok-empty")
	for dir, used := range map[string]string{filepath.Join(home, ".grok"): "90", work: "20", empty: ""} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if used == "" {
			continue
		}
		for name, text := range map[string]string{"auth.json": `{"https://auth.x.ai::1":{"key":"k","user_id":"u` + used + `"}}`, "used": used} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	bin := filepath.Join(home, "grok")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
echo run >> "$GROK_HOME/runs"
[ "$*" = "agent stdio" ] && [ -z "$XAI_API_KEY" ] || exit 1
read -r _; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read -r line
case "$line" in *_x.ai/billing*) ;; *) exit 1 ;; esac
echo '{"jsonrpc":"2.0","id":2,"result":{"config":{"creditUsagePercent":'"$(cat "$GROK_HOME/used")"',"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","end":"2099-01-08T00:00:00Z"}}}}'
cat >/dev/null
`), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil)
	svc.SetPluginFilter(func(id string) bool { return id == "grok-usage-source" })
	svc.SetBinaryLookup(func(string) string { return bin })
	svc.SetAccounts(func() []Account {
		return []Account{{Provider: "grok-work", Agent: "grok", Label: "Grok · Work", Dir: work}, {Provider: "grok-empty", Agent: "grok", Label: "Grok · Empty", Dir: empty}}
	})
	check := func(when string) {
		t.Helper()
		got := map[string]protocol.UsageSnapshot{}
		for _, s := range svc.Snapshot(context.Background(), when == "first") {
			got[s.Provider] = s
		}
		if got["grok"].UsedPercent != 90 || got["grok-work"].UsedPercent != 20 || got["grok-empty"].ErrorCode != protocol.UsageErrorNoCredentials {
			t.Errorf("%s: %+v", when, got)
		}
	}
	check("first")
	svc.cacheTTL = 0
	check("again")
	// Between two times the last answer stays, and an account that is signed out is not asked at all.
	if b, _ := os.ReadFile(filepath.Join(work, "runs")); string(b) != "run\n" {
		t.Errorf("grok was started for %q", b)
	}
	if _, err := os.Stat(filepath.Join(empty, "runs")); err == nil {
		t.Error("grok was started for an account without a sign-in")
	}
}

func TestGrokAccountStaysTheSameWithSeveralServices(t *testing.T) {
	dir := t.TempDir()
	auth := `{"https://b.example":{"key":"kb","user_id":"second"},"https://a.example":{"key":"ka","user_id":"first"},"https://0.example":{"key":""}}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if got := grokAccount(dir); got != "first" {
			t.Fatalf("account = %q, want the first service that is signed in", got)
		}
	}
}
