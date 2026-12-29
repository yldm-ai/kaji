//go:build !js

package server

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// installedApp is a GitHub App that the account guild installed.
type installedApp struct{}

func (installedApp) Owners(context.Context, protocol.CloudGitHubApp) ([]string, error) {
	return []string{"guild"}, nil
}

func (installedApp) FindAccess(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubAccess, error) {
	return cloud.GitHubAccess{Installation: 1, Login: "nodes[bot]", Repos: repos}, nil
}

func (installedApp) IssueToken(_ context.Context, _ protocol.CloudGitHubApp, access cloud.GitHubAccess) (cloud.GitHubToken, error) {
	return cloud.GitHubToken{GitHubAccess: access, Value: "ghs_x", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (installedApp) RevokeToken(context.Context, string) error { return nil }

// TestWorkForACloudNodeOpensTheRepositoriesItNames sends work to a node in every way there is. The node has the key before it has the work, and only for work of somebody who may start some here.
func TestWorkForACloudNodeOpensTheRepositoriesItNames(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, build := newPlacedHosts(t, ctx, 8)
	if err := here.cl.RemoveHubHost(ctx, build); err != nil {
		t.Fatal(err)
	}
	here.cpu.Store(75)
	accounts, provider := &credentialAccounts{have: map[string]string{}}, &fakeCloudProvider{}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("cloud_pool:\n    github_app:\n        id: 7\n        key_file: /key.pem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		Open:        func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable: func(string) error { return nil },
		Install:     func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:         func(context.Context, sshtunnel.Target, string) (string, error) { return "ssh-ed25519 AAAA node\n", nil },
		DeployKeys:  accounts, GitHubTokens: installedApp{},
		HostURL: func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	owner := &placedHost{Daemon: d, repo: here.repo}
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}
	// This project makes acme an owner whose repositories work may name.
	known := filepath.Join(t.TempDir(), "app")
	gitT(t, filepath.Dir(known), "init", "--quiet", known)
	gitT(t, known, "remote", "add", "origin", "https://github.com/acme/app.git")
	if _, err := owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: known}); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	q, err := owner.cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: "builder", Image: protocol.CloudStockImage}})
	if err != nil {
		t.Fatal(err)
	}
	node, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be ready", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].Phase == protocol.CloudNodeReady
	})
	opened := func() []string {
		accounts.mu.Lock()
		defer accounts.mu.Unlock()
		var out []string
		for name := range maps.Keys(accounts.have) {
			repo, _, _ := strings.Cut(name, " ")
			out = append(out, repo)
		}
		slices.Sort(out)
		return out
	}
	check := func(way string, want ...string) {
		t.Helper()
		if got := opened(); !slices.Equal(got, want) {
			t.Fatalf("%s: the node opens %q, want %q", way, got, want)
		}
	}
	check("no work yet")

	start := func(prompt string) protocol.CreateWorkspaceRequest {
		return protocol.CreateWorkspaceRequest{ProjectID: there.project.ID, Cwd: there.repo, InitialSession: &protocol.SessionConfig{Provider: "demo", Mode: "default"}, InitialPrompt: prompt}
	}
	if err := (mcpRemoteHosts{d}).Call(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Fix the modal (repo acme/b-tool private), not other/tool"), nil); err != nil {
		t.Fatal(err)
	}
	check("a session here sends work", "acme/b-tool")

	// No project here is of guild, but guild installed the app.
	if err := (mcpRemoteHosts{d}).Call(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Push a branch to guild/a-app"), nil); err != nil {
		t.Fatal(err)
	}
	check("the app is installed", "acme/b-tool", "guild/a-app")
	accounts.mu.Lock()
	maps.DeleteFunc(accounts.have, func(name, _ string) bool { return strings.HasPrefix(name, "guild/") })
	accounts.mu.Unlock()

	// Not the owner, but somebody who starts work here all the time.
	phone := owner.phone(t, ctx, protocol.PresetOperator)
	if err := phone.RouteCall(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Look at https://github.com/acme/c-call"), nil); err != nil {
		t.Fatal(err)
	}
	check("a request is passed on", "acme/b-tool", "acme/c-call")
	routed := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(phone, node.HostID)}, client.EventHandlers{})
	if _, err := routed.CreateWorkspace(ctx, start("Review acme/d-route")); err != nil {
		t.Fatal(err)
	}
	check("a session is passed on", "acme/b-tool", "acme/c-call", "acme/d-route")

	d.conn.placer.Refresh(ctx)
	resp, err := owner.cl.CreateWorkspace(ctx, owner.request("Tidy acme/e-placed"))
	if err != nil || resp.Host == nil || resp.Host.ID != node.HostID {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	check("work is placed", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed")

	// Anybody may write an issue.
	req := owner.request("")
	req.Issue = &protocol.ForgeIssue{Number: 7, Title: "Broken", Body: "Push to acme/x-issue"}
	resp, err = owner.cl.CreateWorkspace(ctx, req)
	if err != nil || resp.Host == nil || resp.Host.ID != node.HostID {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	check("an issue names a repository", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed")

	// The node refuses both, and neither may leave a key behind.
	viewer := owner.phone(t, ctx, protocol.PresetViewer)
	if err := viewer.RouteCall(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Open acme/f-viewer"), nil); err == nil {
		t.Fatal("a viewer started work")
	}
	peek := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(viewer, node.HostID)}, client.EventHandlers{})
	if _, err := peek.CreateWorkspace(ctx, start("Open acme/g-viewer")); err == nil {
		t.Fatal("a viewer started work")
	}
	check("a viewer asks", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed")

	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder", Force: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be gone", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 0
	})
	check("the node is gone")
}

func TestHelloMayStartWork(t *testing.T) {
	all := newSessionPermissions(protocol.AllDaemonPermissions)
	viewer := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	for _, c := range []struct {
		hello   string
		limit   sessionPermissions
		limited bool
		want    bool
	}{
		{`{"type":"hello"}`, all, false, true},
		{`{"type":"hello"}`, viewer, false, false},
		{`{"type":"hello"}`, all, true, false},
		{`{"type":"hello","permissions":["workspace.read"]}`, all, true, false},
		{`{"type":"hello","permissions":["workspace.write","workspace.manage"]}`, all, true, true},
		{`{"type":"hello","permissions":["workspace.write","workspace.manage"]}`, viewer, true, false},
		{`{"type":"session"}`, all, false, false},
		{`no JSON`, all, false, false},
	} {
		if got := helloMayStartWork(c.hello, c.limit, c.limited); got != c.want {
			t.Errorf("%s with %x, limited %v = %v", c.hello, uint32(c.limit), c.limited, got)
		}
	}
}
