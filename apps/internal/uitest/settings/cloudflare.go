//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startCloudflareApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, append([]nsgotest.Option{fixture.EnglishStorage(nil)}, opts...)...)
	return app, st
}

// hostSaysSignedOut waits for the answer of the host, which the page asks each time it opens. The host of the test has no account, so what seedConnectedCloudflare says holds only after it.
func hostSaysSignedOut(app *nsgotest.App) {
	app.WaitFor("id:cloudflare-page >> id:cloudflare-sign-in-connect", 5*time.Second)
}

func seedConnectedCloudflare(app *nsgotest.App, st *state.AppState) {
	app.Post(func() {
		st.ProviderAuth.ApplyChanged(protocol.ProviderAuthChangedEvent{
			Status: protocol.ProviderAuthStatus{
				Provider:  protocol.ProviderAuthCloudflare,
				Name:      "Cloudflare",
				Connected: true,
				Method:    protocol.ProviderAuthMethodOAuth,
				Account:   "alex@example.com",
			},
		})
		st.Cloudflare.Overview.Set(&protocol.CloudflareOverview{
			Connected:           true,
			Method:              protocol.ProviderAuthMethodOAuth,
			AccountLabel:        "alex@example.com",
			SelectedAccountID:   "acct-1",
			SelectedAccountName: "Alex Production",
			Accounts: []protocol.CloudflareAccountSummary{
				{ID: "acct-1", Name: "Alex Production"},
			},
			Zones: []protocol.CloudflareZoneSummary{
				{ID: "z-1", Name: "example.com", Status: "active", Plan: "Pro"},
			},
			Workers: []protocol.CloudflareWorkerSummary{
				{Name: "edge-api", ModifiedOn: "2026-12-29T10:00:00Z"},
			},
			R2Buckets: []protocol.CloudflareR2BucketSummary{
				{Name: "media-assets", Location: "WNAM"},
			},
			D1Databases: []protocol.CloudflareD1DatabaseSummary{
				{ID: "d1-1", Name: "app-prod", NumTables: 6, FileSizeBytes: 245760},
			},
		})
	})
	app.Settle()
}

// Cloudflare opens the native Cloudflare page on desktop, checks browser OAuth sign-in and the connected service view, and signs out.
func Cloudflare(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.OpenFromMore(app, "nav-more-cloudflare")
	app.WaitFor("id:cloudflare-page >> id:cloudflare-sign-in-connect", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/desktop-sign-in")

	seedConnectedCloudflare(app, st)
	app.WaitFor("id:cloudflare-service >> id:cloudflare-service-zones", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/desktop-service")

	// Title bar stays clear of the floating header back button.
	var bar core.Points
	app.Post(func() { bar = core.Untracked(st.Scope, func() core.Points { return desktop.TitleBar(st.Scope).Top }) })
	app.Settle()
	if y := app.Find("id:cloudflare-service-back").WindowFrame().Origin.Y; y < bar || y > bar+44 {
		t.Fatalf("the way out is at %v, not right below the window's own controls", y)
	}

	// Resizing the window keeps the native service page open.
	app.Resize(520, 820)
	app.Settle()
	if !app.Exists("id:cloudflare-service") {
		t.Fatal("resizing the window closed the page")
	}
	app.Resize(1280, 820)
	app.Settle()

	app.Press("id:cloudflare-service-back")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)

	app.Post(func() { st.OpenSetting("integrations.cloudflare") })
	const row = "id:settings-item-integrations.cloudflare >> id:provider-row-cloudflare"
	app.WaitFor(row, 5*time.Second)
	if n := len(app.Query("id:settings-page-integrations >> text:Cloudflare")); n != 1 {
		t.Fatalf("the integrations name Cloudflare %d times", n)
	}
	app.Press(row)
	hostSaysSignedOut(app)
	seedConnectedCloudflare(app, st)
	app.WaitFor("id:cloudflare-service", 5*time.Second)
	app.Press("id:cloudflare-sign-out")
	app.WaitFor("id:cloudflare-sign-in-connect", 5*time.Second)
}

// CloudflareLeaving verifies other navigation destinations cleanly close the Cloudflare page.
func CloudflareLeaving(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	open := func() {
		t.Helper()
		app.Post(st.Cloudflare.Show)
		app.WaitFor("id:cloudflare-sign-in-connect", 5*time.Second)
		app.Settle()
	}
	for _, leave := range []struct {
		name string
		do   func()
	}{
		{"New workspace while Home shows", func() { app.ChooseMenu("File", "New workspace") }},
		{"a command of the palette", func() {
			app.ChooseMenu("View", "Command Center")
			app.WaitFor("id:command-center-palette", 3*time.Second)
			app.Type("id:command-center-palette >> role:textbox", "Fleet")
			app.WaitFor("id:command-center-palette >> role:option >> text:Fleet", 3*time.Second)
			app.Press("id:command-center-palette >> role:option >> text:Fleet")
		}},
		{"a link", func() { app.OpenLinks("kaji://new?prompt=x") }},
	} {
		app.Post(func() { st.ActiveNav.Set(state.NavHome) })
		open()
		leave.do()
		app.Settle()
		if app.Exists("id:cloudflare-page") {
			t.Fatalf("%s stays under the page", leave.name)
		}
	}
}

// CloudflareUnsaved verifies the native service page has no embedded unsaved-form traps and closes cleanly on navigation.
func CloudflareUnsaved(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, TitleBar: core.Edges{Top: 28, Left: 72}}), nsgotest.Size(1280, 820))
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Post(st.Cloudflare.Show)
	hostSaysSignedOut(app)
	seedConnectedCloudflare(app, st)
	app.WaitFor("id:cloudflare-service", 5*time.Second)
	app.ChooseMenu("File", "New workspace")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
}

// CloudflarePhone opens Kaji's native Cloudflare page on phone from Settings, inspects connected resources, and returns.
func CloudflarePhone(t *testing.T) {
	app, st := startCloudflareApp(t, nsgotest.Environment(core.Environment{OS: core.OSIOS, Simulated: true, Idiom: core.IdiomPhone, SafeArea: core.Edges{Top: 47, Bottom: 34}}), nsgotest.Size(390, 844))
	app.WaitFor("id:tab-bar", 5*time.Second)
	fixture.PressMobileTab(app, "tab-settings")
	app.ScrollIntoView("id:more-cloudflare")
	app.Press("id:more-cloudflare")
	app.WaitFor("id:cloudflare-sign-in-connect", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/phone-sign-in")

	seedConnectedCloudflare(app, st)
	app.WaitFor("id:cloudflare-service >> id:cloudflare-service-zones", 5*time.Second)
	app.Settle()
	app.Screenshot("cloudflare/phone-service")

	if top := app.Find("id:cloudflare-service-back").WindowFrame().Origin.Y; top < 47 {
		t.Fatalf("the way out starts at %v, under the status bar", top)
	}

	app.Press("id:cloudflare-service-back")
	app.WaitForGone("id:cloudflare-page", 3*time.Second)
	app.WaitFor("id:more-list", 3*time.Second)
}
