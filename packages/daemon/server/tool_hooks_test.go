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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The commands run as the owner of the host, so nobody else sets them, whatever way they try.
func TestOnlyTheOwnerSetsCommandsAroundTools(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "pw")
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	owner, err := dialAs(t, d, "pw", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if !owner.ServerInfo().Features.ToolHooks {
		t.Fatal("the host does not say that it has them")
	}
	list, err := owner.SaveToolHook(ctx, protocol.ToolHook{When: protocol.ToolHookAfter, Tools: "Edit", Command: "gofmt -w ."})
	if err != nil || len(list) != 1 || list[0].ID == "" {
		t.Fatalf("saved %+v, %v", list, err)
	}
	hook := list[0]
	hook.Disabled = true
	if list, err = owner.SaveToolHook(ctx, hook); err != nil || len(list) != 1 || !list[0].Disabled {
		t.Fatalf("changed %+v, %v", list, err)
	}
	for _, bad := range []protocol.ToolHook{{When: protocol.ToolHookBefore, Tools: "mcp__[x", Command: "true"}, {When: "sometimes", Command: "x"}, {When: protocol.ToolHookBefore, Command: " "}, {When: protocol.ToolHookBefore, Command: "x", TimeoutSec: 601}, {ID: "gone", When: protocol.ToolHookBefore, Command: "x"}} {
		if _, err := owner.SaveToolHook(ctx, bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}

	for _, preset := range []protocol.AccessPreset{protocol.PresetOperator, protocol.PresetViewer} {
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: preset})
		if err != nil {
			t.Fatal(err)
		}
		other, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := other.ToolHooks(ctx); err == nil {
			t.Errorf("%s reads them", preset)
		}
		if _, err := other.SaveToolHook(ctx, protocol.ToolHook{When: protocol.ToolHookBefore, Command: "x"}); err == nil {
			t.Errorf("%s adds one", preset)
		}
		if _, err := other.DeleteToolHook(ctx, hook.ID); err == nil {
			t.Errorf("%s deletes one", preset)
		}
	}

	// The settings neither show them nor take them back.
	cfg, err := owner.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ToolHooks) != 0 {
		t.Fatalf("the settings show %+v", cfg.ToolHooks)
	}
	cfg.TurnMaxMinutes = 7
	if _, err := owner.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := d.toolHooks().Hooks; len(got) != 1 || got[0].Command != "gofmt -w ." {
		t.Fatalf("saving other settings left %+v", got)
	}
	if b, err := os.ReadFile(filepath.Join(home, "config.yaml")); err != nil || !strings.Contains(string(b), "gofmt -w .") {
		t.Fatalf("config.yaml does not keep it: %v", err)
	}
	if list, err = owner.DeleteToolHook(ctx, hook.ID); err != nil || len(list) != 0 {
		t.Fatalf("after deleting: %+v, %v", list, err)
	}
}
