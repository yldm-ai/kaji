//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// jevCalls passes requests on to EveryAPI and keeps the address and the model of each.
type jevCalls struct {
	mu    sync.Mutex
	calls []string
}

func (c *jevCalls) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	var asked struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &asked); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.calls = append(c.calls, r.URL.String()+" "+asked.Model)
	c.mu.Unlock()
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	return http.DefaultTransport.RoundTrip(r)
}

// TestLiveJevPlacement asks the real Jev about work for a fleet of daemons: empty hosts take it, full ones get no more, and what is queued makes the pool grow. Only the cloud machine is another daemon of the test, so it creates nothing that costs money.
func TestLiveJevPlacement(t *testing.T) {
	if os.Getenv("KAJI_LIVE_JEV") != "1" {
		t.Skip("opt in with KAJI_LIVE_JEV=1 and EVERYAPI_CREDENTIALS=<credentials.json> to ask the real Jev")
	}
	if os.Getenv("EVERYAPI_CREDENTIALS") == "" {
		t.Fatal("EVERYAPI_CREDENTIALS is not set, and the test has a home folder of its own")
	}

	t.Run("queued work grows the pool", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		all := startPlacedHosts(t, ctx, 1, "idle", "node")
		idle, node := all[0], all[1]
		cfg, err := node.cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Placement.MaxSessions = 2
		if _, err := node.cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		owner, calls := startLiveJevOwner(t, ctx, idle, node, 1)
		owner.link(t, ctx, "Idle Server", idle)
		owner.conn.placer.Refresh(ctx)

		// Each of the two empty hosts takes one task. The demo agent keeps it for good.
		first := owner.placeLive(t, ctx, "Coupon checks hang forever at checkout, return an error instead", protocol.TaskTierStandard)
		second := owner.placeLive(t, ctx, "Postal code lookups hang forever in the address form, add a limit", protocol.TaskTierStandard)
		if (first.Host == nil) == (second.Host == nil) {
			t.Fatalf("both tasks went to one host: %+v and %+v", first.Host, second.Host)
		}
		if got := owner.liveNodes(t, ctx); len(got) != 0 {
			t.Fatalf("a node was made while a host was empty: %+v", got)
		}

		// Both are full. Two more tasks wait, and one node has room for both.
		began := time.Now()
		var wg sync.WaitGroup
		queued := make([]protocol.CreateWorkspaceResponse, 2)
		for i, prompt := range []string{"Currency updates hang forever in the user profile, make them async", "Address searches hang forever in the order form, return an error instead"} {
			wg.Go(func() { queued[i] = owner.placeLive(t, ctx, prompt, protocol.TaskTierStandard) })
		}
		wg.Wait()
		if t.Failed() {
			return
		}
		t.Logf("both queued tasks started after %s", time.Since(began).Round(time.Millisecond))
		nodes := owner.liveNodes(t, ctx)
		if len(nodes) != 1 || !nodes[0].Pool {
			t.Fatalf("nodes = %+v, want one of the pool", nodes)
		}
		for _, resp := range queued {
			if resp.Host == nil || resp.Host.ID != nodes[0].HostID {
				t.Errorf("queued work went to %+v, as %s", resp.Host, resp.PlacedBecause)
			}
		}
		for name, h := range map[string]*placedHost{"owner": owner, "idle": idle} {
			if l := h.hostLoad(ctx); l.Running != 1 {
				t.Errorf("%s runs %d sessions, want 1", name, l.Running)
			}
		}
		if l := node.hostLoad(ctx); l.Running != 2 {
			t.Errorf("the node runs %d sessions, want 2", l.Running)
		}
		calls.checkAtLeast(t, 4)
	})

	t.Run("heavy work gets a large node", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		all := startPlacedHosts(t, ctx, 4, "unused", "node")
		owner, calls := startLiveJevOwner(t, ctx, all[0], all[1], 4)
		resp := owner.placeLive(t, ctx, "Compile the Android, Linux and web server apps for every platform and run all their integration suites", protocol.TaskTierHeavy)
		nodes := owner.liveNodes(t, ctx)
		if len(nodes) != 1 || nodes[0].Spec.InstanceType != "e2-standard-8" || resp.Host == nil || resp.Host.ID != nodes[0].HostID {
			t.Errorf("heavy work went to %+v, as %s; nodes = %+v", resp.Host, resp.PlacedBecause, nodes)
		}
		calls.checkAtLeast(t, 1)
	})

	t.Run("three tasks route pure code to cloud, bw to mac-studio, windows to pc-win11", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		all := startPlacedHosts(t, ctx, 4, "repo", "win", "cloudnode")
		repoHost, winHost, cloudNode := all[0], all[1], all[2]
		winCfg, err := winHost.cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		winCfg.Placement.Labels = map[string]string{protocol.HostLabelOS: "windows", protocol.HostLabelArch: "amd64"}
		if _, err := winHost.cl.SetDaemonConfig(ctx, winCfg); err != nil {
			t.Fatal(err)
		}

		macHome := t.TempDir()
		config := "placement:\n  max_sessions: 4\n  labels:\n    os: darwin\n    arch: arm64\ncloud:\n  gcp:\n    daily_budget_usd: 500\ncloud_pool:\n  enabled: true\n  accounts: [gcp]\n  types: {e2-standard-4: 0.2, e2-standard-8: 0.4}\n  providers: []\n  github: \"off\"\n"
		if err := os.WriteFile(filepath.Join(macHome, "config.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		mac, calls := &placedHost{repo: repoHost.repo}, &jevCalls{}
		f := newFleetDaemon(t)
		url := "ws://" + f.addr + "/ws"
		mac.fleetOptions = &FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return []string{url} },
			ShareAddress:  func(to protocol.ConnectedHost) string { return to.URL },
			SelfEntry:     func() string { return f.addr },
		}
		d, err := Start(Options{
			HomeDir:    macHome,
			ListenAddr: f.addr,
			MachineLoad: func() protocol.MachineStatus {
				st := mac.load()
				st.Cores = 8
				return st
			},
			Fleet:          mac.fleetOptions,
			TierClassifier: placement.NewTierClassifier(placement.TierClassifierOptions{Client: placement.JevClient{HTTP: &http.Client{Transport: calls}}}),
			Cloud: &CloudOptions{
				PollInterval: 50 * time.Millisecond,
				Open:         func(string, map[string]string) (cloud.Provider, error) { return &fakeCloudProvider{}, nil },
				Installable:  func(string) error { return nil },
				Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
				Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
				HostURL:      func(string) string { return cloudNode.WSURL() },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		mac.Daemon = d
		mac.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if mac.project, err = mac.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repoHost.repo}); err != nil {
			t.Fatal(err)
		}
		if err := mac.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "gcp", Credentials: map[string]string{"serviceAccount": "fake-gcp-key"}}); err != nil {
			t.Fatal(err)
		}
		q, err := mac.cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "gcp", Name: "cloud-aws-1", InstanceType: "e2-standard-4"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mac.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency}); err != nil {
			t.Fatal(err)
		}
		if err := mac.store.MergeFleetMember(protocol.FleetMember{
			ServerID: mac.cfgMgr.ServerID(),
			Name:     "mac-studio",
			JoinedAt: time.Now().UnixMilli() + 1000,
		}); err != nil {
			t.Fatal(err)
		}
		mac.link(t, ctx, "pc-win11", winHost)
		waitFor(t, 15*time.Second, "mac-studio, cloud node, and pc-win11 online", func() bool {
			mac.conn.placer.Refresh(ctx)
			st := mac.conn.placer.Status(ctx)
			var hasMac, hasCloud, hasWin bool
			for _, h := range st.Hosts {
				if h.ID == "" && h.Name == "mac-studio" && h.Reason == "" {
					hasMac = true
				}
				if strings.HasPrefix(h.ID, "cloud-") && h.Reason == "" {
					hasCloud = true
				}
				if h.Name == "pc-win11" && h.Reason == "" {
					hasWin = true
				}
			}
			return hasMac && hasCloud && hasWin
		})

		placeAuto := func(prompt string) protocol.CreateWorkspaceResponse {
			t.Helper()
			req := mac.request(prompt)
			req.InitialSession = nil
			resp, err := mac.cl.CreateWorkspace(ctx, req)
			if err != nil {
				t.Fatalf("place %q: %v", prompt, err)
			}
			t.Logf("TASK %q -> host=%+v | why=%s", prompt, resp.Host, resp.PlacedBecause)
			return resp
		}

		// Task 1: Pure code -> TypeSafe Jev selects cloud node.
		codeResp := placeAuto("Refactor the Go pagination helper in packages/daemon and add unit tests")
		if codeResp.Host == nil || !strings.HasPrefix(codeResp.Host.ID, "cloud-") {
			t.Fatalf("pure code went to %+v (%q), want cloud node", codeResp.Host, codeResp.PlacedBecause)
		}
		if !strings.Contains(codeResp.PlacedBecause, "placement by jev") || !strings.Contains(codeResp.PlacedBecause, "constraint none") {
			t.Errorf("code PlacedBecause = %q", codeResp.PlacedBecause)
		}

		// Task 2: Bitwarden credentials -> TypeSafe Jev pins to mac-studio (control darwin host), off cloud.
		bwResp := placeAuto("Use Bitwarden CLI (bw get password) to fetch our staging API credentials and rotate the local secret")
		if bwResp.Host != nil {
			t.Fatalf("bw credentials task went to %+v (%q), want local mac-studio", bwResp.Host, bwResp.PlacedBecause)
		}
		if !strings.Contains(bwResp.PlacedBecause, "placement by jev") || !strings.Contains(bwResp.PlacedBecause, "constraint bw_credentials") {
			t.Errorf("bw PlacedBecause = %q", bwResp.PlacedBecause)
		}

		// Task 3: Windows -> TypeSafe Jev pins to pc-win11, off cloud.
		winResp := placeAuto("Build the Windows desktop MSI installer on Windows and run PowerShell smoke tests")
		if winResp.Host == nil || winResp.Host.Name != "pc-win11" {
			t.Fatalf("windows task went to %+v (%q), want pc-win11", winResp.Host, winResp.PlacedBecause)
		}
		if !strings.Contains(winResp.PlacedBecause, "placement by jev") || !strings.Contains(winResp.PlacedBecause, "constraint windows") {
			t.Errorf("windows PlacedBecause = %q", winResp.PlacedBecause)
		}

		calls.check(t, 3)

		logBytes, err := os.ReadFile(filepath.Join(macHome, "daemon.log"))
		if err != nil {
			t.Fatalf("read daemon.log: %v", err)
		}
		var placementLines []string
		for _, line := range strings.Split(string(logBytes), "\n") {
			if strings.Contains(line, "placement decision") || strings.Contains(line, "placed new work") {
				placementLines = append(placementLines, line)
			}
		}
		t.Logf("DAEMON PLACEMENT LOGS (%d lines):\n%s", len(placementLines), strings.Join(placementLines, "\n"))
		if len(placementLines) < 6 {
			t.Errorf("expected at least 6 daemon placement log lines (3 decisions + 3 placements), got %d", len(placementLines))
		}
	})
}

