//go:build !js

package settings

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadableColors shows, in light, default dark and every scheme, what draws text on the accent or in a status color: a bot's count, the new bot dialog with its filter and buttons, and a workspace that waits for a permission. The phone's list is shown in light and in three schemes.
func ReadableColors(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{TemplateID: "pr-review", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{BotID: bot.ID, Title: "Confirm merge window", Summary: "All checks passed. Ready to merge?", Status: protocol.BotItemNeedsYou}); err != nil {
		t.Fatal(err)
	}
	waiting, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            t.TempDir(),
		Title:          "Release checklist",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Publish the release"},
		InitialPrompt:  "Run shell verification with permission",
	})
	if err != nil || waiting.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}

	start := func(t *testing.T, idiom core.Idiom, appearance, light, dark string, size nsgotest.Option) *nsgotest.App {
		t.Helper()
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return fixture.RootFor(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}, idiom)
		}, size, nsgotest.Idiom(idiom), fixture.EnglishStorage(map[string]string{
			"kaji.appearance":   `{"version":0,"value":"` + appearance + `"}`,
			"kaji.themeVariant": `{"version":0,"value":"` + dark + `"}`,
			"kaji.lightVariant": `{"version":0,"value":"` + light + `"}`,
		}))
	}
	type look struct{ name, appearance, light, dark string }
	looks := []look{{"light", "light", "", ""}, {"dark", "dark", "", ""}}
	for _, dark := range theme.DarkNames() {
		looks = append(looks, look{dark, "dark", "", dark})
	}
	for _, light := range theme.SchemeChoices(false) {
		looks = append(looks, look{light.Name, "light", light.Name, ""})
	}
	for _, l := range looks {
		t.Run(l.name, func(t *testing.T) {
			app := start(t, core.IdiomDesktop, l.appearance, l.light, l.dark, nsgotest.Size(1280, 860))
			shown, dark := theme.WithLight(theme.DesktopTheme(l.dark), l.light), l.appearance == "dark"
			palette := shown.Light
			if dark {
				palette = shown.Dark
			}
			count := "id:sidebar-bot-needs-you-" + bot.Handle + " >> text:1"
			app.WaitFor(count, 10*time.Second)
			if got := app.Find(count).TextStyle.Color; got != palette.AccentText {
				t.Fatalf("the bot's count is drawn in %#x, want the accent's text %#x", got, palette.AccentText)
			}
			status := "id:ws-state-" + waiting.Workspace.ID
			want := theme.AttentionColor(state.AttentionPermission, dark, palette.TextMuted)
			app.WaitUntil(10*time.Second, func() bool { return app.Exists(status) && app.Find(status).TextStyle.Color == want })
			app.Settle()
			app.Screenshot("readable-colors/" + l.name + "-list")

			app.Press("id:sidebar-bots-new")
			app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
			app.Settle()
			app.Screenshot("readable-colors/" + l.name + "-dialog")
		})
	}
	for _, l := range []look{{"light", "light", "", ""}, {"midnight", "dark", "", "midnight"}, {"claude", "dark", "", "claude"}, {"gruvbox-light", "light", "gruvbox-light", ""}} {
		t.Run("phone-"+l.name, func(t *testing.T) {
			app := start(t, core.IdiomPhone, l.appearance, l.light, l.dark, nsgotest.Size(390, 844))
			app.WaitFor("id:tabbar", 10*time.Second)
			fixture.PressMobileTab(app, "tab-spaces")
			app.WaitFor("id:ws-row-"+waiting.Workspace.ID, 10*time.Second)
			app.Settle()
			app.Screenshot("readable-colors/phone-" + l.name)
		})
	}
}
