//go:build !js

package automation

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HandOrder puts saved prompts and bots in order by hand: with the menu at a prompt's grip, by dragging it, with the menu of a bot in the sidebar, by dragging the bot, and by holding a bot on the phone. The host and the other device follow each time.
func HandOrder(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	ids, handles := map[string]string{}, map[string]string{}
	// Kaji is the primary bot, which the host would make by itself: the first in the list until the user moves another, and apart from the others on the phone.
	for _, name := range []string{"Kaji", "Ada", "Bea", "Cid"} {
		b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: name, Handle: name, Provider: "demo", IsPrimary: name == "Kaji"})
		if err != nil {
			t.Fatal(err)
		}
		ids[name], handles[name] = b.ID, b.Handle
	}
	opts := state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return fixture.Root(cx, opts) }, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	// inOrder waits until the rows show from top to bottom as they are named.
	inOrder := func(app *nsgotest.App, rows ...string) {
		t.Helper()
		app.WaitUntil(8*time.Second, func() bool {
			for i, row := range rows {
				if !app.Exists(row) || i > 0 && app.Find(rows[i-1]).WindowFrame().Origin.Y >= app.Find(row).WindowFrame().Origin.Y {
					return false
				}
			}
			return true
		})
	}

	// drag waits for the order before to reach the host, as the rows stay where they are until then.
	drag := func(from, to string) {
		t.Helper()
		app.WaitUntil(8*time.Second, func() bool { return app.Enabled(from) })
		app.DragTo(from, to)
	}

	// Bots in the sidebar.
	side := func(name string) string { return "id:sidebar-bots-drag-" + ids[name] }
	app.WaitFor(side("Ada"), 10*time.Second)
	inOrder(app, side("Kaji"), side("Ada"), side("Bea"), side("Cid"))
	app.RightClick(side("Kaji"))
	app.WaitFor("id:sidebar-bots-down", 3*time.Second)
	if app.Enabled("id:sidebar-bots-up") || app.Enabled("id:sidebar-bots-first") {
		t.Fatal("the first bot can move farther up")
	}
	app.Key("escape")
	app.WaitForGone("id:sidebar-bots-down", 3*time.Second)
	app.RightClick(side("Ada"))
	app.WaitFor("id:sidebar-bots-down", 3*time.Second)
	app.Settle()
	app.Screenshot("hand-order/01-bot-menu")
	app.Press("id:sidebar-bots-down")
	inOrder(app, side("Kaji"), side("Bea"), side("Ada"), side("Cid"))
	drag(side("Cid"), side("Bea"))
	inOrder(app, side("Cid"), side("Bea"), side("Ada"))
	hostBots := func(want ...string) {
		t.Helper()
		app.WaitUntil(8*time.Second, func() bool {
			list, err := cl.ListBots(ctx)
			if err != nil {
				return false
			}
			protocol.SortBots(list)
			return slices.EqualFunc(list, want, func(b protocol.Bot, name string) bool { return b.Name == name })
		})
	}
	hostBots("Kaji", "Cid", "Bea", "Ada")
	// A drag is no press.
	if app.Exists("id:bot-workspace") {
		t.Fatal("the drag opened the bot")
	}

	// The phone shows the same order, and holding a bot moves it for the desktop too.
	phone := fixture.StartPhoneTestAppOn(t, d, opts)
	fixture.PressMobileTab(phone, "tab-team")
	hub := func(name string) string { return "id:bots-hub-row-" + handles[name] }
	phone.WaitFor(hub("Cid"), 10*time.Second)
	inOrder(phone, hub("Cid"), hub("Bea"), hub("Ada"))
	// The projects stand above the bots, and the last one would lie under the tab bar.
	phone.Scroll("id:team-list", 400)
	phone.LongPress(hub("Ada"))
	phone.WaitFor("id:team-bots-first", 3*time.Second)
	phone.Settle()
	phone.Screenshot("hand-order/02-phone-menu")
	// First among the ones the page lists, which the primary bot is not.
	phone.Press("id:team-bots-first")
	inOrder(phone, hub("Ada"), hub("Cid"), hub("Bea"))
	hostBots("Kaji", "Ada", "Cid", "Bea")
	inOrder(app, side("Ada"), side("Cid"), side("Bea"))

	// Saved prompts in the settings, first with the keyboard's way.
	fixture.OpenSettingsSection(app, "prompts")
	names := func() []string {
		resp, err := cl.ListPrompts(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(resp.Prompts))
		for i, p := range resp.Prompts {
			out[i] = p.Name
		}
		return out
	}
	was := names()
	if len(was) < 3 {
		t.Fatalf("prompts = %v", was)
	}
	row := func(name string) string { return "id:settings-prompt-" + name }
	app.WaitFor("id:settings-prompts-order-"+was[0], 8*time.Second)
	app.Press("id:settings-prompts-order-" + was[0])
	app.WaitFor("id:settings-prompts-down", 3*time.Second)
	app.Settle()
	app.Screenshot("hand-order/03-prompt-menu")
	app.Press("id:settings-prompts-down")
	inOrder(app, row(was[1]), row(was[0]), row(was[2]))
	app.WaitUntil(8*time.Second, func() bool { return slices.Equal(names()[:3], []string{was[1], was[0], was[2]}) })
	drag("id:settings-prompts-grip-"+was[2], row(was[1]))
	inOrder(app, row(was[2]), row(was[1]), row(was[0]))
	app.WaitUntil(8*time.Second, func() bool { return slices.Equal(names()[:3], []string{was[2], was[1], was[0]}) })
	app.Settle()
	app.Screenshot("hand-order/04-prompts-in-order")
}
