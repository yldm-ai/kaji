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
