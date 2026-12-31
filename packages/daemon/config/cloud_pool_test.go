//go:build !js

package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The daemon still starts with a config.yaml whose cloud_pool.types name machines of AWS only, although Google Cloud is configured too, for nodes that are created by hand.
func TestCloudPoolWithTypesOfOneProviderOpens(t *testing.T) {
	home := t.TempDir()
	doc := "cloud:\n  gcp:\n    region: asia-northeast1\ncloud_pool:\n  enabled: true\n  types:\n    t3.medium: 0.06\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := mgr.Config()
	if pool, _, err := cfg.CloudPool.Resolve(cfg.Cloud); err != nil || !pool.Enabled || !slices.Equal(pool.AccountRefs(), []string{"aws"}) {
		t.Fatalf("pool %+v, %v", pool, err)
	}
}

// TestCloudAccountIDIsText: an account ID looks like a number, and one that starts with 0 has to be quoted instead of becoming another number.
func TestCloudAccountIDIsText(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]string{"123456789012": "123456789012", `"012345670123"`: "012345670123"} {
		cfg, err := m.SetConfigValue("cloud.aws.account_id", ParseConfigScalar(raw))
		if err != nil || cfg.Cloud["aws"].AccountID != want {
			t.Errorf("%s became %q, %v", raw, cfg.Cloud["aws"].AccountID, err)
		}
	}
	for _, raw := range []string{"012345670123", "012345678901"} {
		if _, err := m.SetConfigValue("cloud.aws.account_id", ParseConfigScalar(raw)); err == nil {
			t.Errorf("%s without quotes was taken", raw)
		}
	}
}
