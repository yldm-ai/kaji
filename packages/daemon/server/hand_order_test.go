//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestHandOrder gives prompts and bots an order by hand, which the host keeps over a restart, also for the prompts of another repository.
func TestHandOrder(t *testing.T) {
	home := t.TempDir()
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ordered, prompts := make(chan []string, 8), make(chan struct{}, 32)
	connect := func(d *Daemon) *client.Client {
		cl := client.New(client.Options{URL: d.WSURL(), ClientID: "hand-order"}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			switch sm.Type {
			case protocol.MsgBotsOrderedEvent:
				var ev protocol.BotsOrderedEvent
				_ = json.Unmarshal(sm.Data, &ev)
				ordered <- ev.BotIDs
			case protocol.MsgPromptsChangedEvent:
				prompts <- struct{}{}
			}
		}})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	cl := connect(d)
	if !cl.ServerInfo().Features.HandOrder {
		t.Fatal("the daemon does not say that it keeps an order")
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".kaji", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kaji", "prompts", "triage.md"), []byte("---\ntitle: Triage\n---\nTriage.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Prompts"})
	if err != nil {
		t.Fatal(err)
	}
	names := func(cl *client.Client, wsID string) []string {
		t.Helper()
		list, err := cl.ListPrompts(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list.Prompts {
			out = append(out, p.Name)
		}
		return out
	}
	byName := names(cl, ws.Workspace.ID)
	if !slices.IsSorted(byName) {
		t.Fatalf("without an order: %v", byName)
	}
	want, _ := protocol.MoveInOrder(byName, "triage", byName[0])
	if err := cl.OrderPrompts(ctx, want); err != nil {
		t.Fatal(err)
	}
	select {
	case <-prompts:
	case <-ctx.Done():
		t.Fatal("no prompt.changed after a new order")
	}
	if got := names(cl, ws.Workspace.ID); !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	// Moving the prompts that show without the repository leaves the repository's in its place.
	outside := names(cl, "")
	slices.Reverse(outside)
	if err := cl.OrderPrompts(ctx, outside); err != nil {
		t.Fatal(err)
	}
	want = append([]string{"triage"}, outside...)
	if got := names(cl, ws.Workspace.ID); !slices.Equal(got, want) {
		t.Fatalf("after a move elsewhere = %v, want %v", got, want)
	}
	if err := cl.OrderPrompts(ctx, []string{"Bad Name"}); err == nil {
		t.Fatal("kept a name no prompt can have")
	}

	var ids []string
	for _, name := range []string{"Ada", "Bea", "Cid"} {
		b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: name, Provider: "demo"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	order := []string{ids[2], ids[0]}
	if err := cl.OrderBots(ctx, append([]string{"gone"}, order...)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ordered:
		if !slices.Equal(got, order) {
			t.Fatalf("announced %v, want %v", got, order)
		}
	case <-ctx.Done():
		t.Fatal("no bot.ordered after a new order")
	}
	bots := func(cl *client.Client) []string {
		t.Helper()
		list, err := cl.ListBots(ctx)
		if err != nil {
			t.Fatal(err)
		}
		protocol.SortBots(list)
		var out []string
		for _, b := range list {
			out = append(out, b.Name)
		}
		return out
	}
	if got := bots(cl); !slices.Equal(got, []string{"Cid", "Ada", "Bea"}) {
		t.Fatalf("bots = %v", got)
	}
	// A change of a bot keeps its place.
	paused := true
	if b, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: ids[0], Paused: &paused}); err != nil || b.Order != 2 {
		t.Fatalf("updated bot = %+v, %v", b, err)
	}

	_ = cl.Close()
	d.Close()
	again := connect(startTestDaemon(t, home))
	if got := bots(again); !slices.Equal(got, []string{"Cid", "Ada", "Bea"}) {
		t.Fatalf("bots after a restart = %v", got)
	}
	if got := names(again, ws.Workspace.ID); !slices.Equal(got, want) {
		t.Fatalf("prompts after a restart = %v, want %v", got, want)
	}
}
