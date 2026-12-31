package workspace

import (
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// toolDiffHeight is as high as an edit in the conversation gets before it scrolls.
	toolDiffHeight = 320
	toolDiffLine   = 18
)

// toolDiff shows an edit with its lines colored, without numbers, as it does not say where in the file they are.
func toolDiff(cx *core.Scope, app *state.AppState, detail func() *protocol.ToolCallDetail) core.Node {
	type editPair struct{ before, after string }
	edit := core.NewMemo(cx, func() editPair {
		b, a, _ := reviewdata.ToolEdit(detail())
		return editPair{before: b, after: a}
	})
	before := func() string { return edit.Get().before }
	after := func() string { return edit.Get().after }
	lang := core.NewMemo(cx, func() string {
		if d := detail(); d != nil {
			return DiffLanguageForPath(d.FilePath)
		}
		return ""
	}).Get
	return core.Scroll{
		TestID: "tool-diff",
		Style:  core.Style{Width: core.Pct(100), MaxHeight: core.Pt(toolDiffHeight)},
		Children: []core.Node{uidiff.View{
			OldValue: before, NewValue: after, LanguageFunc: lang,
			Unified: true, NoLineNumbers: true, SoftWrap: true, Selectable: true, Indicators: basediff.IndicatorClassic,
			FontFamily: app.CodeFamily(), FontSizeFunc: app.CodeFontSize, LineHeight: toolDiffLine,
			FitContent: true, Style: core.Style{Width: core.Pct(100)},
		}},
	}
}
