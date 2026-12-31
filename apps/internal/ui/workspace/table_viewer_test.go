package workspace

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"
	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/content/delimited"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

func TestTableColumns(t *testing.T) {
	cols := tableColumns(delimited.Parse("id,name,,note\n1,Tea,,"+strings.Repeat("long ", 40)+"\n2,4,,\n", false))
	if len(cols) != 4 {
		t.Fatalf("%d columns, want 4", len(cols))
	}
	if cols[0].Align != datatable.AlignEndColumn || cols[1].Align != datatable.AlignStartColumn || cols[2].Align != datatable.AlignStartColumn {
		t.Errorf("alignments %v, %v, %v: only a column of numbers stands at the right", cols[0].Align, cols[1].Align, cols[2].Align)
	}
	if cols[1].Title != "name" || cols[2].Title != "" || cols[2].Key != "C" {
		t.Errorf("titles %q, %q, key %q", cols[1].Title, cols[2].Title, cols[2].Key)
	}
	if cols[3].Width <= cols[1].Width || cols[3].Width > 400 {
		t.Errorf("widths %v and %v", cols[1].Width, cols[3].Width)
	}
}

// A search match is a line and a column of the text; the table selects the cell it is in.
func TestTableSelectsASearchMatch(t *testing.T) {
	const text = "\ufeffname;note\nTea;\"grün 🍵\nund stark\"\nJam;plum\n"
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.OpenFiles.Set([]state.OpenFileTab{{Path: "list.csv", Content: text, Original: text}})
		st.OpenFileContent.Set(text)
		st.OpenFilePath.Set("list.csv")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{EditorSurface(cx, st, NewDocumentOutline(cx, st), true, nil)}}
	}, nsgotest.Size(700, 400), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:editor-table-preview >> text:Tea", 5*time.Second)
	for _, c := range []struct {
		line, column int
		want         string
	}{{2, 0, "Tea"}, {2, 11, "grün 🍵\nund stark"}, {3, 4, "grün 🍵\nund stark"}, {4, 4, "plum"}, {4, 1, "Jam"}} {
		app.Post(func() {
			st.EditorReveal.Set(state.EditorReveal{Path: "list.csv", Line: c.line, Column: c.column, Length: 1})
		})
		app.WaitUntil(5*time.Second, func() bool { return st.EditorReveal.GetUntracked().Path == "" })
		app.Settle()
		app.Focus("id:editor-table-preview")
		app.Key("mod+c")
		if app.Clipboard != c.want {
			t.Errorf("line %d, column %d selects %q, want %q", c.line, c.column, app.Clipboard, c.want)
		}
	}
}

// A small file can have a line of very many cells, whose columns together must not take many times the memory of the file.
func TestAWideTableTakesLittleMemory(t *testing.T) {
	table := delimited.Parse(strings.Repeat(",", 59999)+"\n1,2\n", false)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cols := tableColumns(table)
	runtime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 40 {
		t.Errorf("%d columns of a table with %d took %d MB", len(cols), table.Columns, mb)
	}
}

// A table with more columns than are shown says so, and a search match in one of the others shows in the source.
func TestAWideTableSaysWhatItLeavesOut(t *testing.T) {
	const wide, narrow = "wide.csv", "narrow.csv"
	content := map[string]string{wide: "first" + strings.Repeat(",", 9998) + ",last\n1,2\n", narrow: "a,b\n1,2\n"}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.OpenFiles.Set([]state.OpenFileTab{{Path: wide, Content: content[wide], Original: content[wide]}, {Path: narrow, Content: content[narrow], Original: content[narrow]}})
		st.OpenFileContent.Set(content[wide])
		st.OpenFilePath.Set(wide)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{EditorSurface(cx, st, NewDocumentOutline(cx, st), true, nil)}}
	}, nsgotest.Size(700, 400), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:editor-table-preview >> text:first", 5*time.Second)
	app.WaitFor("id:editor-table-cut", 3*time.Second)
	if got := app.Find("id:editor-table-cut").Text; !strings.Contains(got, "2000") || !strings.Contains(got, "10000") {
		t.Errorf("the table of 10000 columns says %q", got)
	}
	reveal := func(column int) {
		app.Post(func() {
			st.EditorReveal.Set(state.EditorReveal{Path: wide, Line: 1, Column: column, Length: 4})
		})
		app.WaitUntil(5*time.Second, func() bool { return st.EditorReveal.GetUntracked().Path == "" })
		app.Settle()
	}
	reveal(0)
	if !app.Exists("id:editor-table-preview") {
		t.Fatal("a match in a column that is shown left the table")
	}
	reveal(strings.Index(content[wide], "last"))
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Focus("id:code-editor")
	app.Key("mod+c")
	if app.Clipboard != "last" {
		t.Errorf("the match in a column that is not shown selects %q in the source", app.Clipboard)
	}
	app.Post(func() {
		st.OpenFileContent.Set(content[narrow])
		st.OpenFilePath.Set(narrow)
	})
	app.WaitFor("id:editor-table-preview", 3*time.Second)
	app.Settle()
	if app.Exists("id:editor-table-cut") {
		t.Error("a table with two columns says that it leaves some out")
	}
}

func TestCellDisplayWidthAgreesWithRunewidth(t *testing.T) {
	// cellDisplayWidth parity vs runewidth.StringWidth.
	for _, s := range []string{"", "regular-ascii 123", "tab\there", "日本語", "café", "emoji 🚀"} {
		if got, want := CellDisplayWidth(s), runewidth.StringWidth(s); got != want {
			t.Errorf("cellDisplayWidth(%q) = %d, want %d", s, got, want)
		}
	}
}
