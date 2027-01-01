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
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// TestCloudNodesAreForOverflow: claude is signed in on the owner's computer only, and the node has it through EveryAPI.
func TestCloudNodesAreForOverflow(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	start := func(repo, provider, config string, opts Options) *placedHost {
		t.Helper()
		agent := &placedAgent{id: provider}
		agent.there.Store(true)
		opts.HomeDir, opts.ListenAddr, opts.Providers = t.TempDir(), "127.0.0.1:0", append(opts.Providers, agent)
		if err := os.WriteFile(filepath.Join(opts.HomeDir, "config.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		h := &placedHost{Daemon: d, repo: repo}
		h.cl = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if h.project, err = h.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	node := start(there.repo, protocol.EveryAPIClaudeProviderID, "placement:\n  max_sessions: 4\n", Options{MachineLoad: there.load})
	owner := start(here.repo, "claude", "placement:\n  max_sessions: 1\ncloud_pool:\n  overflow_only: true\n", Options{MachineLoad: here.load, Cloud: &CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return &fakeCloudProvider{}, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
		HostURL:      func(string) string { return node.WSURL() },
	}})
	if err := owner.cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	q, err := owner.cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: "builder"}})
	if err != nil {
		t.Fatal(err)
	}
	made, err := owner.cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the node to take work", func() bool {
		owner.conn.placer.Refresh(ctx)
		st := owner.conn.placer.Status(ctx)
		return len(st.Hosts) == 2 && st.Hosts[1].Reason == "" && st.Hosts[1].Overflow && st.Hosts[0].Next
	})
	place := func() protocol.CreateWorkspaceResponse {
		t.Helper()
		req := owner.request(waitsForever)
		req.InitialSession.Provider = "claude"
		resp, err := owner.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	first := place()
	if first.Host != nil || first.Session.Provider != "claude" || !strings.Contains(first.PlacedBecause, "builder") || !strings.Contains(first.PlacedBecause, "is only for what the others have no room for") {
		t.Errorf("with room here it went to %+v with %s, as %s", first.Host, first.Session.Provider, first.PlacedBecause)
	}
	// The one place here is taken now.
	owner.conn.placer.Refresh(ctx)
	second := place()
	if second.Host == nil || second.Host.ID != made.HostID || second.Session.Provider != protocol.EveryAPIClaudeProviderID || !strings.Contains(second.PlacedBecause, "everyapi-claude does the work of claude there") {
		t.Errorf("without room here it went to %+v with %+v, as %s", second.Host, second.Session, second.PlacedBecause)
	}

	// Another computer of the owner knows the node by its server ID, and sends it commands too.
	if err := owner.conn.fleet.Promote(); err != nil {
		t.Fatal(err)
	}
	other := start(t.TempDir(), "claude", "", Options{MachineLoad: here.load})
	if _, err := other.store.SaveConnectedHost(protocol.ConnectedHost{ID: "control", Name: "Control", URL: owner.WSURL()}); err != nil {
		t.Fatal(err)
	}
	other.conn.links.Sync()
	waitFor(t, 20*time.Second, "another computer to find the node for its commands", func() bool {
		st, err := other.cl.PlacementStatus(ctx)
		nodes := protocol.SandboxHosts(st)
		return err == nil && !other.isControl() && len(nodes) == 1 && nodes[0].ServerID == node.ServerID()
	})
}
