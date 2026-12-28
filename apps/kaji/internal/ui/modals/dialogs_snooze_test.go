//go:build !js

package modals

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCustomSnoozeTakesEveryChosenWorkspace snoozes the workspaces a menu was opened for until a time of the user's own, as the ready-made times of the same menu do.
func TestCustomSnoozeTakesEveryChosenWorkspace(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "custom-snooze-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.Workspace.ID)
	}
	chosen := ids[:2]
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		open := core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			motion.Menu{
				TestID: "snooze", LabelFunc: func() string { return "Snooze" }, Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				Face:     motion.MenuFace{Children: []core.Node{core.Text{Content: "Snooze"}}},
				Children: []core.Node{shellkit.SnoozeItems(cx, st, func() protocol.Workspace { return protocol.Workspace{ID: ids[0]} }, func() []string { return chosen }, nil)},
			},
			snoozeCustomDialog(cx, st),
		}}
	}, nsgotest.Size(900, 700), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}))
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Workspaces.GetUntracked()) == len(ids)
	})
	app.Press("id:snooze")
	app.WaitFor("id:ws-snooze-custom-"+ids[0], 3*time.Second)
	app.Press("id:ws-snooze-custom-" + ids[0])
	app.WaitFor("id:snooze-custom-save", 3*time.Second)
	app.Press("id:snooze-custom-save")
	app.WaitForGone("id:snooze-custom-dialog", 3*time.Second)
	snoozed := func() map[string]bool {
		out := map[string]bool{}
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			out[w.ID] = w.IsSnoozed(time.Now())
		}
		return out
	}
	deadline := time.Now().Add(5 * time.Second)
	for now := snoozed(); !now[ids[0]] || !now[ids[1]]; now = snoozed() {
		if time.Now().After(deadline) {
			t.Fatalf("snoozed: first %t, second %t, want both", now[ids[0]], now[ids[1]])
		}
		app.Settle()
	}
	if snoozed()[ids[2]] {
		t.Error("a workspace that was not chosen is snoozed")
	}
}
