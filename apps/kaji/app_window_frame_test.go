//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/navigation"
)

func TestKajiMainWindowOpensAtSavedFrame(t *testing.T) {
	navigation.MainWindowOpensAtSavedFrame(t, false, appMain)
}

func TestKajiDiscardLegacyZoomedBounds(t *testing.T) {
	var frame core.WindowFrame
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		frame = state.SavedWindowFrame(cx)
		return core.View{}
	}, nsgotest.Storage(map[string]string{
		"kaji.windowState": `{"version":0,"value":{"Width":1920,"Height":1080,"Maximized":true,"Saved":true}}`,
	}))
	if frame != (core.WindowFrame{}) {
		t.Fatalf("zoomed display bounds became the restore target: %+v", frame)
	}
}

// Without a choice of its own, a computer starts in the language of the system.
func TestKajiDefaultLanguage(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820,
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "ja"}),
		nsgotest.Storage(map[string]string{"kaji.activeNav": `{"version":0,"value":"home"}`, "kaji.campus.startInTools": `{"version":0,"value":true}`}))
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Settle()
	app.Screenshot("window/default-language")
	app.WaitFor("id:sidebar-overview >> label:メインチャット", 3*time.Second)
}

func TestKajiSavedLanguage(t *testing.T) {
	for _, tc := range []struct{ stored, system, want string }{
		{"en", "ja", "Home"},
		{"", "en", "Home"},
		{"ja", "en", "ホーム"},
	} {
		t.Run(tc.stored+"-"+tc.system, func(t *testing.T) {
			app, _ := fixture.StartTestApp(t, 1280, 820,
				nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: tc.system}),
				fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"` + tc.stored + `"}`}))
			app.WaitFor("id:workbench-navigation >> label:"+tc.want, 5*time.Second)
		})
	}
}
