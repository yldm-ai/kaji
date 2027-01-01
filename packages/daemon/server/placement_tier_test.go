//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// TestTaskTierOfARequest: the request goes before kaji.yaml, and that before the prompt.
func TestTaskTierOfARequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here := startPlacedHosts(t, ctx, 4, "here")[0]
	check := func(said protocol.TaskTier, prompt string, want protocol.TaskTier) {
		t.Helper()
		req := here.request(prompt)
		req.Placement.Tier = said
		if got := here.taskTier(ctx, req); got.Tier != want {
			t.Errorf("%q with %q is %s (%s); want %s", prompt, said, got.Tier, got.PlainReason(), want)
		}
	}
	check("", "Fix a typo in the README", protocol.TaskTierLight)
	check("", "Fix the login", protocol.TaskTierStandard)
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(here.repo, "kaji.yaml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("cloud:\n  tier: heavy\n")
	check("", "Fix a typo in the README", protocol.TaskTierHeavy)
	check(protocol.TaskTierLight, "Fix the login", protocol.TaskTierLight)
	write("cloud:\n  tier: huge\n")
	check("", "Fix the login", protocol.TaskTierStandard)
	req := here.request("Fix the login")
	req.Placement.Tier = "huge"
	if _, err := here.cl.CreateWorkspace(ctx, req); err == nil || !strings.Contains(err.Error(), "unknown tier") {
		t.Errorf("an unknown tier: %v", err)
	}
}

// TestHeavyWorkWaitsForALargeNode: a host with too few cores takes a build only when the pool can make no larger node.
func TestHeavyWorkWaitsForALargeNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	home := t.TempDir()
	config := "placement:\n  max_sessions: 4\ncloud:\n  gcp:\n    daily_budget_usd: 500\ncloud_pool:\n  enabled: true\n  accounts: [gcp]\n  types: {e2-standard-4: 0.2, e2-standard-8: 0.4}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	load := func() protocol.MachineStatus {
		st := here.load()
		st.Cores = 4
		return st
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", MachineLoad: load, Cloud: &CloudOptions{
		Open:        func(string, map[string]string) (cloud.Provider, error) { return &fakeCloudProvider{}, nil },
		Installable: func(string) error { return nil },
		Install:     func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:         func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:     func(string) string { return there.WSURL() },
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
	place := func(tier protocol.TaskTier) protocol.CreateWorkspaceResponse {
		t.Helper()
		req := owner.request("Say hello")
		req.Placement.Tier = tier
		resp, err := owner.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := place(protocol.TaskTierHeavy); resp.Host != nil || !strings.Contains(resp.PlacedBecause, "this is heavy work, as the request says so") {
		t.Errorf("without credentials it went to %+v, as %s", resp.Host, resp.PlacedBecause)
	}
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "gcp", Credentials: map[string]string{"serviceAccount": "fake-gcp-key"}}); err != nil {
		t.Fatal(err)
	}
	if resp := place(""); resp.Host != nil {
		t.Errorf("standard work went to %+v, as %s", resp.Host, resp.PlacedBecause)
	}
	if resp := place(protocol.TaskTierHeavy); resp.Host == nil || !strings.HasPrefix(resp.Host.ID, "cloud-") || !strings.Contains(resp.PlacedBecause, "has only 4 cores") {
		t.Errorf("heavy work went to %+v, as %s", resp.Host, resp.PlacedBecause)
	}
	st, err := owner.cl.CloudStatus(ctx)
	if err != nil || len(st.Nodes) != 1 || st.Nodes[0].Spec.InstanceType != "e2-standard-8" || st.Nodes[0].SessionHourlyUSD <= 0 {
		t.Errorf("nodes = %+v, %v", st.Nodes, err)
	}
}

func TestWhyPlacedGoesByTheTier(t *testing.T) {
	host := func(id string, cores int) placement.Candidate {
		slots := 1
		return placement.Candidate{Host: placement.Host{ID: id, Name: id}, Load: protocol.HostLoad{Cores: cores, Slots: &slots, Accepting: true}}
	}
	small, large := host("small", 2), host("large", 8)
	both := []placement.Candidate{small, large}
	if got := whyPlaced(small, both, protocol.PlacementStatus{}, nil, protocol.HostRules{}, protocol.TaskTierLight); !strings.Contains(got, "is kept for larger work") {
		t.Error(got)
	}
	if got := whyPlaced(large, both, protocol.PlacementStatus{}, nil, protocol.HostRules{}, protocol.TaskTierHeavy); !strings.Contains(got, "has only 2 cores") {
		t.Error(got)
	}
}

