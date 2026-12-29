//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// account is an EveryAPI account behind the commands of the everyapi CLI, with their output as version 3.48.2 prints it.
type account struct {
	names   []string // by ID, from 1; "" is revoked
	created []string
	calls   []string
	key     string // what "token key" prints; "" is a key made from the ID
}

// accountKey is a key as the gateway makes them: 48 letters and digits without a prefix.
func accountKey(id string) string { return strings.Repeat("k", 48-len(id)) + id }

func (a *account) run(_ context.Context, args ...string) (string, error) {
	a.calls = append(a.calls, strings.Join(args[:2], " "))
	switch strings.Join(args[:2], " ") {
	case "auth credential":
		return `{"version":1,"base_url":"https://gateway.example/v1","api_key":"sk-everyapi-account"}`, nil
	case "token list":
		out := fmt.Sprintf("You have %d tokens:\n", len(a.names))
		for i, name := range a.names {
			if name != "" {
				out += fmt.Sprintf("  [#%d] %s — Enabled, group=(auto)\n", i+1, name)
			}
		}
		return out + "Full keys: everyapi token key <id>\n", nil
	case "token create":
		a.created = args
		a.names = append(a.names, args[slices.Index(args, "--name")+1])
		return "Token created\n", nil
	case "token key":
		if a.key != "" {
			return a.key, nil
		}
		return accountKey(args[2]) + "\n", nil
	case "token revoke":
		id, _ := strconv.Atoi(args[2])
		if args[3] != "-y" || a.names[id-1] == "" {
			return "", errors.New("not found")
		}
		a.names[id-1] = ""
		return "", nil
	}
	return "", errors.New("unexpected command")
}

func TestEveryAPITokens(t *testing.T) {
	// The second name begins with the one that is asked for.
	a := &account{names: []string{"laptop", "kaji-node-12"}}
	fake := &fakeCloud{t: t, handle: func(action string, r *http.Request, _ string) (int, string) {
		if action != "GET /api/status" || r.URL.Host != "gateway.example" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s at %s", action, r.URL.Host)
		}
		return 200, `{"data":{"quota_per_unit":500000}}`
	}}
	e := EveryAPI{Run: a.run, HTTP: &http.Client{Transport: fake}}
	token, err := e.Issue(t.Context(), "kaji-node-1", testAddress, 2.5)
	if err != nil || token != (Token{Key: accountKey("3"), Gateway: "https://gateway.example"}) {
		t.Fatalf("token = %+v %v", token, err)
	}
	flag := func(name string) string { return a.created[slices.Index(a.created, name)+1] }
	expires, _ := strconv.ParseInt(flag("--expires"), 10, 64)
	if left := time.Until(time.Unix(expires, 0)); flag("--quota") != "1250000" || flag("--ip") != testAddress || left < tokenTTL-time.Hour || left > tokenTTL {
		t.Errorf("created with %v", a.created)
	}
	a.names = append(a.names, "kaji-node-1") // from a request whose answer was lost
	for range 2 {                            // nothing to revoke is no error
		if err := e.Revoke(t.Context(), "kaji-node-1"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(a.names, []string{"laptop", "kaji-node-12", "", ""}) {
		t.Fatalf("tokens = %v", a.names)
	}
	e.Run = func(context.Context, ...string) (string, error) { return "", errors.New("signed out") }
	if _, err := e.Issue(t.Context(), "kaji-node-1", testAddress, 1); err == nil {
		t.Error("a token without an account")
	}
	if err := e.Revoke(t.Context(), "kaji-node-1"); err == nil {
		t.Error("a list that cannot be read counts as revoked")
	}
}

func TestATokenWithoutALimit(t *testing.T) {
	a := &account{names: []string{"laptop", "kaji-node-12"}}
	fake := &fakeCloud{t: t, handle: func(string, *http.Request, string) (int, string) { return 200, `{"data":{"quota_per_unit":500000}}` }}
	var changes []string
	e := EveryAPI{HTTP: &http.Client{Transport: fake}, Run: func(ctx context.Context, args ...string) (string, error) {
		if args[1] == "update" || args[1] == "enable" {
			changes = append(changes, strings.Join(args, " "))
			return "", nil
		}
		return a.run(ctx, args...)
	}}
	if _, err := e.Issue(t.Context(), "kaji-node-1", testAddress, protocol.UnlimitedEveryAPIQuotaUSD); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(a.created, "--unlimited") || slices.Contains(a.created, "--quota") || !slices.Contains(a.created, "--ip") || !slices.Contains(a.created, "--expires") {
		t.Errorf("created with %v", a.created)
	}
	// Only the limit changes, and only one that the gateway marks as exhausted has to be enabled.
	for _, usedUp := range []bool{false, true} {
		if err := e.Unlimit(t.Context(), "kaji-node-1", usedUp); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"token update 3 --unlimited", "token update 3 --unlimited", "token enable 3"}; !slices.Equal(changes, want) {
		t.Errorf("ran %q", changes)
	}
	if err := e.Unlimit(t.Context(), "gone", true); err == nil || len(changes) != 3 {
		t.Errorf("a token that does not exist: %v, ran %q", err, changes)
	}
}

func TestTheLimitOfACloudNodeFollowsTheSettings(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if limit, ok := m.TokenLimit(n.HostID); !ok || limit != protocol.UnlimitedEveryAPIQuotaUSD {
			t.Errorf("without a setting: %v, %v", limit, ok)
		}
		w.set(func() {
			w.config = map[string]protocol.CloudProviderConfig{n.Spec.Provider: {EveryAPIQuotaUSD: new(20.0)}}
		})
		if limit, ok := m.TokenLimit(n.HostID); !ok || limit != 20 {
			t.Errorf("with a limit: %v, %v", limit, ok)
		}
		if _, ok := m.TokenLimit("cloud-other"); ok {
			t.Error("a node that does not exist has a limit")
		}
	})
}

