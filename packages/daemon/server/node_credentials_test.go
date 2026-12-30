//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/nodecreds"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// credentialAccounts are the EveryAPI and GitHub accounts of the issuing daemon.
type credentialAccounts struct {
	mu   sync.Mutex
	have map[string]string
}

func (a *credentialAccounts) set(name, value string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if value == "" {
		delete(a.have, name)
	} else {
		a.have[name] = value
	}
	return nil
}

func (a *credentialAccounts) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.have)
}

func (a *credentialAccounts) IssueFor(_ context.Context, name, _ string, _ float64, _ time.Duration) (cloud.Token, error) {
	return cloud.Token{Key: "sk-everyapi-" + name, Gateway: "https://gateway.example"}, a.set(name, "token")
}
func (a *credentialAccounts) Revoke(_ context.Context, name string) error { return a.set(name, "") }

func (a *credentialAccounts) Administers(context.Context, string) (bool, error) { return true, nil }

func (a *credentialAccounts) AddKey(_ context.Context, repo, title, key string) error {
	return a.set(repo+" "+title, key)
}
func (a *credentialAccounts) RemoveKey(_ context.Context, repo, title string) error {
	return a.set(repo+" "+title, "")
}

func TestJoiningTheFleetBringsCredentialsAndLeavingEndsThem(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	accounts := &credentialAccounts{have: map[string]string{}}
	recv := newReceiverBench(t)
	homes := map[*fleetDaemon]string{}
	all := make([]*fleetDaemon, 3)
	for i := range all {
		f := newFleetDaemon(t)
		homes[f] = t.TempDir()
		o := &NodeCredentialOptions{Node: nodecreds.NodeOptions{
			Home: homes[f], EveryAPIFile: filepath.Join(homes[f], "everyapi.json"),
			SignedInToGitHub: func(context.Context) bool { return false },
			Install:          func(context.Context, string, string) error { return nil },
		}}
		if i == 0 {
			o.Tokens, o.DeployKeys = accounts, accounts
			if err := os.WriteFile(filepath.Join(f.home, "config.yaml"), []byte("node_credentials:\n  enabled: true\n  repos: [acme/app]\ncontrol_center:\n  enabled: true\n  webhook_url: "+recv.url+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		f.credentials = o
		all[i] = f.start(t)
	}
	issuer, member, joins := all[0], all[1], all[2]
	issuer.add(t, "member", member)
	// The new computer is added on another daemon than the one that issues.
	member.add(t, "joins", joins)
	file := func(f *fleetDaemon) string {
		b, _ := os.ReadFile(filepath.Join(homes[f], "everyapi.json"))
		return string(b)
	}
	// A node that a busy computer did not reach in time gets its credentials in the next round, a minute later.
	waitFor(t, 90*time.Second, "credentials on both nodes", func() bool {
		return accounts.count() == 4 && strings.Contains(file(member), "sk-everyapi-") && strings.Contains(file(joins), "sk-everyapi-")
	})
	waitFor(t, 10*time.Second, "the record", func() bool {
		list, err := issuer.cl.NodeCredentials(t.Context())
		installed := 0
		for _, c := range list.Credentials {
			if c.InstalledAt != nil && c.Live() {
				installed++
			}
		}
		return err == nil && list.Enabled && installed == 4
	})
	// told waits for the events about both credentials of the computer that joins.
	told := func(typ string) {
		t.Helper()
		for _, what := range []string{"the EveryAPI token", "the deploy key for acme/app"} {
			ev := recv.wait(typ+" for "+what, func(ev protocol.HookEvent) bool {
				return ev.Type == typ && strings.HasPrefix(ev.Auth.Name, what+" of ") && strings.Contains(ev.Auth.ID, strings.TrimPrefix(joins.ServerID(), "kaji-"))
			})
			if ev.Auth.Kind != protocol.AuthNode || strings.Contains(strings.Join(recv.bodies(), ""), "sk-everyapi-") {
				t.Errorf("event %+v", ev.Auth)
			}
		}
	}
	told(protocol.HookAuthIssued)
	h, ok := member.host(t, joins)
	if !ok {
		t.Fatal("the member does not know the new computer")
	}
	if err := member.cl.RemoveHubHost(t.Context(), h.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 90*time.Second, "the end of the removed computer's credentials", func() bool { return accounts.count() == 2 })
	told(protocol.HookAuthRevoked)
	list, err := issuer.cl.NodeCredentials(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list.Credentials {
		if gone := c.Node == joins.ServerID(); gone == c.Live() {
			t.Errorf("record %+v", c)
		}
	}
	if file(member) == "" {
		t.Error("the member lost its token too")
	}
}

// TestNodeToolThatLeavesAProcessBehindSucceeds asks a command for a credential that starts an agent in the background, which keeps the command's output open.
func TestNodeToolThatLeavesAProcessBehindSucceeds(t *testing.T) {
	out, err := runNodeTool(t.Context(), "sleep 6 & echo issued", nil)
	if err != nil || out != "issued\n" {
		t.Fatalf("command = %q, %v", out, err)
	}
}

// TestNodeToolThatPrintsWithoutEndIssuesNothing has a command print more than any credential is long. What it says is no part of the error, as it may hold one.
func TestNodeToolThatPrintsWithoutEndIssuesNothing(t *testing.T) {
	out, err := runNodeTool(t.Context(), "yes secret | head -c 3000000", nil)
	if out != "" || !errors.Is(err, gitbin.ErrLongAnswer) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("command = %d bytes, %v", len(out), err)
	}
	_, err = runNodeTool(t.Context(), "yes complaint | head -c 3000000 >&2; exit 3", nil)
	if err == nil || len(err.Error()) > 400 || !strings.Contains(err.Error(), "complaint") {
		t.Fatalf("a failed command says %v", err)
	}
}

// usedUp is an account whose tokens have nothing left. It says so once answer is closed.
type usedUp struct {
	*credentialAccounts
	answer chan struct{}
}

func (a usedUp) Quota(ctx context.Context, names []string) (map[string]cloud.TokenQuota, error) {
	select {
	case <-a.answer:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	out := map[string]cloud.TokenQuota{}
	for _, name := range names {
		out[name] = cloud.TokenQuota{LeftUSD: -0.08}
	}
	return out, nil
}

func (usedUp) Key(context.Context, string) (cloud.Token, error) {
	return cloud.Token{}, errors.New("a used-up token was given back")
}

func (usedUp) Unlimit(context.Context, string, bool) error {
	return errors.New("a limit in the settings was taken off")
}

func TestPlacementLeavesOutAComputerWithoutQuota(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	accounts := usedUp{&credentialAccounts{have: map[string]string{}}, make(chan struct{})}
	recv := newReceiverBench(t)
	told := make(chan float64, 10)
	var all []*fleetDaemon
	for i := range 2 {
		f, home := newFleetDaemon(t), t.TempDir()
		f.credentials = &NodeCredentialOptions{Node: nodecreds.NodeOptions{
			Home: home, EveryAPIFile: filepath.Join(home, "everyapi.json"),
			SignedInToGitHub: func(context.Context) bool { return true },
			Install:          func(context.Context, string, string) error { return nil },
		}}
		if i == 0 {
			f.credentials.Tokens, f.credentials.Quotas = accounts, accounts
			if err := os.WriteFile(filepath.Join(f.home, "config.yaml"), []byte("node_credentials:\n  enabled: true\n  everyapi_quota_usd: 50\ncontrol_center:\n  enabled: true\n  webhook_url: "+recv.url+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			f.credentials.Node.QuotaUsed = func(limit float64) {
				if limit > 0 {
					told <- limit
				}
			}
		}
		all = append(all, f.start(t))
	}
	issuer, node := all[0], all[1]
	issuer.add(t, "node", node)
	placeable := func() bool {
		return slices.ContainsFunc(placementSource{issuer.Daemon}.Hosts(), func(h placement.Host) bool { return h.ServerID == node.ServerID() })
	}
	waitFor(t, 30*time.Second, "placement to know the computer", placeable)
	close(accounts.answer)
	waitFor(t, 90*time.Second, "placement to leave the computer out", func() bool { return !placeable() })
	ev := recv.wait("the used-up quota", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookAuthQuotaUsed })
	if ev.Severity != protocol.SeverityError || ev.Auth.LimitUSD != 50 || ev.Auth.LeftUSD == nil || *ev.Auth.LeftUSD != -0.08 || !strings.Contains(ev.Summary, "has spent its 50 USD") {
		t.Errorf("event %+v %+v", ev, ev.Auth)
	}
	select {
	case limit := <-told:
		if limit != 50 {
			t.Errorf("the node was told %v", limit)
		}
	case <-time.After(30 * time.Second):
		t.Error("the node was not told")
	}
}

// TestAComputerThatJoinsIsReadyForEveryAPI starts both daemons without any setting, as a new fleet does.
func TestAComputerThatJoinsIsReadyForEveryAPI(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	accounts := &credentialAccounts{have: map[string]string{}}
	homes := [2]string{t.TempDir(), t.TempDir()}
	var all [2]*fleetDaemon
	for i := range all {
		file := filepath.Join(homes[i], "everyapi.json")
		f := newFleetDaemon(t)
		f.credentials = &NodeCredentialOptions{Node: nodecreds.NodeOptions{
			Home: homes[i], EveryAPIFile: file,
			SignedInToGitHub: func(context.Context) bool { return false },
			Install:          func(context.Context, string, string) error { return nil },
			Verify:           func(context.Context) error { _, err := os.Stat(file); return err },
		}}
		if i == 0 {
			f.credentials.Tokens, f.credentials.DeployKeys = accounts, accounts
			f.credentials.Account = func(context.Context) error { return nil }
		}
		all[i] = f.start(t)
	}
	all[0].add(t, "pc", all[1])
	waitFor(t, 90*time.Second, "the new computer to be ready", func() bool {
		list, err := all[0].cl.NodeCredentials(t.Context())
		return err == nil && list.Automatic && len(list.Nodes) == 1 && list.Nodes[0].Ready
	})
	// One token and no key for a repository.
	if n := accounts.count(); n != 1 {
		t.Errorf("%d credentials were issued", n)
	}
}

type serverGitHubApp struct {
	mu      sync.Mutex
	seq     int
	revoked []string
}

func (a *serverGitHubApp) FindAccess(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubAccess, error) {
	return cloud.GitHubAccess{
		Installation: 1,
		Login:        "kaji-ade[bot]",
		Repos:        slices.Clone(repos),
		Permissions:  &github.InstallationPermissions{Contents: github.Ptr("write"), PullRequests: github.Ptr("write")},
	}, nil
}

func (a *serverGitHubApp) IssueToken(_ context.Context, _ protocol.CloudGitHubApp, access cloud.GitHubAccess) (cloud.GitHubToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	repos := slices.Clone(access.Repos)
	if len(repos) == 0 {
		repos = []string{"acme/app"}
	}
	tok := cloud.GitHubToken{
		GitHubAccess: access,
		Value:        fmt.Sprintf("ghs_srv_%d", a.seq),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	tok.Repos = repos
	return tok, nil
}

func (a *serverGitHubApp) ReadToken(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	return cloud.GitHubToken{
		GitHubAccess: cloud.GitHubAccess{Installation: 1, Login: "kaji-ade[bot]", Repos: slices.Clone(repos), Permissions: &github.InstallationPermissions{Contents: github.Ptr("read")}},
		Value:        fmt.Sprintf("ghs_srv_read_%d", a.seq),
		ExpiresAt:    time.Now().Add(time.Hour),
	}, nil
}

func (a *serverGitHubApp) Owners(context.Context, protocol.CloudGitHubApp) ([]string, error) {
	return []string{"acme"}, nil
}

func (a *serverGitHubApp) RevokeToken(_ context.Context, token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revoked = append(a.revoked, token)
	return nil
}

// TestAComputerThatJoinsInheritsCloudGitHubApp verifies that a joining host auto-provisions GitHub App auth from cloud_pool.github_app without manual login or extra node_credentials config.
func TestAComputerThatJoinsInheritsCloudGitHubApp(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ghApp := &serverGitHubApp{}
	homes := [2]string{t.TempDir(), t.TempDir()}
	ghDirs := [2]string{filepath.Join(homes[0], ".config", "gh"), filepath.Join(homes[1], ".config", "gh")}
	var all [2]*fleetDaemon
	for i := range all {
		f := newFleetDaemon(t)
		f.credentials = &NodeCredentialOptions{Node: nodecreds.NodeOptions{
			Home: homes[i], GHDir: ghDirs[i], EveryAPIFile: filepath.Join(homes[i], "everyapi.json"),
			SignedInToGitHub: func(context.Context) bool { return false },
			CheckGH:          func(context.Context, string) bool { return false },
			Install:          func(context.Context, string, string) error { return nil },
		}}
		if i == 0 {
			f.credentials.Account = func(context.Context) error { return errors.New("no everyapi") }
			f.credentials.GitHubTokens = ghApp
			f.credentials.GitIdentity = func(context.Context) (string, string) { return "Kaji Bot", "kaji@example.com" }
			keyFile := filepath.Join(f.home, "app.pem")
			if err := os.WriteFile(keyFile, []byte("dummy"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := "cloud_pool:\n  projects: [https://github.com/acme/app.git]\n  github_app:\n    id: 77\n    key_file: " + keyFile + "\n"
			if err := os.WriteFile(filepath.Join(f.home, "config.yaml"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		all[i] = f.start(t)
	}
	issuer, joins := all[0], all[1]
	issuer.add(t, "pve9", joins)
	hostsFile := filepath.Join(ghDirs[1], "hosts.yml")
	waitFor(t, 90*time.Second, "joining host to auto-provision GitHub App auth", func() bool {
		b, err := os.ReadFile(hostsFile)
		if err != nil || !strings.Contains(string(b), "oauth_token: ghs_srv_1") {
			return false
		}
		list, err := issuer.cl.NodeCredentials(t.Context())
		return err == nil && list.Automatic && len(list.Nodes) == 1 && list.Nodes[0].GitHubReady
	})
	if runtime.GOOS != "windows" {
		cmd := exec.Command("git", "credential", "fill")
		cmd.Dir = homes[1]
		cmd.Env = append(os.Environ(), "HOME="+homes[1], "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
		cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=acme/app.git\n\n")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "password=ghs_srv_1\n") {
			t.Fatalf("git credential fill = %q, %v", out, err)
		}
	}
	if ghPath, err := exec.LookPath("gh"); err == nil {
		cmd := exec.Command(ghPath, "auth", "token", "--hostname", "github.com")
		cmd.Env = []string{"HOME=" + homes[1], "GH_CONFIG_DIR=" + ghDirs[1], "PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ghs_srv_1" {
			t.Errorf("gh auth token = %q, %v", out, err)
		}
	}
	h, ok := issuer.host(t, joins)
	if !ok {
		t.Fatal("issuer does not know joining host")
	}
	if err := issuer.cl.RemoveHubHost(t.Context(), h.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 90*time.Second, "GitHub App token to be revoked on removal", func() bool {
		ghApp.mu.Lock()
		defer ghApp.mu.Unlock()
		return slices.Contains(ghApp.revoked, "ghs_srv_1")
	})
}
