package settings

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// WhatsNew: after an update the release notes open on their highlights with everything else folded under headings, and a press opens one of them, on a computer and on a phone.
func WhatsNew(t *testing.T) {
	if target := nsgotest.Target(); strings.HasPrefix(target, "ios") || strings.HasPrefix(target, "android") {
		t.Skip("a device keeps its own size")
	}
	for name, opts := range map[string][]nsgotest.Option{
		"desktop": {nsgotest.Size(1100, 760)},
		"phone":   {nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Simulated: true, Idiom: core.IdiomPhone, Locale: "en", SafeArea: core.Edges{Top: 47, Bottom: 34}})},
	} {
		t.Run(name, func(t *testing.T) {
			d := fixture.StartTestDaemon(t)
			fixture.SetUpCompany(t, d)
			start := fixture.StartDesktopTestAppOn
			if name == "phone" {
				start = fixture.StartShellTestAppOn
			}
			app := start(t, d, state.BootOptions{}, append(opts, fixture.EnglishStorage(map[string]string{
				"kaji.onboardingCompleted": `{"version":0,"value":true}`,
				"kaji.lastSeenRelease":     `{"version":0,"value":"0.0.1"}`,
				"kaji.keymapNoticeSeen":    `{"version":0,"value":true}`,
			}))...)
			release := "id:changelog-dialog >> id:changelog-release-" + changelog.Latest()
			app.WaitFor(release, 5*time.Second)
			// The dialog grows while it opens, and its heights are compared below.
			app.Advance(time.Second)
			app.Settle()
			app.Screenshot("whats-new/" + name)
			folded := app.Find(release).WindowFrame().Size.Height
			app.Press(release + " >> id:changelog-group-0 >> role:button")
			app.WaitUntil(3*time.Second, func() bool { return app.Find(release).WindowFrame().Size.Height > folded+100 })
			app.Settle()
			app.Screenshot("whats-new/" + name + "-open")
			app.Press(release + " >> id:changelog-group-0 >> role:button")
			app.WaitUntil(10*time.Second, func() bool { return app.Find(release).WindowFrame().Size.Height == folded })
		})
	}
}
