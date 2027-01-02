//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// CloudOptions replace the outside world of cloud nodes (tests).
type CloudOptions struct {
	Open        cloud.Opener
	Installable func(arch string) error
	Install     func(ctx context.Context, t sshtunnel.Target, progress func(string)) error
	Run         func(ctx context.Context, t sshtunnel.Target, script string) (string, error)
	Tokens      cloud.Tokens
	Fetch       func(ctx context.Context, t sshtunnel.Target, path string, w io.Writer) error
	DeployKeys  cloud.DeployKeys
	// GitHubTokens may be nil: then nodes get none.
	GitHubTokens cloud.GitHubTokens
	// HostURL replaces the address under which a node is registered.
	HostURL func(url string) string
	// PollInterval is cloud.Options.PollInterval.
	PollInterval time.Duration
}

// startCloud takes up the cloud nodes of this daemon.
func (d *Daemon) startCloud() error {
	o := cloud.Options{
		Store: d.store, Secrets: d.secrets, Hosts: cloudHosts{d}, Dir: filepath.Join(d.cfgMgr.HomeDir(), "cloud"), SalvageDir: filepath.Join(d.cfgMgr.HomeDir(), "cloud-salvage"), Logger: d.logger(),
		Tokens: cloud.NewEveryAPI(), DeployKeys: cloud.NewGitHub(), GitHubTokens: cloud.GitHubApp{}, GitIdentity: cloud.GitIdentity, Ledger: d.nodeCreds, Project: d.cloudProject, Pool: d.cloudPool,
		Open: cloud.Open, Installable: d.cloudInstallable, Install: d.cloudInstall, Run: sshtunnel.Run, RunLines: sshtunnel.RunLines, Fetch: sshtunnel.ReadFile,
		Config:       func() map[string]protocol.CloudProviderConfig { return d.cfgMgr.Config().Cloud },
		OnChange:     func() { d.broadcastSessionEvent(protocol.MsgCloudNodesChanged, struct{}{}) },
		OnEvent:      d.hostEvents.cloudEvent,
		OnCredential: d.hostEvents.nodeCredential,
		OnAlert:      d.hostEvents.budgetEvent,
		OnRefused:    d.hostEvents.cloudRefused,
	}
	if t := d.opts.Cloud; t != nil {
		// Without tokens and keys of its own a test gets none: the real ones would be created in the account of whoever runs it.
		o.Open, o.Installable, o.Install, o.Run, o.Fetch, o.Tokens, o.DeployKeys = t.Open, t.Installable, t.Install, t.Run, t.Fetch, t.Tokens, t.DeployKeys
		o.GitHubTokens, o.GitIdentity, o.PollInterval, o.RunLines = t.GitHubTokens, nil, t.PollInterval, nil
	}
	d.cloud = cloud.NewManager(o)
	return d.cloud.Start()
}

// cloudPool returns the pool's settings. A practice daemon has none that spend money.
func (d *Daemon) cloudPool() protocol.CloudPool {
	// Loading the config checked them already.
	cfg := d.cfgMgr.Config()
	pool, _, _ := cfg.CloudPool.Resolve(cfg.Cloud)
	pool.Enabled = pool.Enabled && !d.opts.StudioPractice
	return pool
}

// cloudProject returns the folder of the project that a cloud node is for, which chooses the node's image.
func (d *Daemon) cloudProject(project, repo string) (string, error) {
	if project == "" && repo == "" {
		return "", nil
	}
	projects, err := d.store.ListProjects()
	if err != nil {
		return "", err
	}
	var named []protocol.Project
	for _, p := range projects {
		if project == "" && gitremote.Same(p.RemoteURL, repo) || project != "" && (p.ID == project || p.Path == project) {
			return p.Path, nil
		}
		if project != "" && p.Name == project {
			named = append(named, p)
		}
	}
	switch {
	case project == "":
		return "", nil
	case len(named) == 0:
		return "", fmt.Errorf("this daemon has no project %q; see `kaji project ls`", project)
	case len(named) > 1:
		return "", fmt.Errorf("%d projects are called %q, use an ID or the folder of one; see `kaji project ls`", len(named), project)
	}
	return named[0].Path, nil
}

// cloudHosts lets the node manager register nodes as connected hosts, which is all that placement needs to use them.
type cloudHosts struct{ d *Daemon }

func (h cloudHosts) Add(id, name, url string) error {
	if t := h.d.opts.Cloud; t != nil && t.HostURL != nil {
		url = t.HostURL(url)
	}
	if _, err := h.d.hub.AddHost(protocol.ConnectedHost{ID: id, Name: name, URL: url}); err != nil {
		return err
	}
	h.d.conn.links.Sync()
	return nil
}

func (h cloudHosts) Remove(id string) error {
	err := h.d.hub.RemoveHost(id)
	h.d.conn.links.Sync()
	if errors.Is(err, protocol.ErrHostNotFound) {
		return nil
	}
	return err
}

