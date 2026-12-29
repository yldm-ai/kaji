//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PictureService: the service that makes pictures is off until its address and model are set, its key goes to the host and does not come back, and clearing the address forgets all of it.
func PictureService(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, state.SettingsSessionTools)
	pictures := func(what string, ok func(protocol.PictureService) bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(d.Config().Pictures); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the host has %+v", what, d.Config().Pictures)
			}
			app.Settle()
		}
	}
	app.WaitFor("id:settings-pictures-url", 5*time.Second)
	if app.Exists("id:settings-pictures-key") {
		t.Fatal("a key can be entered before there is a service")
	}
	app.ScrollIntoView("id:settings-pictures-url")
	app.Settle()
	app.Screenshot("pictures/off")

	app.Type("id:settings-pictures-url", "https://pictures.example.com/v1/")
	app.Submit("id:settings-pictures-url")
	pictures("the address", func(p protocol.PictureService) bool { return p.URL == "https://pictures.example.com/v1" })
	app.WaitFor("id:settings-pictures-model", 5*time.Second)
	app.Type("id:settings-pictures-model", "painter-1")
	app.Submit("id:settings-pictures-model")
	pictures("the model", func(p protocol.PictureService) bool { return p.Ready() && p.Model == "painter-1" })
	app.Type("id:settings-pictures-key", "picture-key-ui")
	app.Submit("id:settings-pictures-key")
	app.WaitUntil(10*time.Second, func() bool { return app.Find("id:settings-pictures-key").Text == "" })
	pictures("the key", func(p protocol.PictureService) bool { return p.Key == "" })
	app.ScrollIntoView("id:settings-pictures-key")
	app.Settle()
	app.Screenshot("pictures/set")

	app.Clear("id:settings-pictures-url")
	app.Submit("id:settings-pictures-url")
	pictures("no service", func(p protocol.PictureService) bool { return p.URL == "" })
	app.WaitForGone("id:settings-pictures-key", 5*time.Second)

	// So does clearing it while the key is still on its way.
	app.Type("id:settings-pictures-url", "https://pictures.example.com/v1")
	app.Submit("id:settings-pictures-url")
	app.WaitFor("id:settings-pictures-key", 5*time.Second)
	app.Type("id:settings-pictures-key", "picture-key-ui")
	app.Submit("id:settings-pictures-key")
	app.Clear("id:settings-pictures-url")
	app.Submit("id:settings-pictures-url")
	pictures("no service after a key", func(p protocol.PictureService) bool { return p.URL == "" })
	app.WaitForGone("id:settings-pictures-key", 5*time.Second)
}
