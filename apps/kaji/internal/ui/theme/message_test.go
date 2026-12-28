package theme

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestThemeSetsTheUsersBubble(t *testing.T) {
	light := func(id string, roles map[string]string) (*core.Theme, *core.Theme) {
		plugins := []protocol.PluginManifest{{ID: "bubble", Enabled: true, Themes: []protocol.PluginTheme{{ID: id, Light: roles}}}}
		return PluginTheme("bubble/"+id, plugins), PluginMessageTheme("bubble/"+id, plugins)
	}
	for id, c := range map[string]struct {
		fill, text string // what the theme says, "" for nothing
		want       core.Color
		kept       bool // the text stays as the theme has it
	}{
		"dark-fill":        {"#24201c", "", core.RGB(0x24201c), false},
		"light-fill":       {"#e6dcfa", "", core.RGB(0xe6dcfa), true},
		"own-text":         {"#24201c", "#fbf7f1", core.RGB(0x24201c), true},
		"unreadable-text":  {"#7a4fd8", "#8a6be0", core.RGB(0x7a4fd8), false},
		"same-as-the-fill": {"#777777", "#777777", core.RGB(0x777777), false},
	} {
		roles := map[string]string{MessageRole: c.fill, "text": "#171411"}
		said := core.RGB(0x171411)
		if c.text != "" {
			roles[MessageTextRole] = c.text
			said, _ = core.ParseColor(c.text)
		}
		th, inside := light(id, roles)
		fill, text := th.Light.Colors[MessageRole], th.Light.Colors[MessageTextRole]
		if fill != c.want {
			t.Errorf("%s: the bubble is %#x, want %#x", id, fill, c.want)
		}
		if got := Contrast(text, fill); got < readable {
			t.Errorf("%s: the text %#x has a contrast of %.2f", id, text, got)
		}
		if id == "dark-fill" && text != core.RGB(0xffffff) {
			t.Errorf("%s: the theme's dark text became %#x, not white", id, text)
		}
		if (text == said) != c.kept {
			t.Errorf("%s: the text %#x became %#x", id, said, text)
		}
		if inside == nil {
			t.Fatalf("%s: a button in the bubble has the colors of the page", id)
		}
		if p := inside.Light; p.Background != fill || p.Text != text || Contrast(p.TextMuted, fill) < readable {
			t.Errorf("%s: inside the bubble %#x, %#x and %#x", id, p.Background, p.Text, p.TextMuted)
		}
		if inside.Dark.Text != th.Dark.Text || inside.Dark.Background != th.Dark.Background {
			t.Errorf("%s: changed the dark side, which says nothing", id)
		}
	}
	// What shines through a bubble is the page.
	th, _ := light("glass", map[string]string{"background": "#ffffff", MessageRole: "#00000080"})
	if got := th.Light.Colors[MessageRole]; got&0xff != 0xff || Contrast(got, core.RGB(0xffffff)) < 3 {
		t.Errorf("a translucent bubble became %#x", got)
	}
}

func TestBubbleWithoutAWordOfTheTheme(t *testing.T) {
	plugins := []protocol.PluginManifest{{ID: "plain", Enabled: true, Themes: []protocol.PluginTheme{{ID: "t", Light: map[string]string{"accent": "#7a4fd8", MessageTextRole: "#ff0000"}}}}}
	if PluginMessageTheme("plain/t", plugins) != nil || PluginMessageTheme("", plugins) != nil {
		t.Error("the inside of the bubble got colors of its own")
	}
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	cx.SetTheme(PluginTheme("plain/t", plugins))
	tint := core.RGB(0xeeeeff)
	if got, want := MessageLookOf(cx, tint), (MessageLook{Fill: tint, Text: cx.Palette().Text}); got != want {
		t.Errorf("the bubble looks like %+v, want %+v", got, want)
	}
}
