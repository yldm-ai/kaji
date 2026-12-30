//go:build !js

package automation

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StarterTeam gives a team with only its primary bot the starter team in one tap, on a computer or on a phone.
func StarterTeam(t *testing.T, phone bool) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	primary, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Kaji", Provider: "demo", IsPrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	opts := state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}
	var app *nsgotest.App
	if phone {
		app = fixture.StartPhoneTestAppOn(t, d, opts)
		fixture.PressMobileTab(app, "tab-team")
	} else {
		app = nsgotest.Start(t, func(cx *core.Scope) core.Node { return fixture.Root(cx, opts) }, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
		app.WaitFor("id:sidebar-bots-section", 10*time.Second)
		app.Key("mod+k")
		app.WaitFor("id:command-center-palette", 3*time.Second)
		app.Type("id:command-center-palette >> role:textbox", "Bots")
		app.Key("enter")
	}
	app.WaitFor("id:bots-starter-team-btn", 10*time.Second)
	app.Settle()
	app.Screenshot("starter-team/01-offer")
	app.Press("id:bots-starter-team-btn")
	// The group is made last.
	var groups []protocol.BotGroup
	app.WaitUntil(15*time.Second, func() bool {
		groups, err = cl.ListBotGroups(ctx)
		return err == nil && len(groups) == 1
	})
	app.WaitForGone("id:bots-starter-team-btn", 5*time.Second)

	bots, err := cl.ListBots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(bots) != 4 {
		t.Fatalf("the team has %d bots, want the primary one and three more", len(bots))
	}
	for _, b := range bots {
		if b.ID != primary.ID && (b.Provider != "demo" || b.LookAroundEnabled || b.TemplateID == "") {
			t.Errorf("@%s: provider %q, looks around %v, template %q", b.Handle, b.Provider, b.LookAroundEnabled, b.TemplateID)
		}
	}
	if len(groups) != 1 || len(groups[0].MemberBotIDs) != 4 || groups[0].LeadBotID != primary.ID {
		t.Fatalf("groups: %+v", groups)
	}
	app.Settle()
	app.Screenshot("starter-team/02-team")
}
