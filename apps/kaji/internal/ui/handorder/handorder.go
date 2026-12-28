// Package handorder lets the user put the rows of a list in order: by dragging one onto another's place, or with the entries of a menu, which also work with the keyboard and on a phone.
package handorder

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Row is one row of a list with an order.
type Row struct {
	// List tells the list from others: a row is dropped only within its own. It also starts the test IDs.
	List string
	// Key tells lists of one name apart, as the queues of two sessions.
	Key string
	ID  string
	// Text says what the row is. It follows the pointer during a drag.
	Text func() string
	// IDs are the rows in order (tracked).
	IDs func() []string
	// Disabled rows stay where they are (tracked).
	Disabled func() bool
	// Move puts the row id at the place of the row to.
	Move func(id, to string)
}

type drag struct{ list, key, id string }

func (r Row) disabled() bool { return r.Disabled != nil && r.Disabled() }

func (r Row) index() int { return slices.Index(r.IDs(), r.ID) }

// Drop makes view, the whole row, a place where another row of the list can be dropped.
func (r Row) Drop(cx *core.Scope, view core.View) core.Node {
	colors := ui.ColorsOf(cx)
	over := core.NewSignal(cx, false)
	style := view.StyleFunc
	view.StyleFunc = func() core.Style {
		var out core.Style
		if style != nil {
			out = style()
		}
		if over.Get() {
			out.Background = ui.Alpha(colors.Accent(), 0.14)
		}
		return out
	}
	return dragdrop.Target{
		Accept: func(data any) bool {
			from, ok := data.(drag)
			return ok && from.list == r.List && from.key == r.Key && from.id != r.ID && !r.disabled()
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if from, ok := e.Data.(drag); ok && !r.disabled() {
				r.Move(from.id, r.ID)
			}
		},
		View: view,
	}
}

// Drag makes view something to drag the row by. A short movement keeps the presses inside it.
func (r Row) Drag(view core.View) core.Node {
	if view.LabelFunc == nil {
		view.LabelFunc = r.Text
	}
	view.Disabled = r.disabled
	return dragdrop.Source{Data: func() any { return drag{r.List, r.Key, r.ID} }, View: view}
}

// Grip is the handle at a row, which opens the menu when it is pressed. With number it also shows the row's place. It is there once the list has two rows.
func (r Row) Grip(cx *core.Scope, label func() string, number bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return len(r.IDs()) > 1 }, Then: func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, false)
		face := []core.Node{theme.Icon(lucide.GripVertical, 13, colors.Muted)}
		width := core.Points(24)
		if number {
			width = 30
			face = append(face, theme.Textf(func() string { return strconv.Itoa(r.index() + 1) }, 11, ui.Medium, colors.Muted))
		}
		return r.Drag(core.View{
			TestID: r.List + "-grip-" + r.ID,
			Children: []core.Node{motion.Menu{
				TestID: r.List + "-order-" + r.ID,
				Open:   open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v && !r.disabled()) },
				LabelFunc: label,
				Placement: core.PlaceTop, Align: core.AlignStart,
				Face:     motion.MenuFace{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pt(26), MinWidth: core.Pt(width), CornerRadius: 5, Gap: 2}, Children: face},
				Children: r.Items(cx, func() { open.Set(false) }),
			}},
		})
	}}
}

// Menu opens the row's places on a right click, the menu key or a long press on trigger.
func (r Row) Menu(cx *core.Scope, style core.Style, trigger core.Node) core.Node {
	open := core.NewSignal(cx, false)
	return motion.ContextMenu{
		TestID: r.List + "-menu-" + r.ID, Style: style, Trigger: trigger,
		Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v && !r.disabled() && len(r.IDs()) > 1) },
		Children: r.Items(cx, func() { open.Set(false) }),
	}
}

// Items are the places to move the row to. Each closes its menu first.
func (r Row) Items(cx *core.Scope, close func()) []core.Node {
	move := func(id string, icon func() *core.SVG, label func(*core.Scope) string, to func() int) core.Node {
		return motion.MenuItem{TestID: r.List + "-" + id, Icon: icon, TextFunc: func() string { return label(cx) },
			Disabled: func() bool { return r.disabled() || to() < 0 || to() >= len(r.IDs()) || to() == r.index() },
			OnSelect: func() {
				close()
				if ids, i := r.IDs(), to(); !r.disabled() && i >= 0 && i < len(ids) {
					r.Move(r.ID, ids[i])
				}
			},
		}
	}
	return []core.Node{
		move("first", lucide.ArrowUpToLine, locales.QueueFirst, func() int { return 0 }),
		move("up", lucide.ArrowUp, locales.QueueUp, func() int { return r.index() - 1 }),
		move("down", lucide.ArrowDown, locales.QueueDown, func() int { return r.index() + 1 }),
		move("last", lucide.ArrowDownToLine, locales.QueueLast, func() int { return len(r.IDs()) - 1 }),
	}
}
