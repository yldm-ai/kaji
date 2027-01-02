//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// fakeCloudProvider has room for one machine, which is a second daemon of the test.
type fakeCloudProvider struct {
	mu      sync.Mutex
	running bool
}

func (p *fakeCloudProvider) Offer(_ context.Context, s protocol.CloudNodeSpec) (cloud.Offer, error) {
	return cloud.Offer{Spec: s, Arch: "amd64", Image: "ubuntu", Price: protocol.CloudPrice{Known: true, Hourly: 0.1, Currency: "USD"}}, nil
}

func (p *fakeCloudProvider) Create(context.Context, cloud.Request) error { return p.set(true) }

func (p *fakeCloudProvider) Destroy(context.Context, cloud.Request) error { return p.set(false) }

func (p *fakeCloudProvider) set(running bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running = running
	return nil
}

func (p *fakeCloudProvider) Find(context.Context, cloud.Request) (*cloud.Machine, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running {
		return nil, nil
	}
	return &cloud.Machine{Address: "203.0.113.7"}, nil
}

// TestCloudNodeJoinsPlacement approves a node, places work on it and destroys it, with a second daemon in place of the machine.
func TestCloudNodeJoinsPlacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, build := newPlacedHosts(t, ctx, 4)
	if err := here.cl.RemoveHubHost(ctx, build); err != nil {
		t.Fatal(err)
	}
	// Before the daemon reads its load for the first time, since it smooths the readings.
	here.cpu.Store(75)
	provider := &fakeCloudProvider{}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:      func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	owner := &placedHost{Daemon: d, repo: here.repo}
	changed := make(chan struct{}, 100)
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgCloudNodesChanged {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	}})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}

	quote := protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: "builder"}}
	if _, err := owner.cl.CloudQuote(ctx, quote); err == nil {
		t.Fatal("a quote without credentials")
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	q, err := owner.cl.CloudQuote(ctx, quote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.05, Currency: "USD"}); err == nil || provider.running {
		t.Fatalf("another price was approved: %v", err)
	}
	node, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be ready", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 1 && st.Nodes[0].Phase == protocol.CloudNodeReady
	})
	select {
	case <-changed:
	default:
		t.Error("clients were not told about the node")
	}

	if st, err := owner.cl.CloudStatus(ctx); err != nil || st.Nodes[0].CostUSD == nil {
		t.Errorf("the list does not say what the node has cost: %+v %v", st.Nodes, err)
	}

	d.conn.placer.Refresh(ctx)
	resp, err := owner.cl.CreateWorkspace(ctx, owner.request(waitsForever))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host == nil || resp.Host.ID != node.HostID || resp.Host.Name != "builder" {
		t.Fatalf("placed on %+v, want the cloud node", resp.Host)
	}

	if err := owner.cl.RemoveHubHost(ctx, node.HostID); err == nil || !strings.Contains(err.Error(), "kaji cloud destroy") {
		t.Fatalf("the host of a machine that costs money was removed: %v", err)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder"}); err == nil || !strings.Contains(err.Error(), "working") {
		t.Fatalf("a working node was destroyed: %v", err)
	}
	// A node that is up but does not answer loses its tasks after a while.
	list, err := d.fleetHosts()
	if err != nil {
		t.Fatal(err)
	}
	task := waitTask(t, d, resp.Session.ID, "the task on the node", hasStatus(protocol.TaskRunning))
	now := time.Now()
	d.tasks.syncMu.Lock()
	d.tasks.hosts[node.HostID].offlineSince = now
	d.tasks.syncMu.Unlock()
	if why := d.tasks.lostBecause(task, list, now.Add(taskLostAfter-time.Second)); why != "" {
		t.Errorf("lost too early: %s", why)
	}
	if why := d.tasks.lostBecause(task, list, now.Add(taskLostAfter)); !strings.Contains(why, "builder has not answered since") {
		t.Errorf("not lost: %q", why)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder", Force: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to be gone", func() bool {
		st, err := owner.cl.CloudStatus(ctx)
		return err == nil && len(st.Nodes) == 0
	})
	hosts, err := owner.cl.ListHubHosts(ctx)
	if err != nil || len(hosts) != 0 || provider.running {
		t.Fatalf("hosts = %+v %v, machine running = %v", hosts, err, provider.running)
	}
	d.tasks.settleLost(time.Now())
	if r := ledgerTask(t, d, resp.Session.ID); r.Status != protocol.TaskArchived || !strings.Contains(r.Failure, "is gone") {
		t.Errorf("the task of the destroyed node: %+v", r)
	}
}

