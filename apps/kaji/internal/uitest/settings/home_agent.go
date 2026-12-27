//go:build !js

package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HomeSetsUpAnAgent covers a computer with a project and no agent: Home says so and opens the wizard's step for it, which puts the agent that only wants a key first, takes the key there, and leaves Home ready for a task.
func HomeSetsUpAnAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	if err := os.Symlink("/bin/sh", filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	// The daemon looks for the agents as it starts, so those of this computer must be out of its sight by then.
	t.Setenv("PATH", bin)
	srv := kajiAgentService(t, nil)
	d := fixture.StartTestDaemon(t)
	t.Setenv("PATH", bin)
	fixture.SetUpCompany(t, d)
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "home-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if _, err := fixture.DialTestDaemon(t, d).CreateProject(t.Context(), protocol.CreateProjectRequest{Path: dir, Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings")
	})
	app.Key("mod+8")
	app.WaitFor("id:home-no-agent", 10*time.Second)
	app.Settle()
	app.Screenshot("home-agent/home")

	app.Press("id:home-set-up-agent")
	const kaji, codex = "id:onboarding-provider-" + protocol.KajiAgentProviderID, "id:onboarding-provider-codex"
	app.WaitFor(kaji, 5*time.Second)
	if app.Find(kaji).WindowFrame().Origin.Y > app.Find(codex).WindowFrame().Origin.Y {
		t.Error("the agent that only wants a key comes after one to install")
	}
	app.Settle()
	app.Screenshot("home-agent/agents")
	app.Press(kaji)
	app.WaitFor("id:kaji-agent-key", 5*time.Second)
	app.WaitFor("id:onboarding-back", 3*time.Second)
	app.Settle()
	app.Screenshot("home-agent/key")
	app.Type("id:kaji-agent-url", srv.URL+"/v1")
	app.Type("id:kaji-agent-key", kajiAgentTestKey)
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:onboarding-agent-verify", 15*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:onboarding-next") })
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-dialog", 5*time.Second)
	app.WaitForGone("id:home-no-agent", 5*time.Second)
	app.WaitFor("id:home-config-face >> text:/Kaji/", 5*time.Second)
	app.Settle()
	app.Screenshot("home-agent/ready")
}
