//go:build !js

package reading

import (
	"strings"
	"testing"
	"time"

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

// TestBlockButtonsFollowTheTheme switches to dark while a table with its buttons is shown.
func TestBlockButtonsFollowTheTheme(t *testing.T) {
	var scope *core.Scope
	app, _ := start(t, core.IdiomDesktop, func(cx *core.Scope, st *state.AppState) core.Node {
		scope = cx
		return Text(cx, st, ui.TextView{Markdown: reply})
	})
	light := app.Find("id:table-copy").Style.Background
	app.SetEnvironment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en", Dark: true})
	app.Settle()
	want := core.Untracked(scope, ui.ColorsOf(scope).Raised)
	if got := app.Find("id:table-copy").Style.Background; got == light || got != want {
		t.Errorf("after the change to dark the button is %v, want %v", got, want)
	}
}
