//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// The words of a row flip the switch it ends with and name it. A switch that is off limits, a row that ends in a button and what stands below the words are left alone.
func TestSettingWordsFlipTheirSwitch(t *testing.T) {
	var on, locked, below *core.Signal[bool]
	pressed := 0
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		on, locked, below = core.NewSignal(cx, false), core.NewSignal(cx, false), core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			motion.FormRow{Title: "Send with Enter", Detail: "Shift starts a new line", Control: motion.Switch{TestID: "send", Checked: on.Get, OnChange: on.Set}},
			motion.FormRow{Title: "Managed", Control: motion.Switch{TestID: "managed", Checked: locked.Get, OnChange: locked.Set, Disabled: func() bool { return true }}},
			motion.FormRow{Title: "Clear the cache", Control: motion.Button{Label: "Clear", OnPress: func(core.PressEvent) { pressed++ }}},
			motion.FormRow{Title: "With more", Below: core.View{Children: []core.Node{core.Text{Content: "More words"}}}, Control: motion.Switch{TestID: "more", Checked: below.Get, OnChange: below.Set}},
		}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	for _, words := range []string{"Send with Enter", "Shift starts a new line"} {
		was := on.GetUntracked()
		ui.Press("text:" + words)
		if on.GetUntracked() == was {
			t.Errorf("%q does not flip the switch", words)
		}
	}
	ui.Press("id:send")
	if !on.GetUntracked() {
		t.Error("the switch does not flip once when it is pressed itself")
	}
	if got := ui.Find("id:send").Props.Label; got != "Send with Enter" {
		t.Errorf("the switch is called %q", got)
	}
	if ui.Enabled("text:Managed") || locked.GetUntracked() {
		t.Error("the words of a locked switch take a press")
	}
	for _, words := range []string{"Clear the cache", "More words"} {
		for v := ui.Find("text:" + words); v != nil; v = v.Parent {
			if v.Props.LabelPress {
				t.Errorf("%q takes a press", words)
			}
		}
	}
	if pressed != 0 || below.GetUntracked() {
		t.Error("words that name no switch did something")
	}
	if got := ui.Find("id:more").Props.Label; got != "With more" {
		t.Errorf("the switch over more words is called %q", got)
	}
}
