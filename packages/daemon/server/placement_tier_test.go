//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
		if got, why := here.taskTier(req); got != want {
			t.Errorf("%q with %q is %s, as %s; want %s", prompt, said, got, why, want)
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
