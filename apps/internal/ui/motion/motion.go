// Package motion coordinates Kaji's transitions on NSGo's display clock.
package motion

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	feedbackDuration = 110 * time.Millisecond
	swapDuration     = 180 * time.Millisecond
	reflowDuration   = 210 * time.Millisecond
)

// Track only the signals that identify the surface, never its changing contents. Skip the first render.
func onChange(cx *core.Scope, track, play func()) {
	mounted := false
	cx.Effect(func() {
		track()
		if mounted && !ui.ReduceMotion(cx) {
			cx.Untrack(play)
		}
		mounted = true
	})
}

// Swap brings in the new content on a stable host. The old tree can release its focus, subscriptions and native views immediately.
func Swap(cx *core.Scope, track func()) *core.AnimatedStyle {
	progress := core.NewAnimatedValue(cx, 1)
	// A new selection replaces the content immediately. Keep the running animation owned by a separate effect so a burst of selections shares one timeline.
	entering := core.NewSignal(cx, false)
	onChange(cx, track, func() { entering.Set(true) })
	cx.Effect(func() {
		if !entering.Get() {
			return
		}
		if cx.Env().ReduceMotion() {
			progress.Set(1)
			entering.Set(false)
			return
		}
		progress.Set(0)
		cx.StartAnimation(core.Timing(progress, 1, core.TimingConfig{
			Duration: swapDuration, Easing: core.BezierEasing(core.EaseOut),
		}), func(bool) { entering.Set(false) })
	})
	return &core.AnimatedStyle{
		Opacity:    core.Interpolate(progress, core.Interpolation{Input: []float64{0, 1}, Output: []float64{0.72, 1}}),
		TranslateY: core.Interpolate(progress, core.Interpolation{Input: []float64{0, 1}, Output: []float64{5, 0}}),
	}
}

// Reflow animates layout changes in ref and what they push or resize around it. Every other change of the same moment lands at once, so ref belongs to the smallest container that stays and holds what comes, goes or takes another size. Move surviving views only, since a disclosure can change in the same commit as navigation and a deletion transition would retain the previous screen over the new one.
func Reflow(cx *core.Scope, ref *core.Ref, track func()) {
	onChange(cx, track, func() {
		if ref == nil {
			return
		}
		ref.AnimateLayout(core.LayoutAnimation{
			Update: &core.LayoutTransition{Curve: core.LayoutEaseInEaseOut, Duration: reflowDuration},
		})
	})
}

// Fold is Reflow for a container that open folds and unfolds, where a Reveal does not fit: a list of rows, or a view that takes another size itself.
func Fold(cx *core.Scope, ref *core.Ref, open func() bool) {
	unfolded := core.NewMemo(cx, open)
	Reflow(cx, ref, func() { unfolded.Get() })
}

// Reveal is a Show for inline disclosures. Only a change of visibility moves its siblings.
//
// Without In it builds a view of its own around the disclosure. That view cuts the disclosure off from what sizes and separates the other children: a disclosure that grows, scrolls, has a share of the width, or is several rows needs In.
type Reveal struct {
	When       func() bool
	Then, Else func(cx *core.Scope) core.Node
	// In is the view that holds the disclosure, whose layout moves instead.
	In *core.Ref
}

func (r Reveal) show() core.Show { return core.Show{When: r.When, Then: r.Then, Else: r.Else} }

func (r Reveal) Render(cx *core.Scope) core.Node {
	visible := core.NewMemo(cx, r.When)
	r.When = visible.Get
	if r.In != nil {
		Reflow(cx, r.In, func() { visible.Get() })
		return r.show()
	}
	ref := new(core.Ref)
	Reflow(cx, ref, func() { visible.Get() })
	return core.View{
		Ref: ref,
		StyleFunc: func() core.Style {
			if !visible.Get() && r.Else == nil {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
		Children: []core.Node{r.show()},
	}
}