func TestEveryAPIKeyForms(t *testing.T) {
	bare := accountKey("1")
	for printed, want := range map[string]string{
		bare + "\n":                  bare,
		"sk-everyapi-" + bare + "\n": "sk-everyapi-" + bare,
		"\n":                         "",
		"null\n":                     "",
		"drEk**********kkk1\n":       "",
		"Token #1 has no key.\n":     "",
		bare + "\n" + bare + "\n":    "",
	} {
		a := &account{key: printed}
		fake := &fakeCloud{t: t, handle: func(string, *http.Request, string) (int, string) {
			return 200, `{"data":{"quota_per_unit":500000}}`
		}}
		e := EveryAPI{Run: a.run, HTTP: &http.Client{Transport: fake}}
		token, err := e.Issue(t.Context(), "kaji-node-1", testAddress, 1)
		if token.Key != want || (err == nil) != (want != "") {
			t.Errorf("%q gives the key %q, %v", printed, token.Key, err)
		}
		if err != nil && strings.TrimSpace(printed) != "" && strings.Contains(err.Error(), strings.TrimSpace(printed)) {
			t.Errorf("the error repeats what was printed: %v", err)
		}
	}
}

func TestWhatATokenHasLeft(t *testing.T) {
	a := &account{names: []string{"laptop", "kaji-node-1", "kaji-node-12"}}
	fake := &fakeCloud{t: t, handle: func(string, *http.Request, string) (int, string) { return 200, `{"data":{"quota_per_unit":500000}}` }}
	quota := "-39075 remain / 25039075 used"
	e := EveryAPI{HTTP: &http.Client{Transport: fake}, Run: func(ctx context.Context, args ...string) (string, error) {
		if args[0] == "token" && args[1] == "show" {
			if args[2] != "2" {
				t.Errorf("asked for token %s", args[2])
			}
			return "Token #2\n  name:        kaji-node-1\n  status:      enabled\n  quota:       " + quota + "\n  models:      (all)\n", nil
		}
		return a.run(ctx, args...)
	}}
	names := []string{"kaji-node-1", "gone"}
	got, err := e.Quota(t.Context(), names)
	if err != nil || len(got) != 1 || got["kaji-node-1"].LeftUSD != -0.07815 || got["kaji-node-1"].State(50) != protocol.NodeQuotaUsed {
		t.Fatalf("quota = %+v, %v", got, err)
	}
	quota = "unlimited (used 1578052)"
	if got, err = e.Quota(t.Context(), names); err != nil || got["kaji-node-1"].State(50) != "" {
		t.Errorf("unlimited = %+v, %v", got, err)
	}
	quota = "a lot"
	if _, err = e.Quota(t.Context(), names); err == nil {
		t.Error("an answer that cannot be read counts as a quota")
	}
	quota = "0 remain / 1 used"
	run := e.Run
	e.Run = func(ctx context.Context, args ...string) (string, error) {
		if args[1] == "show" && args[2] == "3" {
			return "", errors.New("try again")
		}
		return run(ctx, args...)
	}
	if got, err = e.Quota(t.Context(), []string{"kaji-node-12", "kaji-node-1"}); err == nil || len(got) != 1 || got["kaji-node-1"].State(50) != protocol.NodeQuotaUsed {
		t.Errorf("with one that cannot be read: %+v, %v", got, err)
	}
	if token, err := e.Key(t.Context(), "kaji-node-1"); err != nil || token.Key != accountKey("2") {
		t.Errorf("key = %v, %v", token, err)
	}
	for _, call := range a.calls {
		if !slices.Contains([]string{"auth credential", "token list", "token key"}, call) {
			t.Errorf("reading a quota ran everyapi %s", call)
		}
	}
}

