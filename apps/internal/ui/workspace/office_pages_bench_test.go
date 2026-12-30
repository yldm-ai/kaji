//go:build !js

package workspace

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
)

// BenchmarkOfficePagesScroll200 measures scrolling a 200-block mixed office document in office-pages.
func BenchmarkOfficePagesScroll200(b *testing.B) {
	blocks := make([]office.Block, 0, 200)
	for i := range 200 {
		switch i % 10 {
		case 0:
			blocks = append(blocks, office.Block{Slide: i/10 + 1})
		case 1:
			blocks = append(blocks, office.Block{Notes: true})
		case 2:
			blocks = append(blocks, office.Block{Other: "chart"})
		case 3:
			blocks = append(blocks, office.Block{Paragraph: &office.Paragraph{
				Key:    fmt.Sprintf("p-%03d", i),
				Marker: "•",
				Level:  1,
				Runs:   []office.Run{{Text: fmt.Sprintf("Bullet item %d", i)}},
			}})
		default:
			blocks = append(blocks, office.Block{Paragraph: &office.Paragraph{
				Key:     fmt.Sprintf("p-%03d", i),
				Heading: i % 3,
				Runs:    []office.Run{{Text: fmt.Sprintf("Paragraph %d body text", i)}},
			}})
		}
	}
	doc := &office.Document{Kind: office.KindPresentation, Blocks: blocks}
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		v := &officeView{
			colors:      ui.ColorsOf(cx),
			editable:    true,
			base:        core.NewSignal(cx, doc),
			shown:       core.NewSignalFunc(cx, officeShown{doc: doc}, func(a, b officeShown) bool { return a.doc == b.doc && a.edits == b.edits }),
			edits:       core.NewMemo(cx, func() string { return "" }),
			parsedEdits: core.NewMemoFunc(cx, func() office.Edits { return nil }, nil),
		}
		return v.pages(cx, doc)
	}, nsgotest.Size(800, 400), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		app.ScrollTo("id:office-pages", core.Point{Y: core.Points((i%20)*320 + 100)})
		app.Settle()
	}
}
