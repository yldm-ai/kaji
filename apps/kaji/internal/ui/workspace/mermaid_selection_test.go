//go:build !js

package workspace_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
)

const mermaidReplyMarkdown = `Before diagram.

` + "```mermaid" + `
flowchart LR
  subgraph API[API Gateway]
    A[Start] --> B{Choice}
    B -->|yes| C[Done]
  end
` + "```" + `

After diagram.`

func startReadingReply(t *testing.T, md string, sel *core.TextSelection) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{
			Style: core.Style{Width: core.Pt(760)},
			Children: []core.Node{
				reading.Text(cx, st, ui.TextView{
					TestID:          "assistant-message",
					Markdown:        md,
					Selectable:      true,
					OnTextSelection: func(s core.TextSelection) { *sel = s },
				}),
			},
		}
	}, nsgotest.Size(1000, 800), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	return app, st
}

func TestAssistantReplyMermaidSingleLabelSelectionAndCopy(t *testing.T) {
	var sel core.TextSelection
	app, _ := startReadingReply(t, mermaidReplyMarkdown, &sel)

	// Partial selection inside a single Mermaid node label.
	app.SelectTextRange("id:assistant-message", "text:Choice", 1, "text:Choice", 5)
	if sel.Text != "hoic" {
		t.Fatalf("partial label selection = %q, want %q", sel.Text, "hoic")
	}
	app.Key("mod+c")
	if app.Clipboard != "hoic" {
		t.Fatalf("partial label clipboard = %q, want %q", app.Clipboard, "hoic")
	}

	// Full selection of a single Mermaid node label must not copy fenced Mermaid source.
	app.SelectTextRange("id:assistant-message", "text:Choice", 0, "text:Choice", len("Choice"))
	if sel.Text != "Choice" {
		t.Fatalf("single label selection = %q, want %q", sel.Text, "Choice")
	}
	app.Key("mod+c")
	if app.Clipboard != "Choice" {
		t.Fatalf("single label clipboard = %q, want %q", app.Clipboard, "Choice")
	}
	for _, forbidden := range []string{"```mermaid", "flowchart LR", "-->"} {
		if strings.Contains(app.Clipboard, forbidden) {
			t.Errorf("copied label unexpectedly contained fenced source token %q: %q", forbidden, app.Clipboard)
		}
	}
}

func TestAssistantReplyMermaidCrossBoundarySelectionAndCopy(t *testing.T) {
	var sel core.TextSelection
	app, _ := startReadingReply(t, mermaidReplyMarkdown, &sel)

	// Select from surrounding prose before the Mermaid block through diagram labels to prose after it.
	app.SelectTextRange("id:assistant-message", "text:Before diagram.", 0, "text:After diagram.", len("After diagram."))
	wantOrder := []string{"Before diagram.", "API Gateway", "Start", "Choice", "yes", "Done", "After diagram."}
	prev := -1
	for _, want := range wantOrder {
		idx := strings.Index(sel.Text, want)
		if idx < 0 {
			t.Fatalf("cross-boundary selection %q missing %q", sel.Text, want)
		}
		if idx < prev {
			t.Errorf("cross-boundary reading order wrong for %q in %q", want, sel.Text)
		}
		prev = idx
	}
	for _, forbidden := range []string{"```mermaid", "flowchart LR", "-->"} {
		if strings.Contains(sel.Text, forbidden) {
			t.Errorf("cross-boundary selection unexpectedly contained fenced source token %q: %q", forbidden, sel.Text)
		}
	}
	app.Key("mod+c")
	if app.Clipboard != sel.Text {
		t.Fatalf("cross-boundary clipboard = %q, want %q", app.Clipboard, sel.Text)
	}

	// Partial selection crossing from surrounding prose into the first diagram label.
	app.SelectTextRange("id:assistant-message", "text:Before diagram.", 7, "text:Start", len("Start"))
	if !strings.Contains(sel.Text, "diagram.") || !strings.Contains(sel.Text, "Start") {
		t.Fatalf("prose-to-diagram partial selection = %q, want both %q and %q", sel.Text, "diagram.", "Start")
	}
}

func TestAssistantReplyMermaidExpandOpensSelectableViewer(t *testing.T) {
	var sel core.TextSelection
	app, st := startReadingReply(t, mermaidReplyMarkdown, &sel)

	app.Press("id:assistant-message >> id:diagram-expand")
	show := st.PictureShow.GetUntracked()
	if show == nil || len(show.Pictures) == 0 {
		t.Fatalf("diagram-expand did not open PictureShow")
	}
	pic := show.Pictures[0]
	if pic.Name != "Diagram" || pic.Draw == nil || pic.Copy == nil {
		t.Fatalf("opened picture = %+v, want Diagram with Draw and Copy", pic)
	}

	var viewerSel core.TextSelection
	viewer := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			TestID:          "viewer-area",
			Selectable:      true,
			OnTextSelection: func(s core.TextSelection) { viewerSel = s },
			Style:           core.Style{Width: core.Pt(760)},
			Children:        []core.Node{pic.Draw(cx)},
		}
	}, nsgotest.Size(1000, 800), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	viewer.Settle()

	viewer.SelectTextRange("id:viewer-area", "text:Done", 0, "text:Done", len("Done"))
	if viewerSel.Text != "Done" {
		t.Fatalf("viewer selection = %q, want %q", viewerSel.Text, "Done")
	}
	viewer.Key("mod+c")
	if viewer.Clipboard != "Done" {
		t.Fatalf("viewer clipboard = %q, want %q", viewer.Clipboard, "Done")
	}
}

func TestPhoneTextSelectableMermaidSelection(t *testing.T) {
	var sel core.TextSelection
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{
			TestID:          "phone-area",
			Selectable:      true,
			OnTextSelection: func(s core.TextSelection) { sel = s },
			Style:           core.Style{Width: core.Pt(360)},
			Children: []core.Node{
				review.PhoneText(cx, st, func() string { return mermaidReplyMarkdown }, false, true, nil),
			},
		}
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Locale: "en"}))
	app.Settle()

	app.SelectTextRange("id:phone-area", "text:Choice", 0, "text:Choice", len("Choice"))
	if sel.Text != "Choice" {
		t.Fatalf("phone single label selection = %q, want %q", sel.Text, "Choice")
	}
	app.Key("mod+c")
	if app.Clipboard != "Choice" {
		t.Fatalf("phone clipboard = %q, want %q", app.Clipboard, "Choice")
	}
}
