//go:build !js

package review_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/review"
	"github.com/yldm-ai/kaji/apps/internal/state"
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
