//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/nodecreds"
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
