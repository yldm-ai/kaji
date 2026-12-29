//go:build !js

package reading

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

const reply = "Run this:\n\n```go\nfunc main() {}\n```\n\n| Port | Load |\n| --- | --- |\n| Oslo | 12 |\n\n```mermaid\nflowchart LR\n  A --> B\n```\n"

func start(t *testing.T, idiom core.Idiom, view func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{Style: core.Style{Width: core.Pt(600)}, Children: []core.Node{view(cx, st)}}
	}, nsgotest.Size(1000, 800), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	app.Settle()
	return app, st
}

func TestTextCopiesAndOpensItsBlocks(t *testing.T) {
	app, st := start(t, core.IdiomDesktop, func(cx *core.Scope, st *state.AppState) core.Node {
		return Text(cx, st, ui.TextView{Markdown: reply})
	})
	app.WaitUntil(5*time.Second, func() bool {
		code := app.Find("text:/func main/")
		return len(code.Spans) > 1
	})
	app.Press(`label:Copy >> nth=0`)
	if got := strings.TrimSpace(app.Clipboard); got != "func main() {}" {
		t.Errorf("the code copied is %q", got)
	}
	app.Press("id:table-copy")
	if got := app.Clipboard; !strings.Contains(got, "Oslo\t12") {
		t.Errorf("the table copied is %q", got)
	}
	app.Press("id:table-expand")
	show := st.PictureShow.GetUntracked()
	if show == nil || show.Pictures[0].Draw == nil || show.Pictures[0].Name != "Table" {
		t.Fatalf("the table opened %+v", show)
	}
	diagram := app.Find("id:diagram-expand").Frame.Size
	app.PressAt("id:diagram-expand", core.Point{X: core.Points(diagram.Width / 2), Y: core.Points(diagram.Height / 2)})
	show = st.PictureShow.GetUntracked()
	if show.Pictures[0].Name != "Diagram" || show.Pictures[0].Copy == nil {
		t.Errorf("the diagram opened %+v", show)
	}
}

// An address in the code of a conversation opens; other code, a file and a view that takes no presses keep theirs as it is.
func TestTextOpensAddressesInCode(t *testing.T) {
	const said = "Run `main.go:12`, then open `localhost:5173`."
	var pressed []string
	press := func(e textview.LinkPressEvent) { pressed = append(pressed, e.URL) }
	app, _ := start(t, core.IdiomPhone, func(cx *core.Scope, st *state.AppState) core.Node {
		return core.Group{
			core.View{TestID: "said", Children: []core.Node{Text(cx, st, ui.TextView{MarkdownFunc: func() string { return said }, OnLinkPress: press})}},
			core.View{TestID: "still", Children: []core.Node{Text(cx, st, ui.TextView{Markdown: said})}},
			core.View{TestID: "file", Children: []core.Node{Document(cx, st, ui.TextView{Markdown: said, OnLinkPress: press})}},
		}
	})
	links := func(in string) (out []string) {
		text := app.Find("id:" + in + " >> text:/then open/")
		for _, s := range text.Spans {
			if s.Link {
				out = append(out, text.Text[s.Start:s.End])
			}
		}
		return out
	}
	if got := links("said"); len(got) != 1 || got[0] != "localhost:5173" {
		t.Fatalf("the links of the reply are %q", got)
	}
	for _, in := range []string{"still", "file"} {
		if got := links(in); len(got) != 0 {
			t.Errorf("%s has the links %q", in, got)
		}
	}
	app.Press("id:said >> text:localhost:5173")
	if len(pressed) != 1 || pressed[0] != "http://localhost:5173" {
		t.Errorf("the press opened %q", pressed)
	}
}

// A diagram that cannot be drawn stands as code does, from the left, and has nothing to open.
func TestTextShowsTheSourceOfAnUndrawableDiagram(t *testing.T) {
	app, _ := start(t, core.IdiomDesktop, func(cx *core.Scope, st *state.AppState) core.Node {
		return Text(cx, st, ui.TextView{Markdown: "```mermaid\nflowchart LR\n  A --> --> B\n```\n"})
	})
	source := app.Find("id:diagram-source")
	if !strings.Contains(source.Text, "A --> --> B") {
		t.Errorf("the source reads %q", source.Text)
	}
	if w := source.Frame.Size.Width; w < 500 {
		t.Errorf("the source is %v wide, want the whole block, in which it starts at the left", w)
	}
	if app.Exists("id:diagram-expand") {
		t.Error("a diagram that cannot be drawn opens large")
	}
}

func TestDocumentShowsItsFrontMatter(t *testing.T) {
	app, _ := start(t, core.IdiomDesktop, func(cx *core.Scope, st *state.AppState) core.Node {
		return Document(cx, st, ui.TextView{Markdown: "---\nname: release\nallowed-tools: [Bash, Read]\n---\n# Release\n"})
	})
	app.Find("id:document-properties >> text:release")
	app.Find("id:document-properties >> text:/Bash, Read/")
	app.Find("text:Release")
	if app.Exists("text:/name: release/") {
		t.Error("the YAML shows as well")
	}
}

// A diagram of any length makes a file, in the colors of the app.
func TestADiagramMakesFiles(t *testing.T) {
	var scope *core.Scope
	var scale float64
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	}, nsgotest.Environment(core.Environment{Dark: true}), nsgotest.DrawingRenderer(func(_ *core.Drawing, size core.Size, by float64) (*image.RGBA, error) {
		scale = by
		return image.NewRGBA(image.Rect(0, 0, int(math.Ceil(float64(size.Width)*by)), int(math.Ceil(float64(size.Height)*by)))), nil
	}))
	export := func(source string, svg bool) []byte {
		t.Helper()
		var got []byte
		var fault error
		answered := false
		app.Post(func() {
			exporter(source)(scope, svg, func(data []byte, err error) { got, fault, answered = data, err, true })
		})
		app.WaitUntil(10*time.Second, func() bool { return answered })
		if fault != nil {
			t.Fatal(fault)
		}
		return got
	}
	if got := string(export("flowchart LR\n  A --> B\n", true)); !strings.HasPrefix(got, "<svg") || !strings.Contains(got, ">A<") {
		t.Errorf("the SVG is %.200s", got)
	}
	img, err := png.Decode(bytes.NewReader(export("flowchart LR\n  A --> B\n", false)))
	if err != nil || scale != 2 || img.Bounds().Dx() < 100 {
		t.Errorf("the PNG at %v: %v", scale, err)
	}
	long := "flowchart TD\n"
	for i := range 400 {
		long += fmt.Sprintf("  A%d[A step of the long way] --> A%d\n  A%d --> B%d[Another step] --> C%d[One more]\n", i, i+1, i, i, i)
	}
	if img, err = png.Decode(bytes.NewReader(export(long, false))); err != nil || scale >= 2 || img.Bounds().Dx()*img.Bounds().Dy() > 16<<20 {
		t.Errorf("a long diagram at %v: %v, %v", scale, err, img.Bounds())
	}
}
