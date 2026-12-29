package theme

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPluginThemeRefusesColorsWithoutAValue(t *testing.T) {
	plugins := []protocol.PluginManifest{{ID: "deferred", Enabled: true, Themes: []protocol.PluginTheme{{ID: "t", Light: map[string]string{"text": "currentColor", "surface": "#102030"}}}}}
	th := PluginTheme("deferred/t", plugins)
	if want := baseDefaultTheme().Light.Text; th.Light.Text != want {
		t.Errorf("the text became %#x, want the default %#x", th.Light.Text, want)
	}
	if th.Light.Surface != 0x102030ff {
		t.Errorf("the surface is %#x", th.Light.Surface)
	}
}
