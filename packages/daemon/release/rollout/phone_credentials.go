//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// notaryIssuerItem is the item of the keychain with the issuer of the App Store Connect key, as .github/scripts/build-client.sh reads it.
const notaryIssuerItem = "dev.yldm.kaji.notary-issuer"

// appStoreEnv returns env with the App Store Connect key that `nsgo publish` needs. A key that env names stays; otherwise it is the one in the folder of Apple's own tools, and the issuer comes from the keychain.
func appStoreEnv(ctx context.Context, env []string, home string, keychain func(ctx context.Context, service string) (string, error)) ([]string, error) {
	get := func(name string) string {
		for _, kv := range slices.Backward(env) {
			if k, v, _ := strings.Cut(kv, "="); k == name {
				return v
			}
		}
		return ""
	}
	for _, prefix := range []string{"NSGO_APP_STORE_", "NSGO_NOTARY_"} {
		if get(prefix+"KEY") != "" && get(prefix+"KEY_ID") != "" && get(prefix+"ISSUER") != "" {
			return env, nil
		}
	}
	dir := filepath.Join(home, ".appstoreconnect", "private_keys")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	want := get("NSGO_APP_STORE_KEY_ID")
	if want == "" {
		want = get("NSGO_NOTARY_KEY_ID")
	}
	var ids []string
	for _, e := range entries {
		id, isKey := strings.CutPrefix(strings.TrimSuffix(e.Name(), ".p8"), "AuthKey_")
		if isKey && strings.HasSuffix(e.Name(), ".p8") && (want == "" || id == want) {
			ids = append(ids, id)
		}
	}
	switch {
	case len(ids) == 0:
		return nil, fmt.Errorf("TestFlight needs an App Store Connect key: put AuthKey_<ID>.p8 into %s, or set NSGO_APP_STORE_KEY, NSGO_APP_STORE_KEY_ID and NSGO_APP_STORE_ISSUER", dir)
	case len(ids) > 1:
		return nil, fmt.Errorf("%s has several keys, so NSGO_APP_STORE_KEY_ID has to name the one for TestFlight", dir)
	}
	issuer := get("NSGO_APP_STORE_ISSUER")
	if issuer == "" {
		issuer = get("NSGO_NOTARY_ISSUER")
	}
	if issuer == "" {
		if issuer, err = keychain(ctx, notaryIssuerItem); err != nil || issuer == "" {
			return nil, fmt.Errorf("TestFlight needs the issuer of the App Store Connect key, in NSGO_APP_STORE_ISSUER or in the keychain as %s", notaryIssuerItem)
		}
	}
	return append(slices.Clone(env),
		"NSGO_APP_STORE_KEY="+filepath.Join(dir, "AuthKey_"+ids[0]+".p8"),
		"NSGO_APP_STORE_KEY_ID="+ids[0],
		"NSGO_APP_STORE_ISSUER="+issuer,
	), nil
}

// publishEnv is the environment of the commands that talk to App Store Connect.
func publishEnv(ctx context.Context) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return appStoreEnv(ctx, os.Environ(), home, func(ctx context.Context, service string) (string, error) {
		// A locked keychain asks a question that nobody answers here.
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", service, "-a", "Kaji", "-w").Output()
		return strings.TrimSpace(string(out)), err
	})
}
