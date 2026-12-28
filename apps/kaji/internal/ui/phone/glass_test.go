//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/palette"
)

// onGlass reports whether a view at or over v, up to the screen, is drawn in the system's glass.
func onGlass(v *nsgotest.View) bool {
	for ; v != nil; v = v.Parent {
		if v.Style.Glass != core.GlassNone {
			return true
		}
	}
	return false
}

// TestOverlaysAreGlass opens each kind of overlay that the phone shares with the desktop. All of them lie on the phone's own sheet, and what is chosen in them still works.
func TestOverlaysAreGlass(t *testing.T) {
	chosen, value := "", "a"
	word := func(s string) func() string { return func() string { return s } }
	var confirm *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		cx.SetTheme(palette.PhoneTheme(""))
		motion.Flat.Provide(cx, func() bool { return true })
		ProvideOverlays(cx)
		confirm = core.NewSignal(cx, false)
		return core.View{Style: Fill, Children: []core.Node{
			motion.Menu{TestID: "menu", LabelFunc: word("More"), Face: IconMenuFace(cx, lucide.Ellipsis), Children: []core.Node{motion.MenuItem{TestID: "menu-item", Text: "Pin", OnSelect: func() { chosen = "menu" }}}},
			motion.ContextMenu{Trigger: core.View{TestID: "row", Style: core.Style{Height: core.Pt(60)}}, Open: confirm.Get, OnOpenChange: func(open bool, _ base.Reason) { confirm.Set(open) }, Children: []core.Node{motion.MenuItem{TestID: "context-item", Text: "Copy", OnSelect: func() { chosen = "context" }}}},
			motion.Select[string]{TestID: "select", Label: "Kind", Options: []ui.Option[string]{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, Value: func() string { return value }, OnChange: func(v string) { value = v }},
			alertOf(cx),
		}}
	}, nsgotest.Environment(iPhone(26)), nsgotest.Size(390, 844))

	app.Press("id:menu")
	app.WaitFor("id:menu-item", time.Second)
	if !onGlass(app.Find("id:menu-item")) {
		t.Error("a menu is not glass")
	}
	app.Press("id:menu-item")
	app.WaitForGone("id:menu-item", time.Second)
	if chosen != "menu" {
		t.Errorf("the menu chose %q", chosen)
	}

	app.Post(func() { confirm.Set(true) })
	app.WaitFor("id:context-item", time.Second)
	if !onGlass(app.Find("id:context-item")) {
		t.Error("a context menu is not glass")
	}
	app.Press("id:context-item")
	app.WaitForGone("id:context-item", time.Second)
	if chosen != "context" {
		t.Errorf("the context menu chose %q", chosen)
	}

	app.Press("id:select")
	app.WaitFor("id:select-1", time.Second)
	if !onGlass(app.Find("id:select-1")) {
		t.Error("a choice is not glass")
	}
	app.Press("id:select-1")
	app.WaitForGone("id:select-1", time.Second)
	if value != "b" {
		t.Errorf("the choice is %q", value)
	}

	app.Press("id:ask")
	app.WaitFor("id:sure", time.Second)
	if !onGlass(app.Find("id:sure")) {
		t.Error("an alert is not glass")
	}
}

// TestPaletteIsGlass has the command palette on glass in both of its forms: a sheet on a phone, and a dialog on a tablet.
func TestPaletteIsGlass(t *testing.T) {
	for name, width := range map[string]core.Points{"phone": 390, "tablet": 1024} {
		t.Run(name, func(t *testing.T) {
			var open *core.Signal[bool]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
				cx.SetTheme(palette.PhoneTheme(""))
				motion.Flat.Provide(cx, func() bool { return true })
				ProvideOverlays(cx)
				open = core.NewSignal(cx, false)
				return core.View{Style: Fill, Children: []core.Node{motion.CommandDialog{Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, Command: ui.Command{TestID: "palette", Items: func() []base.CommandItem { return nil }}}}}
			}, nsgotest.Environment(iPhone(26)), nsgotest.Size(width, 844))
			app.Post(func() { open.Set(true) })
			app.WaitFor("id:palette", time.Second)
			if !onGlass(app.Find("id:palette")) {
				t.Error("the palette is not glass")
			}
		})
	}
}

// alertOf is a button and the alert it opens.
func alertOf(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	return core.Group{
		Button{TestID: "ask", Text: func() string { return "Delete" }, OnPress: func() { open.Set(true) }},
		motion.AlertDialog{TestID: "alert", Title: "Delete it?", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, Actions: []ui.AlertAction{{TestID: "sure", Text: "Delete"}}},
	}
}

// TestFootFloatsOverThePage has a list run on under the field at a page's foot from iOS 26 and end above it before, with its last row clear of the field in both.
func TestFootFloatsOverThePage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		major int
	}{{"iOS 26", 26}, {"iOS 18", 18}} {
		t.Run(tc.name, func(t *testing.T) {
			floats := tc.major >= 26
			ref := &core.Ref{}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return ListPage(cx, func(cx *core.Scope) core.Node {
					return Foot(cx, ref, func(*core.Scope) core.Node {
						list := Column("list", core.View{TestID: "rows", Style: core.Style{Height: core.Pt(2000)}})
						list.Ref = ref
						return list
					}, Dock(cx, Field{TestID: "field", Value: func() string { return "" }, OnChange: func(string) {}, Placeholder: func() string { return "Name" }}))
				})
			}, nsgotest.Environment(iPhone(tc.major)), nsgotest.Size(390, 844))
			app.Settle()
			field, list := app.Find("id:field").WindowFrame(), app.Find("id:list").WindowFrame()
			if end := list.Origin.Y + list.Size.Height; floats != (end == 844) {
				t.Errorf("the list ends at %v and the field starts at %v", end, field.Origin.Y)
			}
			if end := field.Origin.Y + field.Size.Height; end > 844-34 {
				t.Errorf("the field reaches into the home indicator, to %v", end)
			}
			if got := onGlass(app.Find("id:field")); got != floats {
				t.Errorf("the field is glass: %v", got)
			}
			app.Post(func() { ref.ScrollToEnd(false) })
			app.Settle()
			rows := app.Find("id:rows").WindowFrame()
			if end := rows.Origin.Y + rows.Size.Height; end > field.Origin.Y {
				t.Errorf("the last row ends at %v, under the field at %v", end, field.Origin.Y)
			}
		})
	}
}

// TestNoGlassOnGlass has a message field be glass over a page and opaque in a sheet, which is glass itself.
func TestNoGlassOnGlass(t *testing.T) {
	word := func(s string) func() string { return func() string { return s } }
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		field := func(id string, onSheet bool) core.Node {
			return Composer{TestID: id, SendID: id + "-send", OnSheet: onSheet, Value: word(""), OnChange: func(string) {}, Placeholder: word("Message"), SendLabel: word("Send"), OnSend: func() {}}
		}
		return core.View{Style: Fill, Children: []core.Node{field("page", false), field("sheet", true)}}
	}, nsgotest.Environment(iPhone(26)), nsgotest.Size(390, 844))
	if !onGlass(app.Find("id:page-box")) {
		t.Error("the field over a page is not glass")
	}
	if onGlass(app.Find("id:sheet-box")) {
		t.Error("the field in a sheet is glass on glass")
	}
}