// TestLivePlacementUsesJevForAmbiguousTiersAndFallsBack verifies that live
// placement runs deterministic rules first, consults Jev only for ambiguous
// tasks with caching and hard fallback, never leaks prompts/credentials, and
// never lets Jev override host caps or cordons.
func TestLivePlacementUsesJevForAmbiguousTiersAndFallsBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	const secretKey = "sk-everyapi-live-test-never-leak"
	var calls atomic.Int32
	var mode atomic.Value
	mode.Store("ok")
	jevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch mode.Load().(string) {
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			return
		case "low_conf":
			_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"heavy","confidence":0.61}}}`))
			return
		}
		var req struct {
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		choice, conf := "standard", 0.91
		switch {
		case strings.Contains(req.State, "microcopy"):
			choice, conf = "light", 0.95
		case strings.Contains(req.State, "20 services"):
			choice, conf = "heavy", 0.96
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"tier": map[string]any{
					"type":       "choice",
					"choice":     choice,
					"confidence": conf,
				},
			},
		})
	}))
	defer jevServer.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	origin := filepath.Join(home, "remotes", "shop.git")
	if err := os.MkdirAll(filepath.Dir(origin), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)

	startHost := func(name string, cores int, classifier *placement.TierClassifier) *placedHost {
		h := &placedHost{repo: filepath.Join(home, name, "shop")}
		gitT(t, home, "clone", "--quiet", origin, h.repo)
		gitT(t, h.repo, "config", "user.email", "test@kaji.dev")
		gitT(t, h.repo, "config", "user.name", "Kaji Test")
		if name == "large" {
			gitT(t, h.repo, "commit", "--quiet", "--allow-empty", "-m", "initial")
			gitT(t, h.repo, "push", "--quiet", "origin", "main")
		}
		f := newFleetDaemon(t)
		url := "ws://" + f.addr + "/ws"
		h.fleetOptions = &FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return []string{url} },
			ShareAddress:  func(to protocol.ConnectedHost) string { return to.URL },
			SelfEntry:     func() string { return f.addr },
		}
		loadFn := func() protocol.MachineStatus {
			st := h.load()
			st.Cores = cores
			return st
		}
		d, err := Start(Options{HomeDir: f.home, ListenAddr: f.addr, MachineLoad: loadFn, Fleet: h.fleetOptions, TierClassifier: classifier})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		h.Daemon = d
		h.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if h.project, err = h.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: h.repo}); err != nil {
			t.Fatal(err)
		}
		cfg, err := h.cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Placement.MaxSessions = 8
		if _, err := h.cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		return h
	}

	classifier := placement.NewTierClassifier(placement.TierClassifierOptions{
		Client: placement.JevClient{
			Endpoint:    jevServer.URL,
			TokenSource: func() (string, error) { return secretKey, nil },
		},
	})
	large := startHost("large", 8, classifier)
	small := startHost("small", 2, nil)
	large.link(t, ctx, "Small Host", small)
	large.conn.placer.Refresh(ctx)

	place := func(prompt string, said protocol.TaskTier) protocol.CreateWorkspaceResponse {
		t.Helper()
		req := large.request(prompt)
		req.InitialSession = nil
		req.Placement.Tier = said
		resp, err := large.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatalf("place %q: %v", prompt, err)
		}
		return resp
	}

	// 1. Deterministic rule skips Jev completely.
	det := place("Fix a typo in the README secret-det-prompt", "")
	if calls.Load() != 0 {
		t.Fatalf("deterministic prompt called Jev %d times", calls.Load())
	}
	if !strings.Contains(det.PlacedBecause, "source rules") || strings.Contains(det.PlacedBecause, "secret-det-prompt") || strings.Contains(det.PlacedBecause, secretKey) {
		t.Errorf("det PlacedBecause = %q", det.PlacedBecause)
	}

	// 2. Ambiguous light task -> Jev changes standard->light -> routes to 2-core Small Host.
	lightResp := place("Polish the empty-state microcopy secret-light-prompt", "")
	if lightResp.Host == nil || lightResp.Host.Name != "Small Host" {
		t.Fatalf("light task placed on %+v (%q), want Small Host", lightResp.Host, lightResp.PlacedBecause)
	}
	if !strings.Contains(lightResp.PlacedBecause, "source jev") || !strings.Contains(lightResp.PlacedBecause, "tier light") || !strings.Contains(lightResp.PlacedBecause, "confidence 0.95") || !strings.Contains(lightResp.PlacedBecause, "changed from rules standard") {
		t.Errorf("light PlacedBecause = %q", lightResp.PlacedBecause)
	}
	if strings.Contains(lightResp.PlacedBecause, "secret-light-prompt") || strings.Contains(lightResp.PlacedBecause, secretKey) {
		t.Errorf("light PlacedBecause leaked prompt or secret: %q", lightResp.PlacedBecause)
	}

	// 3. Repeated identical ambiguous light task hits cache (no second Jev call).
	cachedResp := place("Polish the empty-state microcopy secret-light-prompt", "")
	if calls.Load() != 1 || !strings.Contains(cachedResp.PlacedBecause, "source jev, cached") {
		t.Errorf("calls=%d cached PlacedBecause=%q", calls.Load(), cachedResp.PlacedBecause)
	}

	// 4. Ambiguous heavy task -> Jev changes standard->heavy -> stays on 8-core large host.
	heavyResp := place("Compile all 20 services and verify integration matrix", "")
	if heavyResp.Host != nil {
		t.Fatalf("heavy task placed on %+v (%q), want 8-core local host", heavyResp.Host, heavyResp.PlacedBecause)
	}
	if !strings.Contains(heavyResp.PlacedBecause, "source jev") || !strings.Contains(heavyResp.PlacedBecause, "tier heavy") || !strings.Contains(heavyResp.PlacedBecause, "changed from rules standard") {
		t.Errorf("heavy PlacedBecause = %q", heavyResp.PlacedBecause)
	}

	// 5. Ambiguous standard task -> Jev confirms standard.
	stdResp := place("Add pagination helper to the workspace handler", "")
	if !strings.Contains(stdResp.PlacedBecause, "source jev") || !strings.Contains(stdResp.PlacedBecause, "tier standard") || !strings.Contains(stdResp.PlacedBecause, "confirmed rules standard") {
		t.Errorf("standard PlacedBecause = %q", stdResp.PlacedBecause)
	}

	// 6. Failure fallback (low confidence) -> falls back to rules immediately.
	mode.Store("low_conf")
	fbResp := place("Ambiguous task with low confidence", "")
	if !strings.Contains(fbResp.PlacedBecause, "source rules, fallback low_confidence, confidence 0.61") {
		t.Errorf("fallback PlacedBecause = %q", fbResp.PlacedBecause)
	}

	// 7. Telemetry in PlacementStatus reflects Last.Tier and TierStats without leaks.
	st, err := large.cl.PlacementStatus(ctx)
	if err != nil || st.Last == nil || st.Last.Tier == nil || st.TierStats == nil {
		t.Fatalf("status = %+v, err = %v", st, err)
	}
	if st.Last.Tier.Source != "rules" || st.Last.Tier.Fallback != placement.JevFallbackLowConfidence {
		t.Errorf("last tier telemetry = %+v", st.Last.Tier)
	}
	if st.TierStats.RulesDirect != 1 || st.TierStats.JevAccepted != 4 || st.TierStats.JevCacheHits != 1 || st.TierStats.JevFallbacks != 1 {
		t.Errorf("tierStats = %+v", st.TierStats)
	}

	// 8. Jev must never override host caps/cordons: cordon the 8-core host, then dispatch heavy work.
	mode.Store("ok")
	cordon := true
	if _, err := large.changePlacement(protocol.PlacementChange{Cordon: &cordon}); err != nil {
		t.Fatal(err)
	}
	large.conn.placer.Refresh(ctx)
	cordonedResp := place("Compile all 20 services with fresh check", "")
	if cordonedResp.Host == nil || cordonedResp.Host.Name != "Small Host" {
		t.Fatalf("cordoned 8-core host must not be overridden by Jev heavy tier: got %+v (%q)", cordonedResp.Host, cordonedResp.PlacedBecause)
	}
}

// TestWorkerPlacementForwardsJevTelemetryToControl verifies that when a worker
// asks the control computer to place ambiguous work, the worker classifies via
// Jev once and forwards the tier telemetry so control includes it in the final
// placement reason and status without re-calling Jev.
func TestWorkerPlacementForwardsJevTelemetryToControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	var workerCalls, controlCalls atomic.Int32
	workerJev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workerCalls.Add(1)
		_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"light","confidence":0.94}}}`))
	}))
	defer workerJev.Close()
	controlJev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controlCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer controlJev.Close()

	all := startPlacedHosts(t, ctx, 4, "control", "worker")
	control, worker := all[0], all[1]
	control.tiers = placement.NewTierClassifier(placement.TierClassifierOptions{
		Client: placement.JevClient{Endpoint: controlJev.URL, TokenSource: func() (string, error) { return "sk-c", nil }},
	})
	worker.tiers = placement.NewTierClassifier(placement.TierClassifierOptions{
		Client: placement.JevClient{Endpoint: workerJev.URL, TokenSource: func() (string, error) { return "sk-w", nil }},
	})

	control.link(t, ctx, "Worker", worker)
	// Whoever adds the first host becomes the control computer. The worker adds one too, so it has to know of the other's choice before.
	waitFor(t, 10*time.Second, "worker knows control", func() bool {
		return !worker.isControl() && control.isControl()
	})
	worker.link(t, ctx, "Control", control)
	control.conn.placer.Refresh(ctx)

	req := worker.request("Polish the empty-state microcopy for onboarding")
	req.InitialSession = nil
	resp, err := worker.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if workerCalls.Load() != 1 || controlCalls.Load() != 0 {
		t.Fatalf("calls worker=%d control=%d, want 1 and 0", workerCalls.Load(), controlCalls.Load())
	}
	if !strings.Contains(resp.PlacedBecause, "source jev") || !strings.Contains(resp.PlacedBecause, "tier light") || !strings.Contains(resp.PlacedBecause, "confidence 0.94") {
		t.Errorf("worker PlacedBecause = %q", resp.PlacedBecause)
	}
	st, err := control.cl.PlacementStatus(ctx)
	if err != nil || st.Last == nil || st.Last.Tier == nil || st.Last.Tier.Source != "jev" || st.Last.Tier.Tier != protocol.TaskTierLight {
		t.Fatalf("control status last = %+v, err = %v", st.Last, err)
	}
	if st.TierStats == nil || st.TierStats.JevAccepted != 1 {
		t.Fatalf("control tierStats = %+v", st.TierStats)
	}
}
