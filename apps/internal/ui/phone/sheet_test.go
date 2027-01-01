//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
)

// TestASheetsRowsRunToItsEdge has a sheet with more rows than it can show: they go on to its lower edge, and the last one ends clear of the home indicator. What stands at a sheet's foot stays there, and a short sheet does not scroll.
func TestASheetsRowsRunToItsEdge(t *testing.T) {
	rows := 0
	var open, foot *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open, foot = core.NewSignal(cx, false), core.NewSignal(cx, false)
		return core.Dynamic(func(cx *core.Scope) core.Node {
			s := Sheet{TestID: "sheet", Title: func() string { return "More" }, Open: open.Get, OnClose: func() { open.Set(false) }}
			for i := range rows {
				row := core.View{Style: core.Style{Height: core.Pt(50), FlexShrink: core.NoShrink}}
				if i == rows-1 {
					row.TestID = "last"
				}
				s.Children = append(s.Children, row)
			}
			if foot.Get() {
				s.Foot = core.View{TestID: "foot", Style: core.Style{Height: core.Pt(50)}}
			}
			return s
		})
	}, nsgotest.Environment(iPhone(26)), nsgotest.Size(390, 844))
	bottom := func(sel string) core.Points {
		f := app.Find(sel).WindowFrame()
		return f.Origin.Y + f.Size.Height
	}
	show := func(n int, withFoot bool) {
		app.Post(func() { open.Set(false) })
		app.WaitForGone("id:sheet", 3*time.Second)
		rows = n
		app.Post(func() { foot.Set(!withFoot); foot.Set(withFoot); open.Set(true) })
		app.WaitFor("id:last", 3*time.Second)
		// The sheet slides in.
		app.Advance(time.Second)
		app.Settle()
	}

	show(40, false)
	list := app.Find("id:last")
	for list.Kind != nsgotest.KindScroll {
		list = list.Parent
	}
	if f := list.WindowFrame(); f.Origin.Y+f.Size.Height != 844 {
		t.Errorf("the rows end at %v of a sheet that ends at 844", f.Origin.Y+f.Size.Height)
	}
	app.Scroll("id:last", 5000)
	app.Settle()
	if got := bottom("id:last"); got > 844-34 || got < 844-34-20 {
		t.Errorf("scrolled to the end, the last row ends at %v, want just above the home indicator at %v", got, 844-34)
	}

	show(3, false)
	if got := bottom("id:last"); got != 844-34-16 {
		t.Errorf("the last row of a short sheet ends at %v, want %v", got, 844-34-16)
	}

	show(40, true)
	if got := bottom("id:foot"); got != 844-34-16 {
		t.Errorf("the foot ends at %v, want %v", got, 844-34-16)
	}
}

// TestASwitchThatIsOffShowsOnEveryGround checks that the track of a switch that is off differs from the color behind it: a fixed color was that of a sheet's glass, so only the knob could be seen.
func TestASwitchThatIsOffShowsOnEveryGround(t *testing.T) {
	for _, look := range []core.Appearance{core.AppearanceLight, core.AppearanceDark} {
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetAppearance(look)
			cx.SetTheme(palette.PhoneTheme(""))
			return core.Func(func(cx *core.Scope) core.Node {
				off := track(ColorsOf(cx), false).Background
				if alpha := off & 0xff; alpha == 0 || alpha == 0xff {
					t.Errorf("appearance %v: the track of a switch that is off has the alpha %d, want a see-through color", look, alpha)
				}
				return core.View{}
			})
		})
	}
}