func (h cloudHosts) CloudHosts() ([]string, error) {
	hosts, err := h.d.hub.ListHosts()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, c := range hosts {
		// One that another daemon told of is that daemon's to remove.
		if strings.HasPrefix(c.ID, "cloud-") && !c.FromFleet {
			ids = append(ids, c.ID)
		}
	}
	return ids, nil
}

func (h cloudHosts) Call(ctx context.Context, id, msgType string, req, out any) error {
	return h.d.conn.links.Call(ctx, id, msgType, req, out)
}

// cloudBootstrap describes how kaji gets onto a node: the same ways as onto an SSH host.
func (d *Daemon) cloudBootstrap(t sshtunnel.Target) sshtunnel.BootstrapOptions {
	remote := d.cfgMgr.Config().RemoteInstall
	opts := sshtunnel.BootstrapOptions{
		Target: t, Version: Version, URLTemplate: remote.URLTemplate, ChecksumURLTemplate: remote.ChecksumURLTemplate,
		Release: rollout.ForHost(d.cfgMgr.HomeDir(), Version), Service: true,
	}
	exe := cmp.Or(d.opts.WorkerBinary, resolvePTYWorkerBinary())
	if own, err := os.Executable(); exe == "" && err == nil && strings.TrimSuffix(filepath.Base(own), ".exe") == "kaji-cli" {
		// A build that a rollout or an update installed has this name.
		exe = own
	}
	if exe != "" {
		opts.Local, _ = sshtunnel.LocalCLI(exe, Version)
	}
	return opts
}

func (d *Daemon) cloudInstallable(arch string) error {
	node := sshtunnel.Platform{OS: "linux", Arch: arch}
	_, err := sshtunnel.PlanInstall(sshtunnel.ProbeResult{Platform: node}, d.cloudBootstrap(sshtunnel.Target{}))
	return err
}

func (d *Daemon) cloudInstall(ctx context.Context, t sshtunnel.Target, progress func(string)) error {
	_, err := sshtunnel.Bootstrap(ctx, d.cloudBootstrap(t), func(ev sshtunnel.BootstrapEvent) {
		if ev.Kind == "progress" {
			progress(ev.Message)
		}
	})
	return err
}

// handleCloudRPC serves cloud.*. The requests wait for a provider or a node, so they run off the client's read loop.
func (d *Daemon) handleCloudRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	serve := func(respType string, req any, fn func() (any, error)) {
		if req != nil {
			if err := json.Unmarshal(sm.Data, req); err != nil {
				d.sendSessionReply(client, respType, sm.RequestID, nil, err)
				return
			}
		}
		go func() {
			data, err := fn()
			d.sendSessionReply(client, respType, sm.RequestID, data, err)
		}()
	}
	switch sm.Type {
	case protocol.MsgCloudStatusReq:
		serve(protocol.MsgCloudStatusResp, nil, func() (any, error) {
			st, err := d.cloud.Status()
			costs := d.cloud.Costs()
			for i := range st.Nodes {
				st.Nodes[i].CostUSD = costs[st.Nodes[i].ID]
			}
			cfg := d.cfgMgr.Config()
			_, st.Pool.Settings, _ = cfg.CloudPool.Resolve(cfg.Cloud)
			return st, err
		})
	case protocol.MsgCloudLoginReq:
		var req protocol.CloudLoginRequest
		serve(protocol.MsgCloudLoginResp, &req, func() (any, error) {
			err := d.cloud.Login(ctx, req)
			if err == nil {
				// The stored credentials show nobody who replaced them.
				by := client.actor()
				d.logger().Info("cloud credentials were stored", "provider", req.Provider, "account", req.Account, "by", by.PrincipalID, "client", by.ClientType, "from", by.RemoteAddr)
			}
			return nil, err
		})
	case protocol.MsgCloudLogoutReq:
		var req protocol.CloudLogoutRequest
		serve(protocol.MsgCloudLogoutResp, &req, func() (any, error) { return nil, d.cloud.Logout(req) })
	case protocol.MsgCloudQuoteReq:
		var req protocol.CloudQuoteRequest
		serve(protocol.MsgCloudQuoteResp, &req, func() (any, error) { return d.cloud.Quote(ctx, req) })
	case protocol.MsgCloudApproveReq:
		var req protocol.CloudApproveRequest
		serve(protocol.MsgCloudApproveResp, &req, func() (any, error) {
			if d.opts.StudioPractice {
				return nil, errors.New("a practice daemon creates no cloud nodes")
			}
			return d.cloud.Approve(req)
		})
	case protocol.MsgCloudDestroyReq:
		var req protocol.CloudDestroyRequest
		serve(protocol.MsgCloudDestroyResp, &req, func() (any, error) { return nil, d.cloud.Destroy(ctx, req) })
	case protocol.MsgCloudImagesReq:
		var req protocol.CloudImagesRequest
		serve(protocol.MsgCloudImagesResp, &req, func() (any, error) { return d.cloud.Images(ctx, req) })
	case protocol.MsgCloudActivityReq:
		serve(protocol.MsgCloudActivityResp, nil, func() (any, error) { return d.cloudActivity(ctx) })
	case protocol.MsgCloudSalvageReq:
		serve(protocol.MsgCloudSalvageResp, nil, func() (any, error) { return d.cloudSalvage(ctx) })
	case protocol.MsgCloudSalvageStateReq:
		serve(protocol.MsgCloudSalvageStateResp, nil, func() (any, error) {
			state, err := d.unsavedState(ctx)
			return protocol.CloudSalvage{State: state}, err
		})
	default:
		return false
	}
	return true
}