// TestCloudActivity asks a daemon what a node's owner asks before it destroys the node.
func TestCloudActivity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, there, _ := newPlacedHosts(t, ctx, 4)
	activity := func() protocol.CloudActivity {
		t.Helper()
		var a protocol.CloudActivity
		if err := there.cl.Call(ctx, protocol.MsgCloudActivityReq, nil, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	unsaved := func(want string) {
		t.Helper()
		a := activity()
		if got := strings.Join(a.Unsaved, "\n"); len(a.Working) != 0 || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Fatalf("activity = %+v, want %q unsaved", a, want)
		}
	}
	gitT(t, there.repo, "pull", "--quiet", "origin", "main")
	unsaved("")
	for gb, full := range map[int64]bool{2: true, 80: false} {
		if there.diskFree.Store(gb); activity().DiskFull != full {
			t.Fatalf("%d GB free: full = %v", gb, !full)
		}
	}

	// An agent made this worktree itself; the daemon has no workspace for it.
	tree := filepath.Join(filepath.Dir(there.repo), "side")
	gitT(t, there.repo, "worktree", "add", "--quiet", "-b", "side", tree)
	unsaved("")
	if err := os.WriteFile(filepath.Join(tree, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Git names the directory without the links on the way to it, such as macOS's /var.
	resolved, err := filepath.EvalSymlinks(tree)
	if err != nil {
		t.Fatal(err)
	}
	unsaved("uncommitted changes in " + resolved)
	gitT(t, tree, "add", ".")
	gitT(t, tree, "commit", "--quiet", "-m", "new")
	unsaved("commits on no remote")
	// Somebody rebased it into main, so that the same patch has another hash there.
	other := filepath.Join(filepath.Dir(there.repo), "other")
	gitT(t, there.repo, "clone", "--quiet", gitT(t, there.repo, "remote", "get-url", "origin"), other)
	gitT(t, other, "config", "user.email", "test@kaji.dev")
	gitT(t, other, "config", "user.name", "Kaji Test")
	gitT(t, other, "commit", "--quiet", "--allow-empty", "-m", "before it")
	gitT(t, other, "fetch", "--quiet", tree, "side")
	gitT(t, other, "cherry-pick", "FETCH_HEAD")
	gitT(t, other, "push", "--quiet", "origin", "main")
	gitT(t, there.repo, "fetch", "--quiet", "origin")
	unsaved("")
	gitT(t, tree, "push", "--quiet", "origin", "side")
	unsaved("")

	plain := filepath.Join(filepath.Dir(there.repo), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := there.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: plain}); err != nil {
		t.Fatal(err)
	}
	unsaved("")
	if err := os.WriteFile(filepath.Join(plain, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	unsaved("not a Git repository")

	// A schedule keeps the node for its next run, and one that ran for the last time has none.
	next := time.Now().Add(time.Hour)
	for completed, want := range map[bool]int{true: 0, false: 1} {
		sc := protocol.Schedule{ID: "once", Name: "once", EveryMs: time.Hour.Milliseconds(), NextRunAt: &next, Completed: completed}
		if _, err := there.store.SaveSchedule(sc); err != nil {
			t.Fatal(err)
		}
		if got := activity().Working; len(got) != want {
			t.Errorf("completed = %v: the node works on %q", completed, got)
		}
		if err := there.store.DeleteSchedule(sc.ID); err != nil {
			t.Fatal(err)
		}
	}

	// An update restarts the daemon, which is no work.
	if quiet := time.Duration(activity().QuietSeconds) * time.Second; quiet < time.Since(there.startedAt)+time.Hour {
		t.Errorf("a node without sessions was quiet for %v only", quiet)
	}

	req := there.request(waitsForever)
	req.Placement = nil
	if _, err := there.cl.CreateWorkspace(ctx, req); err != nil {
		t.Fatal(err)
	}
	if quiet := activity().QuietSeconds; quiet > 60 {
		t.Errorf("a session changed %d seconds ago", quiet)
	}
	waitFor(t, 10*time.Second, "the turn to count as work", func() bool { return len(activity().Working) > 0 })
}

// TestCloudActivityOfTheHomeFolder: a session that ran in the home folder must not keep a paid machine alive for the files of its tools, but a repository there may.
func TestCloudActivityOfTheHomeFolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d, err := Start(Options{HomeDir: filepath.Join(home, ".kaji"), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	write := func(rel string) {
		t.Helper()
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unsaved := func() string {
		t.Helper()
		work, err := d.cloudActivity(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(work.Unsaved, "\n")
	}
	for _, rel := range []string{".claude/projects/a.jsonl", ".config/everyapi/credentials.json", ".cache/go/x", ".bashrc", "notes.txt"} {
		write(rel)
	}
	for _, dir := range []string{home, filepath.Join(home, ".claude", "projects")} {
		if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if got := unsaved(); got != "" {
		t.Fatalf("the home folder counts as work: %s", got)
	}
	// Tools check out repositories of their own, such as plugins.
	gitT(t, home, "init", "--quiet", filepath.Join(home, ".cache", "plugin"))
	write(".cache/plugin/new.txt")
	repo := filepath.Join(home, "src", "shop")
	gitT(t, home, "init", "--quiet", "-b", "main", repo)
	if got := unsaved(); got != "" {
		t.Fatalf("an empty repository counts as work: %s", got)
	}
	write("src/shop/main.go")
	if got := unsaved(); !strings.Contains(got, "uncommitted changes in ") || strings.Contains(got, "plugin") {
		t.Errorf("unsaved = %q, want only the changes of the repository", got)
	}
}

// TestCloudRequestsThatChangeNeedManage: tokens with less than the right to manage the daemon can read about nodes at most.
func TestCloudRequestsThatChangeNeedManage(t *testing.T) {
	for _, msg := range []string{protocol.MsgCloudLoginReq, protocol.MsgCloudLogoutReq, protocol.MsgCloudQuoteReq, protocol.MsgCloudApproveReq, protocol.MsgCloudDestroyReq, protocol.MsgCloudSalvageReq, protocol.MsgCloudSalvageStateReq} {
		if got := inboundPermissions[msg]; len(got) != 1 || got[0] != protocol.PermDaemonManage {
			t.Errorf("%s needs %v", msg, got)
		}
	}
}

// TestPoolMakesANodeForWaitingWork: no host has room, so the approved pool creates a node, and the work starts there without anybody doing more.
func TestPoolMakesANodeForWaitingWork(t *testing.T) {
	t.Run("on a new branch", func(t *testing.T) { poolMakesANode(t, func(*protocol.CreateWorkspaceRequest) {}) })
	t.Run("on a pull request", func(t *testing.T) {
		ws := poolMakesANode(t, func(req *protocol.CreateWorkspaceRequest) {
			req.WorktreeAction, req.PRNumber = protocol.WorktreeActionCheckout, 7
			req.CheckoutSource = &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 7}
		})
		if _, err := os.Stat(filepath.Join(ws.Cwd, "seven.txt")); err != nil {
			t.Errorf("the node has not checked out the pull request: %v", err)
		}
	})
}

// poolMakesANode starts work that edit changes while its only host is busy, and returns the workspace it got on the node that the pool made.
func poolMakesANode(t *testing.T, edit func(*protocol.CreateWorkspaceRequest)) protocol.Workspace {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	here.pullRequest(t, 7, "seven.txt")
	here.cpu.Store(100)
	provider := &fakeCloudProvider{}
	home := t.TempDir()
	// The second daemon stands for the machine and has no EveryAPI.
	config := "cloud_pool:\n  enabled: true\n  types: {t3.large: 0.1}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:      func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var mu sync.Mutex
	var said []string
	owner := &placedHost{Daemon: d, repo: here.repo}
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnPlacementUpdate: func(u protocol.PlacementUpdate) {
		mu.Lock()
		defer mu.Unlock()
		said = append(said, u.Message)
	}})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	req := owner.request(waitsForever)
	req.IdempotencyKey, req.Subscribe = "task-1", true
	edit(&req)
	resp, err := owner.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	st, err := owner.cl.CloudStatus(ctx)
	if err != nil || len(st.Nodes) != 1 || !st.Nodes[0].Pool || resp.Host == nil || resp.Host.ID != st.Nodes[0].HostID {
		t.Fatalf("placed on %+v, nodes = %+v, %v", resp.Host, st.Nodes, err)
	}
	if !st.Pool.Enabled || st.Providers[0].Budget == nil || st.Providers[0].Budget.HourlyUSD <= 0.1 || len(st.Pool.Settings) == 0 {
		t.Fatalf("pool = %+v", st.Pool)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(said, "\n"), "Queued until a new cloud node is ready") {
		t.Errorf("said %q", said)
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: st.Nodes[0].ID, Force: true}); err != nil {
		t.Fatal(err)
	}
	return resp.Workspace
}

// TestQueuedWorkerWorkGrowsAConfiguredGCPNode: work asked for by a worker may
// outlive the worker's current host list, so a full fleet still grows a pool
// node and accepts that node when it becomes reachable through the control
// computer.
func TestQueuedWorkerWorkGrowsAConfiguredGCPNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(100)
	home := t.TempDir()
	config := "cloud:\n  gcp:\n    daily_budget_usd: 500\ncloud_pool:\n  enabled: true\n  types: {e2-standard-2: 0.1}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := &fakeCloudProvider{}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:      func(string) string { return there.WSURL() },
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
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "gcp", Credentials: map[string]string{"serviceAccount": "fake-gcp-key"}}); err != nil {
		t.Fatal(err)
	}
	req := owner.request(waitsForever)
	want := protocol.HostReserveRequest{Provider: "demo"}
	if !d.describeMove(ctx, &req, &want) {
		t.Fatal("the workspace cannot move")
	}
	job := &placeJob{
		want:    want,
		movable: true,
		askedBy: []string{"worker-that-cannot-reach-the-new-node"},
		pushed:  func() bool { return true },
		news:    d.placementNews(func(protocol.PlacementUpdate) {}),
		work:    d.hostEvents.place(req, want.Provider),
	}
	defer job.work.done(protocol.CreateWorkspaceResponse{}, nil, false)
	h, _, _, err := d.chooseHost(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	if h.ID == "" || !d.cloud.OwnsHost(h.ID) {
		t.Fatalf("placed on %+v, want a cloud node", h)
	}
	st, err := owner.cl.CloudStatus(ctx)
	if err != nil || len(st.Nodes) != 1 || st.Nodes[0].Spec.Provider != "gcp" {
		t.Fatalf("cloud nodes = %+v, %v; want one GCP node", st.Nodes, err)
	}
}

// TestQueuedWorkStartsOnANewNodeWithoutItsClient rebuilds 2026-12-27: the client gave up while the node was still being set up, and the work was gone when the node was ready.
func TestQueuedWorkStartsOnANewNodeWithoutItsClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(100)
	home := t.TempDir()
	config := "cloud_pool:\n  enabled: true\n  types: {t3.large: 0.1}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	setUp := make(chan struct{})
	finish := sync.OnceFunc(func() { close(setUp) })
	provider := &fakeCloudProvider{}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install: func(ctx context.Context, _ sshtunnel.Target, _ func(string)) error {
			select {
			case <-setUp:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		Run:     func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL: func(string) string { return there.WSURL() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	t.Cleanup(finish)
	owner := &placedHost{Daemon: d, repo: here.repo}
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: here.repo}); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}

	var log placementLog
	caller := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, log.handlers())
	req := owner.request(waitsForever)
	req.IdempotencyKey, req.Subscribe = "run-1", true
	gone := make(chan error, 1)
	go func() {
		_, err := caller.CreateWorkspace(ctx, req)
		gone <- err
	}()
	waitFor(t, 20*time.Second, "the node to be on its way", func() bool { return log.has("Queued until a new cloud node is ready (") })
	_ = caller.Close()
	if err := <-gone; err == nil {
		t.Fatal("the client got an answer before the node was ready")
	}
	res, err := owner.cl.ListTasks(ctx, protocol.TaskListRequest{})
	if err != nil || len(res.Tasks) != 1 || res.Tasks[0].Status != protocol.TaskQueued || res.Tasks[0].Prompt != waitsForever {
		t.Fatalf("tasks while the work waits: %+v, %v", res.Tasks, err)
	}
	id := res.Tasks[0].ID
	if !log.has(id) {
		t.Errorf("the client was not told the task: %q", log.said)
	}
	if l := d.tasks.summary(time.Now()); l == nil || len(l.Tasks) != 1 || l.Tasks[0].ID != id || l.Counts[protocol.TaskQueued] != 1 {
		t.Errorf("the digest has %+v", l)
	}

	finish()
	r := waitTask(t, d, id, "the session on the new node", func(r protocol.TaskRecord) bool { return r.SessionID != "" })
	if r.ContinuedOn != there.ServerID() && r.ServerID != there.ServerID() {
		t.Errorf("the task went to %+v", r)
	}
	if _, ok := there.sessions.Get(r.SessionID); !ok {
		t.Errorf("the node has no session %s", r.SessionID)
	}
	waitFor(t, 10*time.Second, "the queue to be empty", func() bool {
		list, err := d.store.ListQueuedPlacements()
		return err == nil && len(list) == 0
	})

	st, err := owner.cl.CloudStatus(ctx)
	if err != nil || len(st.Nodes) != 1 {
		t.Fatalf("nodes = %+v, %v", st.Nodes, err)
	}
	// The wait for room begins again with each node that comes up, but not with one that was there.
	var seen map[string]bool
	with := protocol.PlacementStatus{Hosts: []protocol.PlacementHost{{Name: "here"}, {ID: st.Nodes[0].HostID}}}
	if d.newNode(&seen, protocol.PlacementStatus{Hosts: with.Hosts[:1]}) || !d.newNode(&seen, with) || d.newNode(&seen, with) {
		t.Error("a node that came up counts other than once")
	}
	if seen = nil; d.newNode(&seen, with) {
		t.Error("a node that was there from the start counts as new")
	}
	if err := owner.cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: st.Nodes[0].ID, Force: true}); err != nil {
		t.Fatal(err)
	}
}

