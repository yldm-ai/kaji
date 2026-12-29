//go:build !js

package providers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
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

type countingCatalog struct {
	Provider
	fetched atomic.Int32
}

func (c *countingCatalog) FetchCatalog(context.Context, LaunchOverride) (ProviderCatalog, error) {
	c.fetched.Add(1)
	return ProviderCatalog{}, nil
}

// Without an account the catalog often cannot be read either. The agent is still asked again after a minute, as the user signs in to make it work.
func TestASignedOutAgentIsAskedAgainSoonAfterAFailure(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "")
	failed := errors.New("not signed in")
	for _, c := range []struct {
		name      string
		signedOut bool
		err       error
		age       time.Duration
		want      bool
	}{
		{"signed out, within a minute", true, failed, 30 * time.Second, false},
		{"signed out, after a minute", true, failed, 2 * time.Minute, true},
		{"signed out with a catalog, after a minute", true, nil, 2 * time.Minute, true},
		{"failed for another reason, after a minute", false, failed, 2 * time.Minute, false},
		{"failed for another reason, after ten minutes", false, failed, 11 * time.Minute, true},
		{"never read", false, nil, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := &countingCatalog{}
			p := &profileProvider{base: base, signedOut: c.signedOut, catalogErr: c.err}
			if c.age > 0 {
				p.catalogAt = time.Now().Add(-c.age)
			}
			if c.signedOut && c.err == nil {
				p.catalog = &ProviderCatalog{}
			}
			_, _ = p.cachedCatalog(true)
			p.mu.Lock()
			done := p.refreshDone
			p.mu.Unlock()
			if done != nil {
				<-done
			}
			if got := base.fetched.Load() > 0; got != c.want {
				t.Fatalf("asked again = %v, want %v", got, c.want)
			}
		})
	}
}
