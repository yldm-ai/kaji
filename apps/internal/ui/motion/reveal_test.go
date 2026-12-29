package motion

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// slides is a column whose content open changes, above a view that this pushes, beside a column that changes in the same moment.
func slides(t *testing.T, idiom core.Idiom, content func(cx *core.Scope, open func() bool) core.Node) (app *nsgotest.App, set func(bool)) {
	t.Helper()
	var open *core.Signal[bool]
	size := nsgotest.Size(1000, 800)
	if idiom == core.IdiomPhone {
		size = nsgotest.Size(390, 844)
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(180), Height: core.Pt(400), Gap: 4}, Children: []core.Node{
				content(cx, open.Get),
				core.View{TestID: "below", Style: core.Style{Height: core.Pt(20)}},
			}},
			core.View{Style: core.Style{Width: core.Pt(180), Height: core.Pt(400)}, Children: []core.Node{
				core.View{StyleFunc: func() core.Style {
					if open.Get() {
						return core.Style{Height: core.Pt(90)}
					}
					return core.Style{Height: core.Pt(10)}
				}},
				core.View{TestID: "unrelated", Style: core.Style{Height: core.Pt(20)}},
			}},
		}}
	}, nsgotest.ManualFrames(), size, nsgotest.Idiom(idiom))
	app.Settle()
	return app, func(on bool) { app.Post(func() { open.Set(on) }); app.Advance(0) }
}

// TestDisclosuresSlideOnlyWhatTheyPush opens and closes every kind of content that Kaji's screens reveal or fold, on a computer and on a phone. The view below slides both ways, what comes stands in its place and what leaves is gone at once, and a view that changes in the same moment elsewhere lands.
func TestDisclosuresSlideOnlyWhatTheyPush(t *testing.T) {
	box := func(id string, height core.Points) core.View {
		return core.View{TestID: id, Style: core.Style{Height: core.Pt(height)}}
	}
	reveal := func(then func(*core.Scope) core.Node) func(*core.Scope, func() bool) core.Node {
		return func(_ *core.Scope, open func() bool) core.Node { return Reveal{When: open, Then: then} }
	}
	for name, content := range map[string]func(cx *core.Scope, open func() bool) core.Node{
		"view": reveal(func(*core.Scope) core.Node { return box("content", 80) }),
		"view with a ref": reveal(func(*core.Scope) core.Node {
			v := box("content", 80)
			v.Ref = &core.Ref{}
			return v
		}),
		"text": reveal(func(*core.Scope) core.Node {
			return core.Text{TestID: "content", Content: "A line", Style: core.Style{FontSize: 13}}
		}),
		"scroll": reveal(func(*core.Scope) core.Node {
			return core.Scroll{TestID: "content", Style: core.Style{Height: core.Pt(80)}}
		}),
		"component": reveal(func(*core.Scope) core.Node {
			return Action{TestID: "content", Text: "Cancel", Variant: ui.ButtonGhost, OnPress: func() {}}
		}),
		"row":   reveal(func(*core.Scope) core.Node { return FormRow{TestID: "content", Title: "Model"} }),
		"group": reveal(func(*core.Scope) core.Node { return core.Group{box("content", 40), box("", 40)} }),
		"rows": reveal(func(*core.Scope) core.Node {
			return core.Each(func() []string { return []string{"content", "second"} }, func(id string) string { return id }, func(_ *core.Scope, id func() string, _ func() int) core.Node { return box(id(), 40) })
		}),
		"show in it": reveal(func(*core.Scope) core.Node {
			return core.Show{When: func() bool { return true }, Then: func(*core.Scope) core.Node { return box("content", 80) }}
		}),
		"fold": func(cx *core.Scope, open func() bool) core.Node {
			ref := &core.Ref{}
			Fold(cx, ref, open)
			return core.View{Ref: ref, Children: []core.Node{box("", 20), core.Show{When: open, Then: func(*core.Scope) core.Node { return box("content", 80) }}}}
		},
		"resized": func(cx *core.Scope, open func() bool) core.Node {
			ref := &core.Ref{}
			Fold(cx, ref, open)
			return core.View{Ref: ref, StyleFunc: func() core.Style {
				if open() {
					return core.Style{Height: core.Pt(100)}
				}
				return core.Style{Height: core.Pt(20)}
			}, Children: []core.Node{core.Show{When: open, Then: func(*core.Scope) core.Node { return box("content", 10) }}}}
		},
	} {
		for idiom, device := range map[core.Idiom]string{core.IdiomDesktop: "computer", core.IdiomPhone: "phone"} {
			t.Run(name+" on a "+device, func(t *testing.T) {
				app, set := slides(t, idiom, content)
				for _, open := range []bool{true, false} {
					was := app.Find("id:below").Frame
					set(open)
					if app.Exists("id:content") != open {
						t.Fatalf("open %v: the content is not what it should be", open)
					}
					if open {
						if v := app.Find("id:content"); v.ShownFrame != v.Frame {
							t.Errorf("the content opens at %v, laid out at %v", v.ShownFrame, v.Frame)
						}
					}
					if v := app.Find("id:unrelated"); v.ShownFrame != v.Frame {
						t.Errorf("open %v: an unrelated view shows at %v, laid out at %v", open, v.ShownFrame, v.Frame)
					}
					v := app.Find("id:below")
					if v.Frame == was || v.ShownFrame != was {
						t.Errorf("open %v: the view below starts at %v, was at %v and goes to %v", open, v.ShownFrame, was, v.Frame)
					}
					app.Advance(reflowDuration / 2)
					if at, from, to := app.Find("id:below").ShownFrame.Origin.Y, was.Origin.Y, v.Frame.Origin.Y; at <= min(from, to) || at >= max(from, to) {
						t.Errorf("open %v: halfway the view below shows at %v between %v and %v", open, at, from, to)
					}
					app.Advance(time.Second)
					if v := app.Find("id:below"); v.ShownFrame != v.Frame {
						t.Errorf("open %v: the view below ends at %v, laid out at %v", open, v.ShownFrame, v.Frame)
					}
				}
			})
		}
	}
}

