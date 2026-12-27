//go:build !js

package server

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNewWorkFollowsTheGitDefaults(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	repo := func(name string, branches ...string) string {
		dir := filepath.Join(home, name)
		gitT(t, home, "init", "--quiet", "-b", "main", dir)
		runGitCmd(t, dir, "commit", "--quiet", "--allow-empty", "-m", "first")
		for _, b := range branches {
			gitT(t, dir, "checkout", "--quiet", "-b", b)
			runGitCmd(t, dir, "commit", "--quiet", "--allow-empty", "-m", "on "+b)
		}
		gitT(t, dir, "checkout", "--quiet", "main")
		return dir
	}
	shop, site := repo("shop", "develop"), repo("site")
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	project := func(dir string) protocol.Project {
		t.Helper()
		p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	base := func(id string) string {
		p, _, err := d.store.GetProject(id)
		if err != nil {
			t.Fatal(err)
		}
		return p.DefaultBranch
	}
	old := project(shop)
	if old.DefaultBranch != "main" {
		t.Fatalf("without a choice the base is %q", old.DefaultBranch)
	}

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []protocol.WorktreesConfig{{BranchPrefix: "my work/"}, {BranchPrefix: "-x/"}, {BranchPrefix: "a//"}, {BranchPrefix: strings.Repeat("a", protocol.MaxBranchPrefix+1)}, {Base: "a..b"}, {Base: "HEAD"}} {
		next := cfg
		next.Worktrees = bad
		if _, err := cl.SetDaemonConfig(ctx, next); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	cfg.Worktrees = protocol.WorktreesConfig{BranchPrefix: " evan/ ", Base: "develop", PushAfterCommit: true}
	saved, err := cl.SetDaemonConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := (protocol.WorktreesConfig{BranchPrefix: "evan/", Base: "develop", PushAfterCommit: true}); saved.Worktrees != want {
		t.Fatalf("saved %+v", saved.Worktrees)
	}
	waitFor(t, 10*time.Second, "the project that was there to follow", func() bool { return base(old.ID) == "develop" })
	if p := project(site); p.DefaultBranch != "main" {
		t.Errorf("a repository without the branch has the base %q", p.DefaultBranch)
	}

	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: old.ID, Title: "Fix the cart", CreateWorktree: true})
	if err != nil {
		t.Fatal(err)
	}
	ws := made.Workspace
	if ws.BaseBranch != "develop" || !strings.HasPrefix(ws.Branch, "evan/fix-the-cart-") {
		t.Errorf("the workspace is on %q from %q", ws.Branch, ws.BaseBranch)
	}
	if got, want := gitT(t, ws.Cwd, "rev-parse", "HEAD"), gitT(t, shop, "rev-parse", "develop"); got != want {
		t.Errorf("the work starts from %s, want %s", got, want)
	}
	tree, err := cl.CreateWorktree(ctx, shop, "evan/plain", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gitT(t, tree, "rev-parse", "HEAD"), gitT(t, shop, "rev-parse", "develop"); got != want {
		t.Errorf("a worktree without a base starts from %s, want %s", got, want)
	}

	// A client that knows only the folder sends the rest not at all, and one with an old copy of a project sends the base it had.
	if err := cl.Call(ctx, protocol.MsgDaemonConfigSetReq, map[string]any{"worktrees": map[string]any{"root": ""}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Worktrees; got != saved.Worktrees {
		t.Errorf("an older client changed the defaults to %+v", got)
	}

	cfg.Worktrees = protocol.WorktreesConfig{}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the project to go back to its own default branch", func() bool { return base(old.ID) == "main" })
}
