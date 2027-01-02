package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// compactMemo reports whether the shell wants the denser presentation of this page.
func compactMemo(cx *core.Scope) *core.Memo[bool] {
	return core.NewMemo(cx, func() bool {
		layout := Pages.Use(cx)
		return layout != nil && layout.Compact(cx)
	})
}

// compactPadding is a screen's content inset on a compact layout, where the desktop's 24 points waste a phone's width.
func compactPadding(cx *core.Scope, compact *core.Memo[bool], wide core.Edges) func() core.Style {
	layout := Pages.Use(cx)
	return func() core.Style {
		if compact.Get() {
			s := core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: wide.Bottom, Left: 16}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}
			if layout.Width > 0 {
				s.Width, s.MaxWidth, s.AlignSelf = core.Pct(100), core.Pt(layout.Width), core.AlignCenter
			}
			return s
		}
		return core.Style{Padding: wide}
	}
}

// fieldWidth sizes a form row's input: its desktop width, or on a phone at most a little under half the window, so the row's title keeps room for one line. The sidebar takes its part of a narrow desktop window, so the input takes less there.
func fieldWidth(cx *core.Scope, width core.Points) func() core.Style {
	return func() core.Style {
		if w := cx.Env().Window().Width; w > 0 && w < theme.CompactBreakpoint {
			return core.Style{Width: core.Pt(min(width, w*0.45))}
		}
		if w := cx.Env().Window().Width; w > 0 {
			return core.Style{Width: core.Pt(min(width, w*0.3))}
		}
		return core.Style{Width: core.Pt(width)}
	}
}
