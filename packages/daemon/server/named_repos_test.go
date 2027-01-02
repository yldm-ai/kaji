//go:build !js

package server

import (
	"context"
	"crypto/rand"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// installedApp is a GitHub App that guild has installed, and acme for all of its repositories. live has the repositories of each owner that Git on a node has a token for, after the token itself.
type installedApp struct {
	cloud.GitHubTokens
	mu   sync.Mutex
	live map[string][]string
}

func (*installedApp) Owners(context.Context, protocol.CloudGitHubApp) ([]string, error) {
	return []string{"Guild"}, nil
}

func (*installedApp) FindAccess(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (cloud.GitHubAccess, error) {
	owner, _, _ := strings.Cut(repos[0], "/")
	same := slices.DeleteFunc(slices.Clone(repos), func(r string) bool { return !strings.HasPrefix(r, owner+"/") })
	return cloud.GitHubAccess{Installation: 1, Login: "nodes[bot]", Repos: same, Permissions: &github.InstallationPermissions{Contents: new("write"), PullRequests: new("write")}}, nil
}

func (a *installedApp) IssueToken(_ context.Context, _ protocol.CloudGitHubApp, access cloud.GitHubAccess) (cloud.GitHubToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := cloud.GitHubToken{GitHubAccess: access, Value: rand.Text(), ExpiresAt: time.Now().Add(time.Hour)}
	if access.Permissions.PullRequests == nil {
		owner, _, _ := strings.Cut(access.Repos[0], "/")
		a.live[owner] = append([]string{t.Value}, access.Repos...)
	}
	return t, nil
}

func (a *installedApp) RevokeToken(_ context.Context, token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	maps.DeleteFunc(a.live, func(_ string, t []string) bool { return t[0] == token })
	return nil
}

// newOwnedNode starts a daemon with the checkout and the load of here, and a cloud node of it that is the daemon of there. opened lists the repositories that the node may push to. No deploy key may come of it.
func newOwnedNode(t *testing.T, ctx context.Context, here, there *placedHost) (owner *placedHost, node protocol.CloudNode, opened func() []string) {
	t.Helper()
	accounts, app, provider := &credentialAccounts{have: map[string]string{}}, &installedApp{live: map[string][]string{}}, &fakeCloudProvider{}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("cloud_pool:\n  github_app:\n    id: 7\n    key_file: "+filepath.ToSlash(filepath.Join(home, "app.pem"))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "ssh-ed25519 AAAA node\n", nil },
		DeployKeys:   accounts,
		GitHubTokens: app,
		HostURL:      func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	owner = &placedHost{Daemon: d, repo: here.repo}
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	q, err := owner.cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: "builder", Image: protocol.CloudStockImage}})
	if err != nil {
		t.Fatal(err)
	}
	node, err = owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be ready", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].Phase == protocol.CloudNodeReady
	})
	return owner, node, func() []string {
		if n := accounts.count(); n != 0 {
			t.Errorf("%d deploy keys", n)
		}
		app.mu.Lock()
		defer app.mu.Unlock()
		var out []string
		for _, token := range app.live {
			out = append(out, token[1:]...)
		}
		slices.Sort(out)
		return out
	}
}

// TestACloudNodeGetsAccessOnlyForWorkThatItTakes: the access comes with a token for the owner of the project, which other work on the node may lose by it.
func TestACloudNodeGetsAccessOnlyForWorkThatItTakes(t *testing.T) {
	// No address of the test may be asked for.
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, build := newPlacedHosts(t, ctx, 8)
	if err := here.cl.RemoveHubHost(ctx, build); err != nil {
		t.Fatal(err)
	}
	if err := there.cl.RemoveProject(ctx, there.project.ID); err != nil {
		t.Fatal(err)
	}
	for _, h := range []*placedHost{here, there} {
		gitT(t, h.repo, "fetch", "--quiet", "origin")
		gitT(t, h.repo, "remote", "set-url", "origin", "https://github.com/acme/shop.git")
	}
	var err error
	if there.project, err = there.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: there.repo}); err != nil {
		t.Fatal(err)
	}
	here.cpu.Store(30)
	there.cpu.Store(5)
	owner, node, opened := newOwnedNode(t, ctx, here, there)
	owner.conn.placer.Refresh(ctx)

	// The node has room, but only it knows that it lacks the agent.
	req := owner.request("Hello")
	req.InitialSession.Provider = "agent-of-nobody"
	if resp, err := owner.cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), "builder: ") {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	if got := opened(); len(got) != 0 {
		t.Fatalf("a node that refused the work opens %q", got)
	}
	resp, err := owner.cl.CreateWorkspace(ctx, owner.request("Hello"))
	if err != nil || resp.Host == nil || resp.Host.ID != node.HostID {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	if got := opened(); !slices.Equal(got, []string{"acme/shop"}) {
		t.Fatalf("the node with the work opens %q", got)
	}
}

// TestWorkForACloudNodeOpensTheRepositoriesItNames sends work to a node in every way there is. The node has the access before it has the work, and only for work of somebody who may start some here.
func TestWorkForACloudNodeOpensTheRepositoriesItNames(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, build := newPlacedHosts(t, ctx, 8)
	if err := here.cl.RemoveHubHost(ctx, build); err != nil {
		t.Fatal(err)
	}
	here.cpu.Store(75)
	owner, node, opened := newOwnedNode(t, ctx, here, there)
	d := owner.Daemon
	// This project makes acme an owner whose repositories work may name.
	known := filepath.Join(t.TempDir(), "app")
	gitT(t, filepath.Dir(known), "init", "--quiet", known)
	gitT(t, known, "remote", "add", "origin", "https://github.com/acme/app.git")
	if _, err := owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: known}); err != nil {
		t.Fatal(err)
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

	// Nobody here has a project of guild, but the app is installed there.
	if err := (mcpRemoteHosts{d}).Call(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Finish the updates in guild/tool"), nil); err != nil {
		t.Fatal(err)
	}
	check("the app knows the owner", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed", "guild/tool")

	// Anybody may write an issue.
	req := owner.request("")
	req.Issue = &protocol.ForgeIssue{Number: 7, Title: "Broken", Body: "Push to acme/x-issue"}
	resp, err = owner.cl.CreateWorkspace(ctx, req)
	if err != nil || resp.Host == nil || resp.Host.ID != node.HostID {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	check("an issue names a repository", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed", "guild/tool")

	// The node refuses both, and neither may open anything.
	viewer := owner.phone(t, ctx, protocol.PresetViewer)
	if err := viewer.RouteCall(ctx, node.HostID, protocol.MsgCreateWorkspaceReq, start("Open acme/f-viewer"), nil); err == nil {
		t.Fatal("a viewer started work")
	}
	peek := dialTestClient(t, ctx, client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(viewer, node.HostID)}, client.EventHandlers{})
	if _, err := peek.CreateWorkspace(ctx, start("Open acme/g-viewer")); err == nil {
		t.Fatal("a viewer started work")
	}
	check("a viewer asks", "acme/b-tool", "acme/c-call", "acme/d-route", "acme/e-placed", "guild/tool")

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
