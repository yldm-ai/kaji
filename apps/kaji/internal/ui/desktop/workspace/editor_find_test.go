//go:build !js

package workspace

import (
	"strings"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // Link the on-device test host.
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// startEditor shows the editor pane with files open, the first one on screen.
func startEditor(t *testing.T, files ...state.OpenFileTab) (*nsgotest.App, *state.AppState) {
	t.Helper()
	return startEditorIn(t, false, files...)
}

func startEditorIn(t *testing.T, workbench bool, files ...state.OpenFileTab) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	opts := []nsgotest.Option{nsgotest.Size(1000, 420), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"})}
	if workbench && nsgotest.Target() == "" {
		opts = append(opts, nsgotest.ViewPacing())
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		if workbench {
			st.UseWorkbench()
		}
		for i := range files {
			files[i].Original = files[i].Content
		}
		st.OpenFiles.Set(files)
		st.SwitchOpenFile(files[0].Path)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{editorPane(cx, st)}}
	}, opts...)
	app.WaitFor("id:pane-editor", 5*time.Second)
	return app, st
}

func TestFindStepsThroughTheMatches(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "notes.txt", Content: "alpha\nbeta alpha\nALPHA gamma\n"})
	at := func(want string) {
		t.Helper()
		app.WaitFor("id:editor-find-bar >> text:"+want, 3*time.Second)
	}
	holds := func(want string) {
		t.Helper()
		if got := st.OpenFileContent.GetUntracked(); got != want {
			t.Fatalf("the file holds %q, want %q", got, want)
		}
	}
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", " alpha")
	at("1/3")
	app.Key("enter")
	at("2/3")
	app.Key("shift+enter")
	at("1/3")
	app.Key("shift+enter")
	at("3/3")
	app.Key("enter")
	at("1/3")
	if app.Exists("id:quote-selection") {
		t.Error("a match offers a quote although the user did not select it")
	}

	app.Press("id:editor-find-next")
	at("2/3")
	app.Type("id:editor-replace-input", "x")
	app.Press("id:editor-replace-one")
	at("2/2")
	holds("alpha\nbeta x\nALPHA gamma\n")
	app.Press("id:editor-find-prev")
	at("1/2")
	app.Press("id:editor-replace-all")
	at("0/0")
	holds("x\nbeta x\nx gamma\n")

	app.Focus("id:editor-find-input")
	app.Key("escape")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	// The editor has the keyboard again, and one undo takes all of them back.
	app.Key("mod+z")
	app.Settle()
	holds("alpha\nbeta x\nALPHA gamma\n")
}

func TestFindStartsWithTheSelection(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "notes.txt", Content: "one two\ntwo one\n"})
	app.Focus("id:code-editor")
	app.Key("down")
	for range 3 {
		app.Key("shift+right")
	}
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar >> text:2/2", 3*time.Second)
	if got := st.PaneFindQuery.GetUntracked(); got != "two" {
		t.Errorf("finds %q, want the selected text", got)
	}
}

func TestDesktopFindInMarkdown(t *testing.T) {
	app, _ := startEditorIn(t, true, state.OpenFileTab{Path: "plan.md", Content: "# Release notes\n\nCheck the **build**.\n\n" + strings.Repeat("Read on.\n\n", 90) + "Publish the build.\n"})
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
	app.Settle()
	app.Screenshot("editor/markdown-preview")
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-input", 3*time.Second)
	app.Type("id:editor-find-input", "build")
	app.WaitFor("id:editor-find-bar >> text:1/2", 3*time.Second)
	app.Press("id:editor-find-next")
	app.WaitFor("id:editor-find-bar >> text:2/2", 3*time.Second)
	app.Settle()
	app.Screenshot("editor/last-match")
	if preview := app.Find("id:editor-markdown-preview"); preview.Offset.Y <= preview.WindowFrame().Size.Height {
		t.Error("the last match is still below the viewport")
	}
	app.Press("id:editor-find-prev")
	app.WaitFor("id:editor-find-bar >> text:1/2", 3*time.Second)
	app.Settle()
	if preview := app.Find("id:editor-markdown-preview"); preview.Offset.Y >= preview.WindowFrame().Size.Height {
		t.Error("the first match was not revealed again")
	}
	app.Screenshot("editor/markdown-find")
	app.Focus("id:editor-find-input")
	app.Key("escape")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	app.Find("id:editor-markdown-preview")
}

func TestPreviewsHaveNoFindBar(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "plan.md", Content: "# Plan\n\nPlan the plan.\n"})
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
	app.Post(func() { st.PaneFindOpen.Set(true) })
	app.Settle()
	if app.Exists("id:editor-find-bar") {
		t.Fatal("a preview offers a search it does not show")
	}
	app.Press("id:editor-view-source")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
}

func TestEditingKeepsWindowsLineEndings(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "notes.txt", Content: "one\r\ntwo\r\n"})
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-bar", 3*time.Second)
	app.Type("id:editor-find-input", "two")
	app.WaitFor("id:editor-find-bar >> text:/1$/", 3*time.Second)
	app.Type("id:editor-replace-input", "three")
	app.Press("id:editor-replace-one")
	app.WaitUntil(3*time.Second, func() bool { return strings.Contains(st.OpenFileContent.GetUntracked(), "three") })
	if got := st.OpenFileContent.GetUntracked(); got != "one\r\nthree\r\n" {
		t.Errorf("the file holds %q", got)
	}
}

func TestEmptiedFileKeepsWindowsLineEndings(t *testing.T) {
	app, st := startEditor(t, state.OpenFileTab{Path: "notes.txt", Content: "one\r\ntwo\r\n"})
	app.WaitFor("id:code-editor >> text:one", 3*time.Second)
	app.Focus("id:code-editor")
	app.Key("cmd+a")
	app.Key("backspace")
	app.WaitUntil(3*time.Second, func() bool { return st.OpenFileContent.GetUntracked() == "" })
	app.Key("cmd+z")
	app.WaitUntil(3*time.Second, func() bool { return st.OpenFileContent.GetUntracked() != "" })
	if got := st.OpenFileContent.GetUntracked(); got != "one\r\ntwo\r\n" {
		t.Errorf("the file holds %q after the text was taken away and put back", got)
	}
}
