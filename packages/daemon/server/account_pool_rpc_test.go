//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderAccountPoolRPCAndLocalCredentials(t *testing.T) {
	home := t.TempDir()
	kajiHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	d := startTestDaemon(t, kajiHome)
	cl := dialTestClient(t, ctx, client.Options{
		URL:       d.WSURL(),
		AuthToken: config.ReadLocalCredential(kajiHome),
	}, client.EventHandlers{})

	// ServerFeatures advertises AccountPool and DefaultConfig enables it.
	if !cl.ServerInfo().Features.AccountPool {
		t.Fatal("ServerInfo.Features.AccountPool = false, want true")
	}
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AccountPool {
		t.Fatal("default DaemonConfig.AccountPool = false, want true")
	}

	// Add local subscription accounts for all four provider families: Claude, Codex, Antigravity, Grok.
	for _, tc := range []struct {
		kind, name, wantID, wantEnv string
	}{
		{"claude", "Work", "claude-work", "CLAUDE_CONFIG_DIR"},
		{"codex", "Team", "codex-team", "CODEX_HOME"},
		{"antigravity", "Personal", "antigravity-personal", protocol.AntigravityAccountEnv},
		{"grok", "Work", "grok-work", "GROK_HOME"},
	} {
		res, err := cl.AddProviderAccount(ctx, tc.kind, tc.name)
		if err != nil {
			t.Fatalf("AddProviderAccount(%s, %s): %v", tc.kind, tc.name, err)
		}
		if res.Provider != tc.wantID {
			t.Fatalf("added provider = %q, want %q", res.Provider, tc.wantID)
		}
		dir := filepath.Join(home, "."+tc.wantID)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("account dir %s was not created: %v", dir, err)
		}
		// Credentials stay strictly local; daemon config holds only the local folder path, never OAuth tokens.
		conf := res.Config.Providers[tc.wantID]
		if conf.Extends != tc.kind {
			t.Fatalf("%s extends = %q, want %q", tc.wantID, conf.Extends, tc.kind)
		}
		if conf.HasSecret {
			t.Fatalf("%s should not store subscription credentials in daemon config", tc.wantID)
		}
	}

	// Adding an Antigravity account enables the antigravity-provider plugin so base antigravity is registered too.
	if !d.plugins.IsEnabled("antigravity-provider") {
		t.Fatal("antigravity-provider plugin was not enabled when adding an antigravity account")
	}

	// Pool status RPC returns all four pools with both base and added accounts plus EveryAPI overflow entries.
	status, err := cl.ProviderPoolStatus(ctx, "", false)
	if err != nil {
		t.Fatalf("ProviderPoolStatus: %v", err)
	}
	if !status.Enabled || len(status.Pools) != 4 {
		t.Fatalf("status = %+v, want enabled with 4 pools", status)
	}
	wantAccounts := map[string][]string{
		"claude":      {"claude", "claude-work"},
		"codex":       {"codex", "codex-team"},
		"antigravity": {"antigravity", "antigravity-personal"},
		"grok":        {"grok", "grok-work"},
	}
	for _, pool := range status.Pools {
		var got []string
		for _, a := range pool.Accounts {
			got = append(got, a.Provider)
			if strings.Contains(strings.ToLower(a.Reason), "bearer") {
				t.Fatalf("pool status leaked token in reason: %+v", a)
			}
		}
		if !slices.Equal(got, wantAccounts[pool.Kind]) {
			t.Errorf("pool %s accounts = %v, want %v", pool.Kind, got, wantAccounts[pool.Kind])
		}
		if pool.Overflow == nil || pool.Overflow.Provider != protocol.OverflowProvider(pool.Kind) {
			t.Errorf("pool %s overflow = %+v, want %s", pool.Kind, pool.Overflow, protocol.OverflowProvider(pool.Kind))
		}
	}

	// Toggling AccountPool in DaemonConfig persists and reflects in ProviderPoolStatus.
	cfg, err = cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountPool = false
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	statusOff, err := cl.ProviderPoolStatus(ctx, "antigravity", false)
	if err != nil {
		t.Fatal(err)
	}
	if statusOff.Enabled || len(statusOff.Pools) != 1 || statusOff.Pools[0].Kind != "antigravity" {
		t.Fatalf("filtered disabled status = %+v", statusOff)
	}
}
