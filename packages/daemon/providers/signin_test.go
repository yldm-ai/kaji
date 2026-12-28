//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// withoutOpenAIKeys hides the keys of the computer the tests run on.
func withoutOpenAIKeys(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL"} {
		t.Setenv(name, "")
	}
}

func TestAnAgentWithoutAnAccountIsNotReady(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	withoutOpenAIKeys(t)
	dir := t.TempDir()
	account := filepath.Join(dir, "account")
	claude := filepath.Join(dir, "claude")
	writeScript(t, claude, `#!/bin/sh
case "$*" in
--version) echo "2.1.358 (Claude Code)" ;;
"auth status") if [ -e "`+account+`" ]; then echo '{"loggedIn": true}'; else echo '{"loggedIn": false, "authMethod": "none"}'; exit 1; fi ;;
esac
`)
	reg := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"claude":  {BinaryPath: claude},
		"codex":   {BinaryPath: writeHelperWrapper(t, "codex-catalog")},
		"wrapped": {Extends: "claude", Label: "Wrapped", Command: []string{claude}},
		"keyed":   {Extends: "codex", Label: "Keyed", BinaryPath: writeHelperWrapper(t, "codex-catalog"), Env: map[string]string{"OPENAI_API_KEY": "sk-test"}},
	}})
	t.Cleanup(reg.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	refresh := func(id string) protocol.ProviderSnapshotEntry {
		t.Helper()
		snap, err := reg.Refresh(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	for id, login := range map[string]string{"claude": "claude auth login", "codex": "codex login"} {
		if p, _ := reg.Get(id); p.Snapshot(ctx).Status != protocol.ProviderStatusReady {
			t.Errorf("%s is not ready before it was asked", id)
		}
		if s := refresh(id); s.Status != protocol.ProviderStatusUnavailable || !s.SignedOut || !strings.Contains(s.Error, login) {
			t.Errorf("%s without an account: %s, signed out %v, %q", id, s.Status, s.SignedOut, s.Error)
		}
	}
	for _, id := range []string{"wrapped", "keyed"} {
		if s := refresh(id); s.Status != protocol.ProviderStatusReady || s.SignedOut {
			t.Errorf("%s: %s, signed out %v", id, s.Status, s.SignedOut)
		}
	}
	if err := os.WriteFile(account, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_FAKE_CODEX_OWN_PROVIDER", "1")
	for _, id := range []string{"claude", "codex"} {
		if s := refresh(id); s.Status != protocol.ProviderStatusReady || s.SignedOut || s.Error != "" {
			t.Errorf("%s with access: %s, signed out %v, %q", id, s.Status, s.SignedOut, s.Error)
		}
	}
}