// A name that two projects share does not choose the image of a cloud node, whose machine would come with the tools of the wrong one.
func TestCloudProjectByName(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	for _, p := range []protocol.Project{{ID: "p1", Name: "api", Path: "/work/api"}, {ID: "p2", Name: "api", Path: "/old/api"}, {ID: "p3", Name: "web", Path: "/work/web"}} {
		if _, err := d.store.SaveProject(p); err != nil {
			t.Fatal(err)
		}
	}
	for ref, want := range map[string]string{"web": "/work/web", "p2": "/old/api", "/work/api": "/work/api"} {
		if got, err := d.cloudProject(ref, ""); err != nil || got != want {
			t.Errorf("%q = %q, %v, want %q", ref, got, err, want)
		}
	}
	for _, ref := range []string{"api", "attic"} {
		if got, err := d.cloudProject(ref, ""); err == nil {
			t.Errorf("%q = %q", ref, got)
		}
	}
}

func TestCloudHostsAreTheOwnOnes(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	for _, h := range []protocol.ConnectedHost{{ID: "cloud-own"}, {ID: "cloud-of-another", FromFleet: true}, {ID: "host-1"}} {
		h.Name, h.URL = h.ID, "ws://127.0.0.1:1/"+h.ID
		if _, err := d.store.SaveConnectedHost(h); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := (cloudHosts{d}).CloudHosts(); err != nil || !slices.Equal(ids, []string{"cloud-own"}) {
		t.Fatalf("hosts of nodes = %v %v, want cloud-own only", ids, err)
	}
}

func TestCloudHostsRemoveIsIdempotent(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	if err := d.store.DeleteConnectedHost("cloud-missing"); !errors.Is(err, protocol.ErrHostNotFound) {
		t.Fatalf("DeleteConnectedHost(missing) = %v, want ErrHostNotFound", err)
	}
	hosts := cloudHosts{d}
	if err := hosts.Remove("cloud-missing"); err != nil {
		t.Fatalf("Remove(missing) = %v, want nil", err)
	}
	if err := hosts.Add("cloud-abc", "builder", "ws://127.0.0.1:1/ws"); err != nil {
		t.Fatal(err)
	}
	if err := hosts.Remove("cloud-abc"); err != nil {
		t.Fatalf("first Remove = %v, want nil", err)
	}
	if err := hosts.Remove("cloud-abc"); err != nil {
		t.Fatalf("second Remove = %v, want nil", err)
	}
	list, err := d.store.ListConnectedHosts()
	if err != nil || len(list) != 0 {
		t.Fatalf("connected hosts = %+v %v, want empty", list, err)
	}
}

// TestGoesOnLater: what keeps a cloud node is a session that somebody or the clock brings back, and not one that is done.
func TestGoesOnLater(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	for name, c := range map[string]struct {
		snap protocol.SessionSnapshot
		want bool
	}{
		"done":        {protocol.SessionSnapshot{LastSequence: 9}, false},
		"failed":      {protocol.SessionSnapshot{LastSequence: 9, Status: protocol.SessionStatusError}, false},
		"empty":       {protocol.SessionSnapshot{}, false},
		"question":    {protocol.SessionSnapshot{LastSequence: 9, PendingQuestions: []protocol.SessionQuestionRequest{{}}}, true},
		"blocked":     {protocol.SessionSnapshot{LastSequence: 9, Progress: &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Since: soon}}}}, true},
		"archived":    {protocol.SessionSnapshot{LastSequence: 9, Archived: true, PendingQuestions: []protocol.SessionQuestionRequest{{}}}, false},
		"inspection":  {protocol.SessionSnapshot{LastSequence: 9, Labels: map[string]string{protocol.InspectionLabel: "true"}, PendingQuestions: []protocol.SessionQuestionRequest{{}}}, false},
		"cut off":     {protocol.SessionSnapshot{LastSequence: 9, LastError: "the daemon stopped"}, true},
		"paused goal": {protocol.SessionSnapshot{LastSequence: 9, Goal: &protocol.SessionGoal{Status: protocol.GoalPaused}}, true},
		"usage limit": {protocol.SessionSnapshot{LastSequence: 9, Status: protocol.SessionStatusError, UsageLimit: &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &soon}}, true},
		"later":       {protocol.SessionSnapshot{LastSequence: 9, LaterMessages: []protocol.LaterMessage{{SendAt: soon}}}, true},
		"proposal":    {protocol.SessionSnapshot{LastSequence: 9, MoveProposal: &protocol.SessionMoveProposal{}}, false},
	} {
		if got := goesOnLater(c.snap); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
