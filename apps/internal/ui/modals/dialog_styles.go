package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

func responsiveDialogStyle(cx *core.Scope, desktopWidth, maxWidth core.Length) func() core.Style {
	compact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
	return func() core.Style {
		if compact.Get() {
			return core.Style{Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
		}
		return core.Style{Width: desktopWidth, MaxWidth: maxWidth}
	}
}

func responsiveBodyStyle(cx *core.Scope, gap core.Points, desktopMin, desktopMax core.Length) func() core.Style {
	compact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
	return func() core.Style {
		if compact.Get() {
			return core.Style{Gap: gap, Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
		}
		st := core.Style{Gap: gap, Width: core.Pct(100), MinWidth: core.Pt(0)}
		if desktopMax != (core.Length{}) {
			st.MaxWidth = desktopMax
		}
		return st
	}
}

// clampedDesktopDialogStyle is maxWidth where the window has room for it. A closed dialog follows no window and keeps its last width, with which it fades out.
func clampedDesktopDialogStyle(cx *core.Scope, open func() bool, maxWidth core.Points) func() core.Style {
	var last core.Points
	width := core.NewMemo(cx, func() core.Points {
		if open != nil && !open() {
			return last
		}
		last = 0
		if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
			last = min(maxWidth, w-40)
		}
		return last
	})
	return func() core.Style {
		if w := width.Get(); w > 0 {
			return core.Style{Width: core.Pt(w)}
		}
		return core.Style{}
	}
}
