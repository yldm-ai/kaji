package workspace

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

type FindControls struct {
	ID          string
	Value       func() string
	OnChange    func(string)
	Placeholder func() string
	// At is where among how many matches the page stands, and None whether there is nothing to step through.
	At         func() string
	None       func() bool
	Prev, Next func()
	Close      func()
}

var FindBar = core.NewKey[func(FindControls) core.Node]("kaji.workspace.find", nil)

// QuoteBar draws the button that quotes what is selected in a file which is only read, for an app that puts it at the foot of the page. selected is whether something is, and quote cites it in the composer.
var QuoteBar = core.NewKey[func(selected func() bool, quote func()) core.Node]("kaji.workspace.quote", nil)

// Search the rendered document, including links and formatted spans, without exposing replace commands.
func markdownFind(cx *core.Scope, app *state.AppState) (*textview.Search, core.Node) {
	search := textview.NewSearch(cx)
	cx.Effect(func() {
		if app.PaneFindOpen.Get() {
			search.SetQuery(FindQuery(app))
			search.Open()
		} else {
			search.Close()
		}
	})
	at := func() string {
		if search.Query() == "" {
			return ""
		}
		return MatchAt(search.Selected(), search.Count())
	}
	return search, previewFindBar(cx, app, false, app.PaneFindOpen.Get, at, func() bool { return search.Count() == 0 }, search.Previous, search.Next)
}

func previewFindBar(cx *core.Scope, app *state.AppState, reading bool, open func() bool, at func() string, none func() bool, previous, next func()) core.Node {
	hide := func() { app.PaneFindOpen.Set(false) }
	return motion.Reveal{When: open, Then: func(cx *core.Scope) core.Node {
		controls := FindControls{ID: "editor-find", Value: app.PaneFindQuery.Get, OnChange: app.PaneFindQuery.Set, Placeholder: func() string { return locales.EditorFindPlaceholder(cx) }, At: at, None: none, Prev: previous, Next: next, Close: hide}
		if draw := FindBar.Use(cx); reading && draw != nil {
			return draw(controls)
		}
		return desktopFindBar(cx, controls, &core.Ref{})
	}}
}

// desktopFindBar draws a find bar for the mouse and the keyboard, which field gets as it opens.
func desktopFindBar(cx *core.Scope, c FindControls, field *core.Ref) core.Node {
	colors, bar := ui.ColorsOf(cx), &core.Ref{}
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways, FocusWithin: field}, c.Prev)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, c.Close)
	cx.Post(func() {
		field.Focus()
		field.SelectAll()
	})
	count := theme.Textf(c.At, 11.5, ui.Medium, colors.Muted)
	count.TestID = c.ID + "-count"
	return core.View{
		TestID: c.ID + "-bar",
		Ref:    bar,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			theme.Icon(lucide.Search, 13, colors.Muted),
			motion.Input{
				TestID:          c.ID + "-input",
				Ref:             field,
				Value:           c.Value,
				OnChange:        c.OnChange,
				OnSubmit:        func(string) { c.Next() },
				SubmitBehavior:  core.SubmitBehaviorSubmit,
				PlaceholderFunc: c.Placeholder,
				LabelFunc:       c.Placeholder,
				Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(26)},
			},
			count,
			motion.IconButton{TestID: c.ID + "-prev", Icon: lucide.ChevronUp, Size: 22, Disabled: c.None, LabelFunc: func() string { return locales.TerminalFindPrevious(cx) }, OnPress: c.Prev},
			motion.IconButton{TestID: c.ID + "-next", Icon: lucide.ChevronDown, Size: 22, Disabled: c.None, LabelFunc: func() string { return locales.TerminalFindNext(cx) }, OnPress: c.Next},
			motion.IconButton{TestID: c.ID + "-close", Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: c.Close},
		},
	}
}
