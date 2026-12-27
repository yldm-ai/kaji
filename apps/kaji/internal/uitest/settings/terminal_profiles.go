//go:build !js

package settings

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalProfiles writes a list of programs for new terminals, sees a line that is none, and takes one away again.
func TerminalProfiles(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	cl := fixture.DialTestDaemon(t, d)
	saved := func(names ...string) (profiles []protocol.TerminalProfile) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			cfg, err := cl.GetDaemonConfig(t.Context())
			if err != nil {
				return false
			}
			profiles = cfg.TerminalProfiles
			return slices.EqualFunc(profiles, names, func(p protocol.TerminalProfile, name string) bool { return p.Name == name })
		})
		return profiles
	}

	const list, save = "id:settings-terminal-profiles-input", "id:settings-terminal-profiles-save"
	fixture.OpenSettingsSection(app, "appearance")
	app.WaitFor(list, 5*time.Second)
	app.ScrollIntoView(save)
	app.WaitUntil(3*time.Second, func() bool { return app.Enabled(list) })
	if app.Enabled(save) {
		t.Error("an unchanged list can be saved")
	}
	app.Type(list, "Fish: fish -l\nPython")
	app.WaitFor("text:/: Python$/", 3*time.Second)
	if app.Enabled(save) {
		t.Error("a line without a command can be saved")
	}
	app.Screenshot("terminal-profiles/wrong")
	app.Type(list, ": python3 -i")
	app.WaitUntil(3*time.Second, func() bool { return app.Enabled(save) })
	app.Screenshot("terminal-profiles/after")
	app.Press(save)
	profiles := saved("Default Shell", "Fish", "Python")
	if p := profiles[2]; p.ID == "" || p.Shell != "python3" || !slices.Equal(p.Args, []string{"-i"}) {
		t.Fatalf("saved %+v", p)
	}
	app.WaitUntil(3*time.Second, func() bool { return !app.Enabled(save) })
	app.Clear(list)
	app.Type(list, "Python: python3")
	app.Press(save)
	if p := saved("Default Shell", "Python")[1]; p.ID != profiles[2].ID || len(p.Args) != 0 {
		t.Fatalf("the changed profile is %+v, was %+v", p, profiles[2])
	}
}