// The lines are those of everyapi 3.48.2 in each language of its settings.
func TestWhatATokenHasLeftInEveryLanguage(t *testing.T) {
	for language, lines := range map[string][2]string{
		"en":    {"quota:       -129554 remain / 25129554 used", "quota:       unlimited (used 1578052)"},
		"zh":    {"额度：          剩余 -129554 / 已用 25129554", "额度：          无限制（已用 1578052）"},
		"zh-TW": {"額度：          剩餘 -129554 / 已用 25129554", "額度：          無限制（已用 1578052）"},
		"ja":    {"クォータ:        残り -129554 / 使用 25129554", "クォータ:        無制限 (使用 1578052)"},
		"ko":    {"쿼터:          남은 -129554 / 사용 25129554", "쿼터:          제한 없음 (사용 1578052)"},
		"es":    {"cuota:       -129554 restante / 25129554 usado", "cuota:       ilimitada (usado 1578052)"},
		"de":    {"Quota:       -129554 übrig / 25129554 verwendet", "Quota:       unbegrenzt (verwendet 1578052)"},
		"fr":    {"quota :      -129554 restant / 25129554 utilisé", "quota :      illimité (utilisé 1578052)"},
	} {
		show := func(line string) string {
			return "Token #2\n  name:        kaji-node-1\n  expires:     2027-03-29 13:58:05\n  " + line + "\n  models:      (all)\n  allowed ips: 10.0.0.0/8\n  cross-group: false\n"
		}
		if q, err := parseQuota(show(lines[0]), 500000); err != nil || q != (TokenQuota{LeftUSD: -0.259108}) {
			t.Errorf("%s: %+v, %v", language, q, err)
		}
		if q, err := parseQuota(show(lines[1]), 500000); err != nil || !q.Unlimited {
			t.Errorf("%s without a limit: %+v, %v", language, q, err)
		}
		if q, err := parseQuota(show(""), 500000); err == nil {
			t.Errorf("%s: another line counts as the quota: %+v", language, q)
		}
	}
}

func TestACloudNodeGetsItsKeyAgain(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		key := func(_ context.Context, name string) (Token, error) {
			if name != tokenName(n.ID) {
				t.Errorf("asked for the key of %s", name)
			}
			return Token{Key: accountKey("1"), Gateway: "https://gateway.example"}, nil
		}
		w.set(func() { w.scripts = nil })
		if err := m.RestoreToken(t.Context(), n.HostID, key); err != nil {
			t.Fatal(err)
		}
		if len(w.scripts) != 1 || !strings.HasPrefix(w.scripts[0], unlessSignedIn) || !strings.Contains(w.scripts[0], "KAJI_TOKEN") {
			t.Errorf("scripts = %q", w.scripts)
		}
		w.set(func() { w.signInErr = errors.New("refused " + accountKey("1")) })
		if err := m.RestoreToken(t.Context(), n.HostID, key); err == nil || strings.Contains(err.Error(), accountKey("1")) {
			t.Errorf("error = %v", err)
		}
		if err := m.RestoreToken(t.Context(), "cloud-other", key); err == nil {
			t.Error("a node that does not exist got a key")
		}
	})
}

func TestTheUsersSignInOnACloudNodeStays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script")
	}
	for file, want := range map[string]string{
		`{"api_base":"x","access_token":"theirs"}`: "",
		`{"api_base":"x","access_token": ""}`:      "restored\n",
		`{"api_base":"x"}`:                         "restored\n",
	} {
		home := t.TempDir()
		dir := filepath.Join(home, ".config", "everyapi")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", unlessSignedIn+"echo restored")
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		if out, err := cmd.Output(); err != nil || string(out) != want {
			t.Errorf("%s: %q, %v", file, out, err)
		}
	}
}
