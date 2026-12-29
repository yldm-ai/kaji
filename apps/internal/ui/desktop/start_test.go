//go:build !js

package desktop

import (
	"net"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// startBeforeTheHost opens the desktop app on a host that takes the connection and does not answer yet.
func startBeforeTheHost(t *testing.T, stored map[string]string) *nsgotest.App {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, ADE, state.BootOptions{DaemonURL: "ws://" + l.Addr().String() + "/ws"})
	}, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(stored))
}

func TestANewClientStartsInTheWizard(t *testing.T) {
	app := startBeforeTheHost(t, nil)
	if !app.Exists("id:onboarding-languages") || app.Exists("id:welcome-start-demo") {
		t.Fatalf("wizard=%t, demo offered=%t before the host answers", app.Exists("id:onboarding-languages"), app.Exists("id:welcome-start-demo"))
	}
	for _, page := range []string{"theme-picker", "onboarding-providers"} {
		app.Press("id:onboarding-next")
		app.WaitFor("id:"+page, 3*time.Second)
	}
	if !app.Exists("id:onboarding-providers >> id:host-starting") || app.Enabled("id:onboarding-next") {
		t.Fatalf("starting shown=%t, next enabled=%t on the agents page", app.Exists("id:onboarding-providers >> id:host-starting"), app.Enabled("id:onboarding-next"))
	}
}

func TestAKnownClientStartsWithoutTheWelcomePage(t *testing.T) {
	app := startBeforeTheHost(t, map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`})
	if !app.Exists("id:home-starting") || app.Exists("id:host-starting") {
		t.Fatalf("start look=%t, its line=%t at the first frame", app.Exists("id:home-starting"), app.Exists("id:host-starting"))
	}
	app.Advance(startLine)
	app.Settle()
	if !app.Exists("id:home-starting >> id:host-starting") {
		t.Fatal("a slow start is not named")
	}
	for _, id := range []string{"welcome-start-demo", "welcome-open-project", "sidebar-empty-demo", "onboarding-dialog"} {
		if app.Exists("id:" + id) {
			t.Fatalf("%s is offered before the host answers", id)
		}
	}
}

const startLine = 500 * time.Millisecond
