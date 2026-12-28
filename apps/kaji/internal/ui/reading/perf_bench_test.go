//go:build !js

package reading

import (
	"testing"

	"github.com/firede/limu"
	limudiagram "github.com/firede/limu/diagram"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestPass10ReadingParity(t *testing.T) {
	// 1. mermaidValid matches limu.Parse on valid, invalid, and cached repeated calls.
	cases := []string{
		"flowchart LR\n  A --> B\n  B --> C\n",
		"sequenceDiagram\n  Alice->>Bob: Hello\n  Bob-->>Alice: Hi\n",
		"flowchart LR\n  A --> --> B\n",
		"",
	}
	for _, src := range cases {
		_, err := limu.Parse(src, limudiagram.Options{})
		want := err == nil
		if got := mermaidValid(src); got != want {
			t.Errorf("mermaidValid(%q) first = %v, want %v", src, got, want)
		}
		if got := mermaidValid(src); got != want {
			t.Errorf("mermaidValid(%q) cached = %v, want %v", src, got, want)
		}
	}

	// 2. overlayStyle returns expected group metadata and touch positioning.
	for _, group := range []string{codeGroup, tableGroup, diagramGroup, "custom-group"} {
		st := overlayStyle(false, group)
		if st.GroupStyle == nil || st.GroupStyle.Name != group || st.GroupStyle.Hover == nil || st.GroupStyle.FocusWithin == nil {
			t.Errorf("overlayStyle(false, %q) = %+v", group, st)
		}
		stTouch := overlayStyle(true, group)
		if stTouch.GroupStyle != nil {
			t.Errorf("overlayStyle(true, %q) unexpectedly set GroupStyle", group)
		}
	}

	// 3. Diagram ThemeFunc returns identical theme and caches pointer across unchanged palette reads.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	d := Diagram(ui.ColorsOf(cx), "flowchart LR\n  A --> B\n")
	th1 := d.ThemeFunc()
	th2 := d.ThemeFunc()
	if th1 == nil || th1 != th2 {
		t.Fatalf("expected cached *diagram.Theme pointer across unchanged palette reads, got %p vs %p", th1, th2)
	}
}

func BenchmarkReadingTextSetup(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	const sample = "Here is code:\n```go\nfmt.Println(\"hi\")\n```\n"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tv := Text(cx, app, ui.TextView{Markdown: sample, Selectable: true})
		_ = tv.StyleOf(textview.PartCodeBlockHeader)
		_ = tv.StyleOf(textview.PartTableActions)
	}
}

func BenchmarkReadingMermaidValid(b *testing.B) {
	const validFlow = "flowchart LR\n  Client --> Gateway\n  Gateway --> Worker\n  Worker --> Storage\n"
	const invalidFlow = "flowchart LR\n  A --> --> B\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%2 == 0 {
			if !mermaidValid(validFlow) {
				b.Fatal("expected valid")
			}
		} else {
			if mermaidValid(invalidFlow) {
				b.Fatal("expected invalid")
			}
		}
	}
}

func BenchmarkReadingDiagramTheme(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	d := Diagram(ui.ColorsOf(cx), "flowchart LR\n  A --> B\n")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if d.ThemeFunc() == nil {
			b.Fatal("nil theme")
		}
	}
}
