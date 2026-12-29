package motion

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// Near lists the rows of a page that scrolls and builds only those near the part on screen, for lists that can hold hundreds. It is core.EachFunc otherwise, except that a row loses what it keeps for itself, such as an open menu, once it is far away.
type Near[T any, K comparable] struct {
	// Items is read by every row on screen, so it returns a list made before, such as a field of a memo's value.
	Items func() []T
	Key   func(T) K
	// Equal is core.EachFunc's: a row stays as it is while it holds.
	Equal func(a, b T) bool
	// Height is what a row takes until it was on screen, and Gap the space between two.
	Height, Gap core.Points
	// Lined draws the hairline of a FormSection between rows without an icon, as the section only sees one child.
	Lined bool
	// Recycle reuses each list cell in place when its index changes instead of
	// wrapping it in a keyed core.EachFunc. Callers that enable Recycle must
	// read item() reactively (including TestIDFunc rather than static TestID)
	// and hold no per-key scope state.
	Recycle bool
	Row     func(cx *core.Scope, item func() T) core.Node
}

// Render implements core.Node.
func (n Near[T, K]) Render(*core.Scope) core.Node {
	list := core.List{
		Viewport: core.ListViewportParent, MaxCells: 12, EstimatedSize: n.Height, Gap: n.Gap,
		Count: func() int { return len(n.Items()) },
		Key:   func(i int) any { return n.Key(n.Items()[i]) },
		Row: func(cx *core.Scope, r core.ListRow) core.Node {
			if n.Recycle {
				item := core.NewMemoFunc(cx, func() T {
					if rows, i := n.Items(), r.Index(); i >= 0 && i < len(rows) {
						return rows[i]
					}
					var zero T
					return zero
				}, n.Equal).Get
				return n.Row(cx, item)
			}
			return core.EachFunc(func() []T {
				if rows, i := n.Items(), r.Index(); i < len(rows) {
					return rows[i : i+1]
				}
				return nil
			}, n.Key, n.Equal, func(cx *core.Scope, item func() T, _ func() int) core.Node { return n.Row(cx, item) })
		},
	}
	if n.Lined {
		list.Separator = func(cx *core.Scope) core.Node {
			margin := core.Edges{Left: plainRowPad}
			if plain(cx) {
				margin.Right = plainRowPad
			}
			return core.View{Style: core.Style{Height: core.Pt(1), Margin: margin}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Line)}
		}
	}
	return list
}
