package reviewdata

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// TestLinkedPictureSize shows a picture on its own, in a line of text and with a menu around it: in its own size, no taller than 240 points and no wider than the text.
func TestLinkedPictureSize(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		want          core.Size
	}{
		{"small", 40, 20, core.Size{Width: 40, Height: 20}},
		{"tall", 300, 480, core.Size{Width: 150, Height: 240}},
		{"wide", 1200, 300, core.Size{Width: 400, Height: 100}},
	} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, tc.width, tc.height))); err != nil {
			t.Fatal(err)
		}
		for place, markdown := range map[string]string{"alone": "![map](map.png)", "in a line": "The map ![map](map.png) shows it.", "after a line": "**The map:\n![map](map.png)**"} {
			for _, menu := range []bool{false, true} {
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Width: core.Pt(400)}, Children: []core.Node{textview.TextView{Markdown: markdown, RenderImage: func(cx *core.Scope, _ textview.Image) core.Node {
						picture := linkedPicture(cx, core.ImageSource{Data: data.Bytes()}, core.Size{Width: core.Points(tc.width), Height: core.Points(tc.height)})
						if menu {
							return ui.ContextMenu{Style: AroundPicture, Trigger: picture, Children: []core.Node{ui.MenuItem{Text: "Copy"}}}
						}
						return picture
					}}}}
				}, nsgotest.Size(800, 600))
				app.Settle()
				all := app.Query("role:image")
				got := all[len(all)-1].Frame
				if got.Size != tc.want {
					t.Errorf("a %s picture %s (menu %v) is %v, want %v\n%s", tc.name, place, menu, got.Size, tc.want, strings.TrimSpace(app.Dump()))
				}
			}
		}
	}
}
