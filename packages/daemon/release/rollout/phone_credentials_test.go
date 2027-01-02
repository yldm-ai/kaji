//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAppStoreEnvFindsTheKeyOfTheComputer(t *testing.T) {
	home := func(keys ...string) string {
		dir := t.TempDir()
		for _, id := range keys {
			path := filepath.Join(dir, ".appstoreconnect", "private_keys", "AuthKey_"+id+".p8")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	stored := func(context.Context, string) (string, error) { return "stored-issuer", nil }
	locked := func(context.Context, string) (string, error) { return "", errors.New("locked") }
	complete := []string{"NSGO_NOTARY_KEY=k", "NSGO_NOTARY_KEY_ID=i", "NSGO_NOTARY_ISSUER=s"}
	for name, c := range map[string]struct {
		env      []string
		home     string
		keychain func(context.Context, string) (string, error)
		key      string // the ID of the key that is added
		issuer   string
		fails    string
	}{
		"the environment has all":       {env: complete, home: home("A1"), keychain: locked},
		"the only key and the keychain": {home: home("A1"), keychain: stored, key: "A1", issuer: "stored-issuer"},
		"the named one of several keys": {env: []string{"NSGO_NOTARY_KEY_ID=B2"}, home: home("A1", "B2"), keychain: stored, key: "B2", issuer: "stored-issuer"},
		"the issuer of the environment": {env: []string{"NSGO_APP_STORE_ISSUER=own"}, home: home("A1"), keychain: locked, key: "A1", issuer: "own"},
		"several keys without a name":   {home: home("A1", "B2"), keychain: stored, fails: "several keys"},
		"no key":                        {home: home(), keychain: stored, fails: "AuthKey_<ID>.p8"},
		"a locked keychain":             {home: home("A1"), keychain: locked, fails: notaryIssuerItem},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := appStoreEnv(t.Context(), c.env, c.home, c.keychain)
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) {
					t.Fatalf("error = %v, want one with %q", err, c.fails)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(c.env)
			if c.key != "" {
				want = append(want, "NSGO_APP_STORE_KEY="+filepath.Join(c.home, ".appstoreconnect", "private_keys", "AuthKey_"+c.key+".p8"), "NSGO_APP_STORE_KEY_ID="+c.key, "NSGO_APP_STORE_ISSUER="+c.issuer)
			}
			if !slices.Equal(got, want) {
				t.Errorf("env = %q, want %q", got, want)
			}
		})
	}
}
