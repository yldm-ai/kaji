//go:build !js

package motion

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// A row's control goes under the words where both have no room side by side, so the words are not broken into very short lines. A switch leaves them room and stays at the end.
func TestControlGoesUnderTheWordsOfANarrowRow(t *testing.T) {
	const words = "Copy these files into every new worktree"
	buttons := core.View{TestID: "control", Style: core.Style{Width: core.Pt(180), Height: core.Pt(28)}}
	toggle := core.View{TestID: "control", Style: core.Style{Width: core.Pt(38), Height: core.Pt(22)}}
	for _, look := range []struct {
		name string
		flat bool
	}{{"compact", true}, {"studio", false}} {
		for _, tc := range []struct {
			name    string
			width   core.Points
			control core.Node
			beside  bool
		}{{"buttons, wide", 720, buttons, true}, {"buttons, narrow", 300, buttons, false}, {"switch, narrow", 300, toggle, true}} {
			t.Run(look.name+", "+tc.name, func(t *testing.T) {
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					Flat.Provide(cx, func() bool { return look.flat })
					return core.View{Style: core.Style{Width: core.Pt(tc.width)}, Children: []core.Node{
						FormRow{TestID: "row", Icon: lucide.Folder, Title: words, Detail: "Separate the names with commas", Control: tc.control},
						FormRow{TestID: "pressed", Icon: lucide.Folder, Title: words, Control: core.View{TestID: "mark", Style: core.Style{Width: core.Pt(180), Height: core.Pt(20)}}, OnPress: func() {}},
					}}
				}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
				row, title, control := app.Find("id:row").WindowFrame(), app.Find("id:row >> text:"+words).WindowFrame(), app.Find("id:control").WindowFrame()
				if tc.beside {
					if control.Origin.X < title.Origin.X+title.Size.Width || row.Origin.X+row.Size.Width-control.Origin.X-control.Size.Width > plainRowPad {
						t.Errorf("the control is at %+v and the words at %+v of %+v", control, title, row)
					}
				} else if control.Origin.X != title.Origin.X || control.Origin.Y < title.Origin.Y+title.Size.Height {
					t.Errorf("the control is at %+v, not under the words at %+v", control, title)
				}
				if title.Size.Width < 150 {
					t.Errorf("the words have %v points", title.Size.Width)
				}
				if w := app.Find("id:pressed >> text:" + words).WindowFrame().Size.Width; w < 150 {
					t.Errorf("the words of a row that is pressed have %v points", w)
				}
			})
		}
	}
}
