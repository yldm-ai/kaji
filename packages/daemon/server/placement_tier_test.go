//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

// TestLivePlacementUsesJevForAmbiguousTiersAndFallsBack verifies that --on auto
// placement defaults to TypeSafe Jev (jev-latest), evaluates constraints/hosts/
// tiers with live metrics, falls back to rules with an explicit logged reason
// on low confidence or errors, never leaks prompts/credentials, and never lets
// Jev override host caps or cordons.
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
			_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"constraint":{"type":"choice","choice":"none","confidence":0.95},"host":{"type":"choice","choice":"Small Host","confidence":0.58},"tier":{"type":"choice","choice":"heavy","confidence":0.61}}}`))
			return
		}
		var req struct {
			Model string `json:"model"`
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Model != "jev-latest" {
			t.Errorf("request model = %q, want jev-latest", req.Model)
		}
		var state placement.PlacementInput
		if err := json.Unmarshal([]byte(req.State), &state); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tierChoice, tierConf := "standard", 0.91
		hostChoice := state.Hosts[0].Key
		for _, h := range state.Hosts {
			if h.Cores >= 8 {
				hostChoice = h.Key
			}
		}
		switch {
		case strings.Contains(state.Task, "microcopy") || strings.Contains(state.Task, "typo"):
			tierChoice, tierConf = "light", 0.95
			for _, h := range state.Hosts {
				if h.Name == "Small Host" {
					hostChoice = h.Key
				}
			}
		case strings.Contains(state.Task, "20 services"):
			tierChoice, tierConf = "heavy", 0.96
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"constraint": map[string]any{
					"type":       "choice",
					"choice":     "none",
					"confidence": 0.99,
				},
				"host": map[string]any{
					"type":       "choice",
					"choice":     hostChoice,
					"confidence": 0.96,
					"probabilities": map[string]float64{
						hostChoice: 0.98,
					},
				},
				"tier": map[string]any{
					"type":       "choice",
					"choice":     tierChoice,
					"confidence": tierConf,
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

	var largeHome string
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
		if name == "large" {
			largeHome = f.home
		}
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

	// 1. Even a deterministic-tier prompt routes placement through Jev by default while preserving rule tier.
	det := place("Fix a typo in the README secret-det-prompt", "")
	if calls.Load() != 1 {
		t.Fatalf("placement called Jev %d times, want 1", calls.Load())
	}
	if !strings.Contains(det.PlacedBecause, "placement by jev") || !strings.Contains(det.PlacedBecause, "source rules") || strings.Contains(det.PlacedBecause, "secret-det-prompt") || strings.Contains(det.PlacedBecause, secretKey) {
		t.Errorf("det PlacedBecause = %q", det.PlacedBecause)
	}

	// 2. Ambiguous light task -> Jev chooses Small Host and light tier.
	lightResp := place("Polish the empty-state microcopy secret-light-prompt", "")
	if lightResp.Host == nil || lightResp.Host.Name != "Small Host" {
		t.Fatalf("light task placed on %+v (%q), want Small Host", lightResp.Host, lightResp.PlacedBecause)
	}
	if !strings.Contains(lightResp.PlacedBecause, "placement by jev") || !strings.Contains(lightResp.PlacedBecause, "source jev") || !strings.Contains(lightResp.PlacedBecause, "tier light") || !strings.Contains(lightResp.PlacedBecause, "confidence 0.95") || !strings.Contains(lightResp.PlacedBecause, "changed from rules standard") {
		t.Errorf("light PlacedBecause = %q", lightResp.PlacedBecause)
	}
	if strings.Contains(lightResp.PlacedBecause, "secret-light-prompt") || strings.Contains(lightResp.PlacedBecause, secretKey) {
		t.Errorf("light PlacedBecause leaked prompt or secret: %q", lightResp.PlacedBecause)
	}

	// 3. Ambiguous heavy task -> Jev chooses 8-core local host and heavy tier.
	heavyResp := place("Compile all 20 services and verify integration matrix", "")
	if heavyResp.Host != nil {
		t.Fatalf("heavy task placed on %+v (%q), want 8-core local host", heavyResp.Host, heavyResp.PlacedBecause)
	}
	if !strings.Contains(heavyResp.PlacedBecause, "placement by jev") || !strings.Contains(heavyResp.PlacedBecause, "source jev") || !strings.Contains(heavyResp.PlacedBecause, "tier heavy") || !strings.Contains(heavyResp.PlacedBecause, "changed from rules standard") {
		t.Errorf("heavy PlacedBecause = %q", heavyResp.PlacedBecause)
	}

	// 4. Ambiguous standard task -> Jev confirms standard.
	stdResp := place("Add pagination helper to the workspace handler", "")
	if !strings.Contains(stdResp.PlacedBecause, "placement by jev") || !strings.Contains(stdResp.PlacedBecause, "source jev") || !strings.Contains(stdResp.PlacedBecause, "tier standard") || !strings.Contains(stdResp.PlacedBecause, "confirmed rules standard") {
		t.Errorf("standard PlacedBecause = %q", stdResp.PlacedBecause)
	}

	// 5. Failure fallback (low confidence) -> falls back to rules immediately with logged reason.
	mode.Store("low_conf")
	fbResp := place("Ambiguous task with low confidence", "")
	if !strings.Contains(fbResp.PlacedBecause, "placement by rules (fallback low_confidence") || !strings.Contains(fbResp.PlacedBecause, "source rules, fallback low_confidence, confidence 0.61") {
		t.Errorf("fallback PlacedBecause = %q", fbResp.PlacedBecause)
	}

	// 6. Telemetry in PlacementStatus reflects Last.Jev, Last.Tier, JevStats, and TierStats without leaks.
	st, err := large.cl.PlacementStatus(ctx)
	if err != nil || st.Last == nil || st.Last.Tier == nil || st.Last.Jev == nil || st.TierStats == nil || st.JevStats == nil {
		t.Fatalf("status = %+v, err = %v", st, err)
	}
	if st.Last.Jev.Source != "rules" || st.Last.Jev.Fallback != placement.JevFallbackLowConfidence {
		t.Errorf("last jev telemetry = %+v", st.Last.Jev)
	}
	if st.Last.Tier.Source != "rules" || st.Last.Tier.Fallback != placement.JevFallbackLowConfidence {
		t.Errorf("last tier telemetry = %+v", st.Last.Tier)
	}
	if st.JevStats.Total != 5 || st.JevStats.JevAccepted != 4 || st.JevStats.RulesFallbacks != 1 {
		t.Errorf("jevStats = %+v", st.JevStats)
	}
	if st.TierStats.RulesDirect != 1 || st.TierStats.JevAccepted != 3 || st.TierStats.JevFallbacks != 1 {
		t.Errorf("tierStats = %+v", st.TierStats)
	}
	logBytes, err := os.ReadFile(filepath.Join(largeHome, "daemon.log"))
	if err != nil {
		t.Fatalf("read daemon.log: %v", err)
	}
	logText := string(logBytes)
	for _, want := range []string{"placement decision", "placement fell back to rules", "placed new work"} {
		if !strings.Contains(logText, want) {
			t.Errorf("daemon.log missing %q", want)
		}
	}

	// 7. Jev must never override host caps/cordons: cordon the 8-core host, then dispatch heavy work.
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
// asks the control computer to place work, control runs the single TypeSafe Jev
// decision with full fleet metrics (avoiding duplicate worker calls) and records
// both Jev placement and tier telemetry in the final reason and status.
func TestWorkerPlacementForwardsJevTelemetryToControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	var workerCalls, controlCalls atomic.Int32
	workerJev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workerCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer workerJev.Close()
	controlJev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controlCalls.Add(1)
		var req struct {
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var state placement.PlacementInput
		if err := json.Unmarshal([]byte(req.State), &state); err != nil || len(state.Hosts) < 2 {
			t.Errorf("control Jev request missing fleet hosts: %q", req.State)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		chosen := state.Hosts[0].Key
		for _, h := range state.Hosts {
			if h.Name == "Worker" {
				chosen = h.Key
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"constraint": map[string]any{"type": "choice", "choice": "none", "confidence": 0.99},
				"host":       map[string]any{"type": "choice", "choice": chosen, "confidence": 0.96},
				"tier":       map[string]any{"type": "choice", "choice": "light", "confidence": 0.94},
			},
		})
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
	if workerCalls.Load() != 0 || controlCalls.Load() != 1 {
		t.Fatalf("calls worker=%d control=%d, want 0 and 1", workerCalls.Load(), controlCalls.Load())
	}
	if !strings.Contains(resp.PlacedBecause, "placement by jev") || !strings.Contains(resp.PlacedBecause, "source jev") || !strings.Contains(resp.PlacedBecause, "tier light") || !strings.Contains(resp.PlacedBecause, "confidence 0.94") {
		t.Errorf("worker PlacedBecause = %q", resp.PlacedBecause)
	}
	st, err := control.cl.PlacementStatus(ctx)
	if err != nil || st.Last == nil || st.Last.Jev == nil || st.Last.Jev.Source != "jev" || st.Last.Tier == nil || st.Last.Tier.Source != "jev" || st.Last.Tier.Tier != protocol.TaskTierLight {
		t.Fatalf("control status last = %+v, err = %v", st.Last, err)
	}
	if st.JevStats == nil || st.JevStats.JevAccepted != 1 || st.TierStats == nil || st.TierStats.JevAccepted != 1 {
		t.Fatalf("control stats jev=%+v tier=%+v", st.JevStats, st.TierStats)
	}
}

// TestAutoPlacementRoutesConstraintsAndLogsJevDecision verifies end-to-end
// --on auto routing across mac-studio (darwin control), pc-win11 (windows), and
// a cloud node: pure code goes to cloud, bw credentials pin to mac-studio (and
// never grow cloud nodes), Windows pins to pc-win11, and Jev outages fall back
// to deterministic rules with explicit logged reasons.
func TestAutoPlacementRoutesConstraintsAndLogsJevDecision(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	var failJev atomic.Bool
	var jevCalls atomic.Int64
	jevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jevCalls.Add(1)
		if failJev.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Model string `json:"model"`
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var state placement.PlacementInput
		if err := json.Unmarshal([]byte(req.State), &state); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		task := strings.ToLower(state.Task)
		constraint := "none"
		host := ""
		switch {
		case strings.Contains(task, "bitwarden") || strings.Contains(task, "bw "):
			constraint = "bw_credentials"
			for _, h := range state.Hosts {
				if !h.Cloud && h.OS == "darwin" {
					host = h.Key
				}
			}
		case strings.Contains(task, "windows"):
			constraint = "windows"
			for _, h := range state.Hosts {
				if !h.Cloud && h.OS == "windows" {
					host = h.Key
				}
			}
		default:
			constraint = "none"
			for _, h := range state.Hosts {
				if h.Cloud {
					host = h.Key
				}
			}
		}
		if host == "" && len(state.Hosts) > 0 {
			host = state.Hosts[0].Key
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"constraint": map[string]any{"type": "choice", "choice": constraint, "confidence": 0.99},
				"host":       map[string]any{"type": "choice", "choice": host, "confidence": 0.97, "probabilities": map[string]float64{host: 0.98}},
				"tier":       map[string]any{"type": "choice", "choice": "standard", "confidence": 0.90},
			},
		})
	}))
	defer jevServer.Close()

	all := startPlacedHosts(t, ctx, 4, "repo", "win", "cloudnode")
	repoHost, winHost, cloudNode := all[0], all[1], all[2]
	// Label winHost as windows so OS constraints see a Windows physical machine.
	winCfg, err := winHost.cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	winCfg.Placement.Labels = map[string]string{protocol.HostLabelOS: "windows", protocol.HostLabelArch: "amd64"}
	if _, err := winHost.cl.SetDaemonConfig(ctx, winCfg); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	config := "placement:\n  max_sessions: 4\n  labels:\n    os: darwin\n    arch: arm64\ncloud:\n  gcp:\n    daily_budget_usd: 500\ncloud_pool:\n  enabled: true\n  accounts: [gcp]\n  types: {e2-standard-4: 0.2, e2-standard-8: 0.4}\n  providers: []\n  github: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	mac := &placedHost{repo: repoHost.repo}
	f := newFleetDaemon(t)
	url := "ws://" + f.addr + "/ws"
	mac.fleetOptions = &FleetOptions{
		SelfAddresses: func(protocol.ConnectedHost) []string { return []string{url} },
		ShareAddress:  func(to protocol.ConnectedHost) string { return to.URL },
		SelfEntry:     func() string { return f.addr },
	}
	d, err := Start(Options{
		HomeDir:    home,
		ListenAddr: f.addr,
		MachineLoad: func() protocol.MachineStatus {
			st := mac.load()
			st.Cores = 8
			return st
		},
		Fleet: mac.fleetOptions,
		TierClassifier: placement.NewTierClassifier(placement.TierClassifierOptions{
			Client: placement.JevClient{Endpoint: jevServer.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		}),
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
	// Spin up one live cloud pool node and link pc-win11 so all 3 host classes are live.
	q, err := mac.cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "gcp", Name: "cloud-node", InstanceType: "e2-standard-4"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mac.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency}); err != nil {
		t.Fatal(err)
	}
	mac.link(t, ctx, "pc-win11", winHost)
	waitFor(t, 15*time.Second, "cloud node and pc-win11 online", func() bool {
		mac.conn.placer.Refresh(ctx)
		st := mac.conn.placer.Status(ctx)
		var hasCloud, hasWin bool
		for _, h := range st.Hosts {
			if strings.HasPrefix(h.ID, "cloud-") && h.Reason == "" {
				hasCloud = true
			}
			if h.Name == "pc-win11" && h.Reason == "" {
				hasWin = true
			}
		}
		return hasCloud && hasWin
	})

	place := func(prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		req := mac.request(prompt)
		req.InitialSession = nil
		resp, err := mac.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatalf("place %q: %v", prompt, err)
		}
		return resp
	}

	// 1. Pure code task -> Jev routes to cloud node.
	codeResp := place("Refactor the retry backoff helper and add unit tests")
	if codeResp.Host == nil || !strings.HasPrefix(codeResp.Host.ID, "cloud-") {
		t.Fatalf("pure code went to %+v (%q), want cloud node", codeResp.Host, codeResp.PlacedBecause)
	}
	if !strings.Contains(codeResp.PlacedBecause, "placement by jev") || !strings.Contains(codeResp.PlacedBecause, "constraint none") {
		t.Errorf("code PlacedBecause = %q", codeResp.PlacedBecause)
	}

	// 2. Credential (bw) task -> Jev pins to mac-studio (control darwin host), off cloud.
	credResp := place("Use bw CLI to fetch staging API token from Bitwarden and update config")
	if credResp.Host != nil {
		t.Fatalf("bw task went to %+v (%q), want local mac-studio", credResp.Host, credResp.PlacedBecause)
	}
	if !strings.Contains(credResp.PlacedBecause, "constraint bw_credentials") || !strings.Contains(credResp.PlacedBecause, "excluded by Jev constraint bw_credentials") {
		t.Errorf("cred PlacedBecause = %q", credResp.PlacedBecause)
	}

	// 3. Windows task -> Jev pins to pc-win11, off cloud.
	winResp := place("Build the Windows desktop MSI installer and run PowerShell smoke tests")
	if winResp.Host == nil || winResp.Host.Name != "pc-win11" {
		t.Fatalf("windows task went to %+v (%q), want pc-win11", winResp.Host, winResp.PlacedBecause)
	}
	if !strings.Contains(winResp.PlacedBecause, "constraint windows") {
		t.Errorf("win PlacedBecause = %q", winResp.PlacedBecause)
	}

	// A Windows task that waits for the Windows computer asks Jev once, and an outage meanwhile does not send it elsewhere.
	full := func(h *placedHost, id string, cpu int64) {
		t.Helper()
		h.cpu.Store(cpu)
		waitFor(t, 20*time.Second, "the load of a host to be known", func() bool {
			mac.conn.placer.Refresh(ctx)
			i := slices.IndexFunc(mac.conn.placer.Status(ctx).Hosts, func(x protocol.PlacementHost) bool { return x.ID == id })
			return i >= 0 && (mac.conn.placer.Status(ctx).Hosts[i].Reason != "") == (cpu > 90)
		})
	}
	full(winHost, winResp.Host.ID, 99)
	asked := jevCalls.Load()
	waiting := make(chan protocol.CreateWorkspaceResponse, 1)
	go func() {
		req := mac.request("Try the Windows setup program on a real desktop")
		req.InitialSession = nil
		resp, err := mac.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Errorf("the waiting task: %v", err)
		}
		waiting <- resp
	}()
	waitFor(t, 10*time.Second, "Jev to be asked", func() bool { return jevCalls.Load() > asked })
	failJev.Store(true)
	full(mac, "", 99)
	select {
	case resp := <-waiting:
		t.Fatalf("the waiting task went to %+v (%q)", resp.Host, resp.PlacedBecause)
	case <-time.After(3 * placementRetry):
	}
	if n := jevCalls.Load() - asked; n != 1 {
		t.Errorf("Jev was asked %d times for one waiting task, want 1", n)
	}
	full(winHost, winResp.Host.ID, 5)
	if resp := <-waiting; resp.Host == nil || resp.Host.Name != "pc-win11" {
		t.Errorf("the waiting task went to %+v (%q), want pc-win11", resp.Host, resp.PlacedBecause)
	}
	full(mac, "", 5)

	// 4. Jev outage -> falls back to deterministic rules and logs explicit reason.
	failJev.Store(true)
	fbResp := place("Add pagination tests for the list handler")
	if !strings.Contains(fbResp.PlacedBecause, "placement by rules (fallback http_status: EveryAPI returned HTTP 503") {
		t.Errorf("fallback PlacedBecause = %q", fbResp.PlacedBecause)
	}

	logBytes, err := os.ReadFile(filepath.Join(home, "daemon.log"))
	if err != nil {
		t.Fatalf("read daemon.log: %v", err)
	}
	logText := string(logBytes)
	for _, want := range []string{"placement decision", "constraint=bw_credentials", "constraint=windows", "placement fell back to rules", "EveryAPI returned HTTP 503", "placed new work"} {
		if !strings.Contains(logText, want) {
			t.Errorf("daemon.log missing %q", want)
		}
	}
}
