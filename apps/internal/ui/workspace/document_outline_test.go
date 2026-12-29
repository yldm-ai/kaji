//go:build !js

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// The blocks of a document far from the viewport are not built yet, and those of closed details never are: both have headings without a view.
func TestOutlineOfADocumentWithHeadingsThatAreNotBuilt(t *testing.T) {
	long := strings.Repeat("Every step here has an owner and a day, and the next one waits until it is done and written down.\n\n", 400)
	text := "# Plan\n\n<details>\n<summary>Background</summary>\n\n## Closed\n\nWhy we do this.\n\n</details>\n\n## Goals\n\n" + long + "## Rollout\n\n" + long + "## Afterwards\n\n" + long
	var st *state.AppState
	var outline *DocumentOutline
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		outline = NewDocumentOutline(cx, st)
		st.OpenFiles.Set([]state.OpenFileTab{{Path: "plan.md", Content: text, Original: text}})
		st.OpenFileContent.Set(text)
		st.OpenFilePath.Set("plan.md")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{EditorSurface(cx, st, outline, true, nil)}}
	}, nsgotest.Size(900, 500), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), nsgotest.ViewPacing())
	app.WaitFor("id:editor-outline-rollout", 10*time.Second)
	reads := func(anchor string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return core.Untracked(st.Scope, outline.Current.Get) == anchor })
	}
	app.Scroll("id:editor-markdown-preview", 1000)
	reads("goals")
	app.Press("id:editor-outline-afterwards")
	atTop := func(text string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			h := app.Query("id:editor-markdown-text >> text:" + text)
			if len(h) == 0 {
				return false
			}
			y := h[0].WindowFrame().Origin.Y - app.Find("id:editor-markdown-preview").WindowFrame().Origin.Y
			return y > -2 && y < 2
		})
	}
	atTop("Afterwards")
	reads("afterwards")
	app.Scroll("id:editor-markdown-preview", -100000)
	reads("plan")
	app.Press("id:editor-outline-closed")
	app.Settle()
	if y := app.Find("id:editor-markdown-preview").Offset.Y; y != 0 {
		t.Errorf("a heading in closed details scrolled the document to %v", y)
	}
	app.Press("id:editor-outline-rollout")
	atTop("Rollout")
	app.Scroll("id:editor-markdown-preview", 1000)
	reads("rollout")
}