// cloudActivity answers whether this machine could be destroyed without a loss.
func (d *Daemon) cloudActivity(ctx context.Context) (protocol.CloudActivity, error) {
	var a protocol.CloudActivity
	last, inspecting := d.gate.turnActivity()
	if at := d.sandbox.LastEnd(); at.After(last) {
		last = at
	}
	busy := d.daemonBusy()
	if busy.Busy {
		a.Working = append(a.Working, busy.Reasons...)
	}
	add := func(n int, one, many string) {
		if n == 1 {
			a.Working = append(a.Working, "1 "+one)
		} else if n > 1 {
			a.Working = append(a.Working, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(busy.DetachedTurns, "turn", "turns")
	add(busy.Terminals, "terminal", "terminals")
	add(len(d.scripts.Running()), "script", "scripts")
	add(d.sandbox.Active(), "command for another host", "commands for other hosts")
	load := d.hostLoad(ctx)
	a.DiskFull = load.Reason == protocol.PlacementDisk
	add(load.Queued, "queued message or run", "queued messages or runs")
	add(load.Reserved, "session about to start", "sessions about to start")
	schedules, err := d.store.ListSchedules()
	if err != nil {
		return a, err
	}
	active := 0
	for _, s := range schedules {
		if !s.Paused && !s.Completed {
			active++
		}
	}
	add(active, "active schedule", "active schedules")
	turns := busy.RunningTurns + busy.DetachedTurns
	reasons := 0
	for _, n := range []int{busy.RunningTurns, busy.DetachedTurns} {
		if n > 0 {
			reasons++
		}
	}
	a.OnlyInspecting = turns > 0 && turns == inspecting && len(a.Working) == reasons
	// Not since the daemon started: each update of Kaji restarts it, and a node that is updated more often than its idle time would never go. Nor by UpdatedAt of the sessions, which changes when somebody only reads one.
	a.QuietSeconds = max(int64(time.Since(last).Seconds()), 0)
	for _, s := range d.sessions.List("", false) {
		if goesOnLater(s) {
			a.Waiting = append(a.Waiting, cmp.Or(s.Title, s.ID))
		}
	}
	if len(a.Working) > 0 {
		return a, nil
	}
	places, err := d.unsavedPlaces(ctx)
	if d.freshenRemotes(ctx, places) {
		places, err = d.unsavedPlaces(ctx)
	}
	for _, p := range places {
		a.Unsaved = append(a.Unsaved, p.what)
	}
	return a, err
}

// goesOnLater reports whether a session without a turn is still needed: it waits for an answer or for somebody to resume it, for its usage limit to reset, or for the time of a message. A proposal beside work that is done does not count, nor does a session that never had a message.
func goesOnLater(s protocol.SessionSnapshot) bool {
	if s.Archived || s.Labels[protocol.InspectionLabel] == "true" {
		return false
	}
	if len(s.LaterMessages) > 0 {
		return true
	}
	s.MoveProposal, s.SkillProposal, s.RuleProposals = nil, nil, nil
	switch protocol.SessionHookState(s) {
	case protocol.HookStateNeedsInput, protocol.HookStateBlocked, protocol.HookStateWaitingReset:
		return true
	case protocol.HookStateWaitingInput:
		return s.LastSequence > 0
	}
	return false
}

// freshenRemotes fetches the default branch of the repositories with commits that no remote has, as these may have been merged since the last fetch. It reports whether it fetched any.
func (d *Daemon) freshenRemotes(ctx context.Context, places []unsavedPlace) bool {
	var wg sync.WaitGroup
	var fetched atomic.Bool
	seen := map[string]bool{}
	for _, p := range places {
		if len(p.trees) == 0 || seen[p.trees[0]] || !strings.HasPrefix(p.what, git.UnpushedCommits) {
			continue
		}
		repo := p.trees[0]
		seen[repo] = true
		// At once, since the owner of the node waits only so long, and a remote that does not answer takes 10 seconds.
		wg.Go(func() {
			ok, err := d.git.FreshenDefaultBranch(ctx, repo)
			if ok {
				fetched.Store(true)
			}
			if err != nil {
				d.logger().Info("fetch the default branch to look for unpushed commits in it", "repository", repo, "error", err)
			}
		})
	}
	wg.Wait()
	return fetched.Load()
}

// toolDirs are where agents and tools keep their own settings and caches, which a new machine makes again.
var toolDirs = map[string]bool{".claude": true, ".codex": true, ".config": true, ".kaji": true, ".cache": true, ".local": true, ".npm": true, ".gemini": true, ".grok": true, ".antigravity": true, ".git-credentials": true, ".gitconfig": true}

// homeDepth is how many folders below a home folder may lie between it and a repository that an agent cloned there.
const homeDepth = 3

// homeRepos lists the repositories below a home folder, without the hidden folders, which are those of tools.
func homeRepos(home string) (repos []string) {
	_ = filepath.WalkDir(home, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if path == home {
			return nil
		}
		if name := e.Name(); strings.HasPrefix(name, ".") || name == "node_modules" {
			return filepath.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			repos = append(repos, path)
			return filepath.SkipDir
		}
		if rel, _ := filepath.Rel(home, path); strings.Count(rel, string(filepath.Separator)) >= homeDepth-1 {
			return filepath.SkipDir
		}
		return nil
	})
	return repos
}

// isWithin reports whether path is dir or lies below it.
func isWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func realPath(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// unsavedPlaces lists the checkouts of all projects and workspaces, the worktrees that agents made themselves and the repositories in folders that Git ignores included, whose content exists nowhere else. The home folder is no project, even when a session ran in it: only the repositories in it count, not its loose files and the folders of tools.
func (d *Daemon) unsavedPlaces(ctx context.Context) ([]unsavedPlace, error) {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return nil, err
	}
	var out []unsavedPlace
	seen := map[string]bool{}
	home, _ := os.UserHomeDir()
	home = realPath(home)
	var check func(dir string)
	check = func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		others := othersIn(dir)
		if errors.Is(err, os.ErrNotExist) || err == nil && !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !toolDirs[e.Name()] && !others(e) }) {
			return
		}
		if gitDir, _ := resolveGitDirs(dir); gitDir == "" {
			real := realPath(dir)
			if isWithin(real, home) {
				for _, repo := range homeRepos(home) {
					check(repo)
				}
				return
			}
			if rel, err := filepath.Rel(home, real); err == nil && toolDirs[strings.Split(rel, string(filepath.Separator))[0]] {
				return
			}
			out = append(out, unsavedPlace{what: "files in " + dir + ", which is not a Git repository", dir: dir})
			return
		}
		trees, err := d.git.ListWorktrees(ctx, dir)
		if err != nil || len(trees) == 0 {
			out = append(out, unsavedPlace{what: "unknown changes in " + dir, dir: dir})
			return
		}
		// Git lists the main checkout first.
		var paths []string
		for _, tree := range trees {
			if _, err := os.Stat(tree.Path); err == nil || tree == trees[0] {
				paths = append(paths, tree.Path)
			}
		}
		for _, tree := range trees {
			if tree != trees[0] && seen[tree.Path] {
				continue
			}
			if _, err := os.Stat(tree.Path); err != nil {
				continue
			}
			seen[tree.Path] = true
			work, err := d.git.UnsavedWork(ctx, tree.Path, trees[0].Path)
			if err != nil {
				work = []string{"unknown changes"}
			}
			for _, w := range work {
				out = append(out, unsavedPlace{what: w + " in " + tree.Path, dir: tree.Path, trees: paths})
			}
			if tree.Bare {
				continue
			}
			nested := d.git.HiddenRepositories(ctx, tree.Path)
			if nested.Unknown {
				out = append(out, unsavedPlace{what: "folders that could not be searched for repositories in " + tree.Path, dir: tree.Path, unsearched: true})
			}
			for _, rel := range nested.Unsaved {
				inside := filepath.Join(tree.Path, filepath.FromSlash(rel))
				// The worktrees of this repository answer for themselves.
				if !slices.ContainsFunc(paths, func(p string) bool { return samePath(p, inside) }) {
					check(inside)
				}
			}
			for _, rel := range nested.Unreadable {
				inside := filepath.Join(tree.Path, filepath.FromSlash(rel))
				if !slices.ContainsFunc(paths, func(p string) bool { return samePath(p, inside) }) && !seen[inside] {
					seen[inside] = true
					out = append(out, unsavedPlace{what: "unknown changes in " + inside, dir: inside})
				}
			}
		}
	}
	for _, p := range projects {
		check(p.Path)
	}
	for _, w := range workspaces {
		check(w.Cwd)
	}
	return out, ctx.Err()
}
