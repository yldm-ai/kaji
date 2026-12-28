package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// LargeEditor opens a message box into a page to write a long message on. Return starts a line there, whatever it does otherwise. Escape makes the box small again, and so does sending.
type LargeEditor struct {
	open   *core.Signal[bool]
	manual *core.Signal[core.Points]
	// last is the draft as the user left it, so that a draft taken away to be sent can be told from one the user deletes to write another.
	last string
	// room is the height of the column the box closes at the bottom, nil where the page scrolls. rest is what else stands in the box's dock, and given the height the editor has in it while it is large.
	room  func() core.Points
	rest  *core.Signal[core.Points]
	given core.Points
}

// NewLargeEditor opens the box draft is written in. about names what the draft is for; another one starts with the small box.
func NewLargeEditor(cx *core.Scope, draft, about func() string) *LargeEditor {
	l := &LargeEditor{open: core.NewSignal(cx, false), rest: core.NewSignal(cx, core.Points(0)), manual: core.NewSignal(cx, core.Points(0))}
	cx.Effect(func() {
		text := draft()
		cx.Untrack(func() {
			if text == "" && l.last != "" {
				l.open.Set(false)
			}
			l.last = text
		})
	})
	cx.Effect(func() {
		about()
		cx.Untrack(func() {
			l.open.Set(false)
			l.manual.Set(0)
		})
	})
	return l
}

// Typed is the box's OnDraftChange, which passes the text on to change.
func (l *LargeEditor) Typed(change func(string)) func(string) {
	return func(text string) {
		l.last = text
		change(text)
	}
}

// In keeps the large box inside a column of the height room says, with what stands beside the editor in the dock Dock measures.
func (l *LargeEditor) In(room func() core.Points) { l.room = room }

// Dock is the OnLayout of the view at the column's bottom that holds the box.
func (l *LargeEditor) Dock(b core.Bounds) { l.rest.Set(max(0, b.Size.Height-l.given)) }

// columnTop is what a column keeps over the large box: its tabs or its header, and some of the conversation.
const columnTop = 80

// Height is the box's EditorHeight: most of the window, with room for what stands above and below it in a small one.
func (l *LargeEditor) Height(cx *core.Scope) func() core.Points {
	return func() core.Points {
		expanded := l.open.Get()
		if !expanded && l.manual.Get() == 0 {
			l.given = 0
			return 0
		}
		window := cx.Env().Window().Height
		most := window - 320
		if l.room != nil && l.room() > 0 {
			most = l.room() - columnTop - l.rest.Get()
		}
		if expanded {
			l.given = max(120, min(window*.6, most))
		} else {
			l.given = max(40, min(l.manual.Get(), window*.6, most))
		}
		return l.given
	}
}

// ResizeHandle sets a minimum height without changing Return or Escape. The composer can still grow with a multiline draft.
func (l *LargeEditor) ResizeHandle(cx *core.Scope, app *state.AppState, id string, editor *core.Ref) core.Node {
	if !app.Workbench() {
		return core.Group{}
	}
	return core.Show{When: func() bool { return !l.open.Get() }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		hover := core.NewSignal(cx, base.HandleIdle)
		var start core.Points
		resize := func(offset core.Points) { l.manual.Set(max(40, start-offset)) }
		return core.View{
			Style: core.Style{Height: core.Pt(14), FlexShrink: core.NoShrink, JustifyContent: core.JustifyCenter},
			Children: []core.Node{base.ResizeHandle{
				TestID: id, Axis: base.Vertical, Thickness: 14,
				OnDragStart: func() {
					b, _ := editor.Bounds()
					start = max(40, b.Size.Height)
				},
				OnDragMove: resize, OnDragEnd: resize,
				OnDoublePress: func() { l.manual.Set(0) },
				OnStateChange: hover.Set,
				ThumbStyle:    core.Style{Width: core.Pt(3), Height: core.Pt(34), CornerRadius: 1.5},
				ThumbStyleFunc: func() core.Style {
					color := ui.Alpha(colors.Text(), .18)
					if hover.Get() != base.HandleIdle {
						color = colors.Accent()
					}
					return core.Style{Background: color}
				},
			}},
		}
	}}
}

// ReturnKey is ReturnKey for a box that opens.
func (l *LargeEditor) ReturnKey(cx *core.Scope, app *state.AppState) func() core.SubmitBehavior {
	small := ReturnKey(cx, app)
	return func() core.SubmitBehavior {
		if l.open.Get() {
			return core.SubmitBehaviorNewline
		}
		return small()
	}
}

// Escape makes the box small again while its editor has the keyboard focus, as focused says. It goes after the box's other keys, whose Escape it takes; an open list of suggestions still takes it first.
func (l *LargeEditor) Escape(focused func() bool) core.Node {
	return core.Show{When: func() bool { return focused() && l.open.Get() }, Then: func(cx *core.Scope) core.Node {
		cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { l.open.Set(false) })
		return nil
	}}
}

// Button opens and closes the box and puts the caret back into its editor.
func (l *LargeEditor) Button(cx *core.Scope, testID string, editor *core.Ref) core.Node {
	return motion.IconButton{
		TestID: testID,
		Icon: func() *core.SVG {
			if l.open.Get() {
				return lucide.Minimize2()
			}
			return lucide.Maximize2()
		},
		Size:     26,
		IconSize: 14,
		LabelFunc: func() string {
			if l.open.Get() {
				return locales.ComposerSmall(cx)
			}
			return locales.ComposerLarge(cx)
		},
		OnPress: func() {
			l.open.Update(func(open bool) bool { return !open })
			editor.Focus()
		},
	}
}

// Expanded distinguishes the writing page from a manually resized input.
func (l *LargeEditor) Expanded() bool { return l.open.Get() }