// TestRevealSwapsItsBranches: the branch that goes and the one that comes push the same view.
func TestRevealSwapsItsBranches(t *testing.T) {
	height := func(h core.Points) func(*core.Scope) core.Node {
		return func(*core.Scope) core.Node { return core.View{Style: core.Style{Height: core.Pt(h)}} }
	}
	app, set := slides(t, core.IdiomDesktop, func(_ *core.Scope, open func() bool) core.Node {
		return Reveal{When: open, Then: height(100), Else: height(20)}
	})
	for _, open := range []bool{true, false} {
		was := app.Find("id:below").Frame
		set(open)
		if v := app.Find("id:below"); v.Frame == was || v.ShownFrame != was {
			t.Errorf("open %v: the view below starts at %v, was at %v and goes to %v", open, v.ShownFrame, was, v.Frame)
		}
		app.Advance(time.Second)
	}
}

// TestLeavingPageSlidesNothing closes a page that holds an open Reveal: what follows the page lands at once.
func TestLeavingPageSlidesNothing(t *testing.T) {
	app, set := slides(t, core.IdiomDesktop, func(_ *core.Scope, open func() bool) core.Node {
		return core.Show{When: open, Then: func(*core.Scope) core.Node {
			return core.Group{Reveal{When: func() bool { return true }, Then: func(*core.Scope) core.Node { return core.View{Style: core.Style{Height: core.Pt(80)}} }}}
		}}
	})
	for _, open := range []bool{true, false} {
		set(open)
		if v := app.Find("id:below"); v.ShownFrame != v.Frame {
			t.Errorf("open %v: the view after the page shows at %v, laid out at %v", open, v.ShownFrame, v.Frame)
		}
	}
}

// TestRevealLaysOutLikeShow compares the frames of what a Reveal shows with those of a Show in the same place: with In wherever the parent sizes or separates its content, and without it for a bar that keeps its height.
func TestRevealLaysOutLikeShow(t *testing.T) {
	box := func(id string, style core.Style) core.View { return core.View{TestID: id, Style: style} }
	tall := func(h core.Points) core.Style { return core.Style{Height: core.Pt(h)} }
	for name, c := range map[string]struct {
		alone  bool // without In
		parent func(*core.Ref, core.Node) core.Node
		then   func(*core.Scope) core.Node
	}{
		"rows in a gap": {false, func(ref *core.Ref, node core.Node) core.Node {
			return core.View{Ref: ref, Style: core.Style{Gap: 10}, Children: []core.Node{node, box("after", tall(40))}}
		}, func(*core.Scope) core.Node { return core.Group{box("", tall(20)), box("content", tall(20))} }},
		"grows in a row": {false, func(ref *core.Ref, node core.Node) core.Node {
			return core.View{Ref: ref, Style: core.Style{Direction: core.Row, Width: core.Pt(300)}, Children: []core.Node{node, box("after", core.Style{Width: core.Pt(40), Height: core.Pt(40)})}}
		}, func(*core.Scope) core.Node { return box("content", core.Style{FlexGrow: 1, Height: core.Pt(20)}) }},
		"rows of a section": {true, func(_ *core.Ref, node core.Node) core.Node {
			return FormSection{Children: []core.Node{node, box("after", tall(40))}}
		}, func(*core.Scope) core.Node { return core.Group{box("", tall(20)), box("content", tall(20))} }},
		"bar in a tight column": {true, func(_ *core.Ref, node core.Node) core.Node {
			return core.View{Style: tall(100), Children: []core.Node{node, core.View{TestID: "after", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{box("", tall(400))}}}}
		}, func(*core.Scope) core.Node {
			return core.View{TestID: "content", Style: core.Style{Padding: core.All(8), FlexShrink: core.NoShrink}, Children: []core.Node{box("", tall(20))}}
		}},
		"tabs in a tight column": {true, func(_ *core.Ref, node core.Node) core.Node {
			return core.View{Style: tall(100), Children: []core.Node{node, core.View{TestID: "after", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{box("", tall(400))}}}}
		}, func(*core.Scope) core.Node {
			return core.Scroll{TestID: "content", Horizontal: true, Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{box("", core.Style{Width: core.Pt(900), Height: core.Pt(30)})}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			frames := func(node func(in *core.Ref) core.Node) [2]core.Bounds {
				app := nsgotest.Start(t, func(*core.Scope) core.Node {
					in := &core.Ref{}
					return core.View{Children: []core.Node{c.parent(in, node(in))}}
				}, nsgotest.Size(600, 400), nsgotest.Idiom(core.IdiomDesktop))
				app.Settle()
				return [2]core.Bounds{app.Find("id:content").Frame, app.Find("id:after").Frame}
			}
			yes := func() bool { return true }
			got := frames(func(in *core.Ref) core.Node {
				if c.alone {
					in = nil
				}
				return Reveal{In: in, When: yes, Then: c.then}
			})
			if want := frames(func(*core.Ref) core.Node { return core.Show{When: yes, Then: c.then} }); got != want {
				t.Errorf("a Reveal lays out its content and what follows at %v, a Show at %v", got, want)
			}
		})
	}
}