// startLiveJevOwner starts a daemon with 4 cores whose tiers come from the real Jev and whose pool gets node for a machine.
func startLiveJevOwner(t *testing.T, ctx context.Context, repo, node *placedHost, maxSessions int) (*placedHost, *jevCalls) {
	t.Helper()
	home := t.TempDir()
	config := "cloud:\n  gcp:\n    daily_budget_usd: 500\ncloud_pool:\n  enabled: true\n  accounts: [gcp]\n  types: {e2-standard-4: 0.2, e2-standard-8: 0.4}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	owner, calls := &placedHost{repo: repo.repo}, &jevCalls{}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0",
		MachineLoad: func() protocol.MachineStatus {
			st := owner.load()
			st.Cores = 4
			return st
		},
		// Everything but the transport is what a daemon uses by itself.
		TierClassifier: placement.NewTierClassifier(placement.TierClassifierOptions{Client: placement.JevClient{HTTP: &http.Client{Transport: calls}}}),
		Cloud: &CloudOptions{
			PollInterval: 50 * time.Millisecond,
			Open:         func(string, map[string]string) (cloud.Provider, error) { return &fakeCloudProvider{}, nil },
			Installable:  func(string) error { return nil },
			Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
			Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
			HostURL:      func(string) string { return node.WSURL() },
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	owner.Daemon = d
	owner.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{OnPlacementUpdate: func(u protocol.PlacementUpdate) { t.Log(u.Message) }})
	if owner.project, err = owner.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: owner.repo}); err != nil {
		t.Fatal(err)
	}
	cfg, err := owner.cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Placement.MaxSessions = maxSessions
	if _, err := owner.cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "gcp", Credentials: map[string]string{"serviceAccount": "fake-gcp-key"}}); err != nil {
		t.Fatal(err)
	}
	return owner, calls
}

