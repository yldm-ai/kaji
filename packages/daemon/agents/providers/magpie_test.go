//go:build !js

package providers

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMagpieTurns(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	for _, tc := range []struct{ id, kind, mode, model, key, url string }{
		{"magpie-claude", "claude", "claude", "claude/claude-opus-5-6", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"},
		{"magpie-codex", "codex", "codex", "codex/gpt-6.2-sol", "OPENAI_API_KEY", "OPENAI_BASE_URL"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			dir := t.TempDir()
			argsFile := fakeTool(t, dir, tc.kind, tc.mode)
			bin := filepath.Join(dir, tc.kind)
			body, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			// Check the environment in the actual child, including user overrides.
			body = []byte(strings.Replace(string(body), "#!/bin/sh\n", "#!/bin/sh\n[ \"$"+tc.key+"\" = custom-key ] || exit 91\n[ \"$"+tc.url+"\" = https://gateway.example ] || exit 92\n", 1))
			if err := os.WriteFile(bin, body, 0700); err != nil {
				t.Fatal(err)
			}
			r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{tc.id: {BinaryPath: bin, Env: map[string]string{tc.key: "custom-key", tc.url: "https://gateway.example"}}}})
			t.Cleanup(r.Close)
			p, _ := r.Get(tc.id)
			res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: dir, Prompt: "test", Model: tc.model, Mode: "plan"}, newRecordingSink())
			if err != nil {
				t.Fatal(err)
			}
			if res.Persistence == nil || res.Persistence.Provider != tc.id {
				t.Fatalf("wrong persistence: %+v", res.Persistence)
			}
			args := strings.Join(readArgs(t, argsFile), " ")
			if !strings.Contains(args, tc.model) {
				t.Fatalf("model not forwarded: %s", args)
			}
			if tc.kind == "claude" && !strings.Contains(args, "--permission-mode plan") {
				t.Fatalf("mode lost: %s", args)
			}
		})
	}
}

func TestMagpieProfiles(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	r := NewRegistry(protocol.DaemonConfig{})
	t.Cleanup(r.Close)
	for _, tc := range []struct{ id, kind, model, urlEnv, url, keyEnv string }{
		{"magpie-claude", "claude", "claude/claude-opus-5-6", "ANTHROPIC_BASE_URL", "http://127.0.0.1:3425", "ANTHROPIC_AUTH_TOKEN"},
		{"magpie-codex", "codex", "codex/gpt-6.2-sol", "OPENAI_BASE_URL", "http://127.0.0.1:3425/v1", "OPENAI_API_KEY"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p, ok := r.profile(tc.id)
			if !ok {
				t.Fatalf("missing provider %s", tc.id)
			}
			s := p.Snapshot(context.Background())
			if s.Extends != tc.kind || s.Source != "builtin" || len(s.Models) != 1 || s.Models[0].ID != tc.model || !s.Models[0].IsDefault || s.Models[0].Provider != tc.id {
				t.Fatalf("wrong catalog: %+v", s)
			}
			if p.launch.Env[tc.urlEnv] != tc.url || p.launch.Env[tc.keyEnv] != "magpie" || p.everyAPIToolStr != "" {
				t.Fatalf("wrong launch: %+v", p.launch)
			}
			if r.SessionLister(tc.id) != tc.kind {
				t.Fatal("duplicates native sessions")
			}
		})
	}
}

func TestMagpieOverrides(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	conf := protocol.ProviderUserConf{Disabled: true, Label: "Work", Env: map[string]string{"OPENAI_BASE_URL": "https://gateway.example/v1", "OPENAI_API_KEY": "custom"}, Models: []protocol.ProviderProfileModel{{ID: "custom", IsDefault: true}}}
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"magpie-codex": conf, "magpie-claude": {Extends: "codex"}}})
	t.Cleanup(r.Close)
	p, _ := r.profile("magpie-codex")
	if p == nil {
		t.Fatal("missing magpie-codex")
	}
	s := p.Snapshot(context.Background())
	if s.Enabled || s.Label != "Work" || len(s.Models) != 1 || s.Models[0].ID != "custom" {
		t.Fatalf("overrides lost: %+v", s)
	}
	cfg := codexThreadConfig(TurnRequest{Launch: p.launch})
	provider := cfg["model_providers"].(map[string]any)["kaji:magpie-codex"].(map[string]any)
	if provider["base_url"] != "https://gateway.example/v1" || provider["wire_api"] != "responses" || provider["env_key"] != "OPENAI_API_KEY" || provider["requires_openai_auth"] != false {
		t.Fatalf("wrong Codex routing: %+v", cfg)
	}
	if p.launch.Env["OPENAI_API_KEY"] != "custom" || len(conf.Env) != 2 {
		t.Fatal("environment override changed")
	}
	other, _ := r.profile("magpie-claude")
	if other.kind != "codex" {
		t.Fatal("explicit extends ignored")
	}
}

func TestMagpieDefaultModelOverride(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"magpie-claude": {DefaultModel: "claude/custom-opus"},
	}})
	t.Cleanup(r.Close)
	p, _ := r.Get("magpie-claude")
	s := p.Snapshot(context.Background())
	if len(s.Models) != 1 || s.Models[0].ID != "claude/custom-opus" || !s.Models[0].IsDefault {
		t.Fatalf("default model override lost: %+v", s.Models)
	}
}

// Every computer has the profiles, and new work starts with the first agent that is ready.
func TestMagpieIsReadyOnlyWhileItsGatewayRuns(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	for _, tc := range []struct{ id, kind, url, path string }{
		{"magpie-claude", "claude", "ANTHROPIC_BASE_URL", ""},
		{"magpie-codex", "codex", "OPENAI_BASE_URL", "/v1"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			dir := t.TempDir()
			fakeTool(t, dir, tc.kind, tc.kind)
			gateway, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer gateway.Close()
			snapshot := func(address string) protocol.ProviderSnapshotEntry {
				r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{tc.id: {BinaryPath: filepath.Join(dir, tc.kind), Env: map[string]string{tc.url: address + tc.path}}}})
				t.Cleanup(r.Close)
				p, _ := r.Get(tc.id)
				return p.Snapshot(context.Background())
			}
			local := "http://" + gateway.Addr().String()
			if s := snapshot(local); s.Status != protocol.ProviderStatusReady {
				t.Errorf("with its gateway it is %s: %s", s.Status, s.Error)
			}
			gateway.Close()
			// A program that is just being started has the port open until it runs.
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				conn, err := net.Dial("tcp", gateway.Addr().String())
				if err != nil {
					break
				}
				conn.Close()
			}
			if s := snapshot(local); s.Status != protocol.ProviderStatusUnavailable || !strings.Contains(s.Error, gateway.Addr().String()) {
				t.Errorf("without its gateway it is %s: %s", s.Status, s.Error)
			}
			// Nothing answers there either, but only a turn can tell, as it can be behind a proxy.
			if s := snapshot("http://gateway.invalid:3425"); s.Status != protocol.ProviderStatusReady {
				t.Errorf("with a gateway elsewhere it is %s: %s", s.Status, s.Error)
			}
		})
	}
}
