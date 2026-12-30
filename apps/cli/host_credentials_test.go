//go:build !js

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIHostCredentialsAreApprovedOnceByTheUser(t *testing.T) {
	home := t.TempDir()
	saved := func() protocol.NodeCredentialsConfig {
		t.Helper()
		mgr, err := config.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		return mgr.Config().NodeCredentials
	}
	run := func(args ...string) error {
		_, err := runCLI(t, append([]string{"--home", home, "-o", "json", "host", "credentials"}, args...)...)
		return err
	}
	t.Setenv("KAJI_SESSION_ID", "agent")
	if err := run("enable"); err == nil || !strings.Contains(err.Error(), "ask the user") {
		t.Fatalf("a session approved credentials: %v", err)
	}
	t.Setenv("KAJI_SESSION_ID", "")
	if err := run("enable", "--repo", "not a repo"); err == nil || saved().Enabled != nil || saved().Repos != nil {
		t.Fatalf("a wrong repository was saved: %v %+v", err, saved())
	}
	if err := run("enable", "--quota", "20", "--repo", "acme/app"); err != nil {
		t.Fatal(err)
	}
	if c := saved(); c.Enabled == nil || !*c.Enabled || c.EveryAPIQuotaUSD == nil || *c.EveryAPIQuotaUSD != 20 || !slices.Equal(c.Repos, []string{"acme/app"}) {
		t.Errorf("saved %+v", c)
	}
	if err := run("disable"); err != nil || saved().Enabled == nil || *saved().Enabled {
		t.Fatalf("disable: %v %+v", err, saved())
	}
}