// placeLive starts work with prompt and checks that Jev, and not the rules, said how heavy it is.
func (h *placedHost) placeLive(t *testing.T, ctx context.Context, prompt string, want protocol.TaskTier) (resp protocol.CreateWorkspaceResponse) {
	t.Helper()
	req := h.request(prompt)
	req.IdempotencyKey, req.Subscribe = prompt, true
	resp, err := h.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Errorf("%q: %v", prompt, err)
		return resp
	}
	t.Logf("%q: %s", prompt, resp.PlacedBecause)
	if !strings.Contains(resp.PlacedBecause, "tier "+string(want)+" (source jev,") {
		t.Errorf("%q is not %s by Jev: %s", prompt, want, resp.PlacedBecause)
	}
	return resp
}

func (h *placedHost) liveNodes(t *testing.T, ctx context.Context) []protocol.CloudNode {
	t.Helper()
	st, err := h.cl.CloudStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return st.Nodes
}

// check reports calls that went to another address or model than Jev's newest, or more or fewer than want.
func (c *jevCalls) check(t *testing.T, want int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) != want {
		t.Errorf("Jev was asked %d times, want %d", len(c.calls), want)
	}
	for _, call := range c.calls {
		if call != "https://api.everyapi.ai/v1/systemone jev-latest" {
			t.Errorf("a placement was asked for at %s", call)
		}
	}
}

func (c *jevCalls) checkAtLeast(t *testing.T, min int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) < min {
		t.Errorf("Jev was asked %d times, want at least %d", len(c.calls), min)
	}
	for _, call := range c.calls {
		if call != "https://api.everyapi.ai/v1/systemone jev-latest" {
			t.Errorf("a placement was asked for at %s", call)
		}
	}
}
