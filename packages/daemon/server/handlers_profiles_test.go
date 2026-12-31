//go:build !js

package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestViewersSeeProfilesWithoutValues lets the owner and a person who may only look read a profile with MCP servers of its own.
func TestViewersSeeProfilesWithoutValues(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	saved, err := owner.SaveProfile(ctx, protocol.SessionProfile{Name: "Docs", Provider: "demo", McpServers: map[string]protocol.McpServerConfig{
		"docs":  {URL: "https://docs.example/mcp?key=k-1", Headers: map[string]string{"Authorization": "Bearer k-1"}},
		"local": {Command: "docs", Args: []string{"--key", "k-1"}, Env: map[string]string{"KEY": "k-1"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	servers := func(c *client.Client) map[string]protocol.McpServerConfig {
		t.Helper()
		list, err := c.ListProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(p protocol.SessionProfile) bool { return p.ID == saved.ID })
		if i < 0 {
			t.Fatal("the profile is missing")
		}
		return list[i].McpServers
	}

	seen := servers(viewer)
	if v, ok := seen["docs"].Headers["Authorization"]; !ok || v != "" || seen["docs"].URL != "https://docs.example" {
		t.Errorf("a viewer sees %+v", seen["docs"])
	}
	if v, ok := seen["local"].Env["KEY"]; !ok || v != "" || len(seen["local"].Args) != 0 || seen["local"].Command != "docs" {
		t.Errorf("a viewer sees %+v", seen["local"])
	}
	// Whoever may edit the profile gets it whole, also after a viewer asked for it.
	full := servers(owner)
	if full["docs"].Headers["Authorization"] != "Bearer k-1" || full["docs"].URL != "https://docs.example/mcp?key=k-1" || full["local"].Env["KEY"] != "k-1" || len(full["local"].Args) != 2 {
		t.Errorf("the owner sees %+v", full)
	}
}
