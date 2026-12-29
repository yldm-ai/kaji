package motion

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// A row that others can be dropped on keeps the line of a row on its own.
func TestPlainRowSeesThroughADropTarget(t *testing.T) {
	row := FormRow{Icon: lucide.ScrollText}
	_, want := plainRow(row)
	node, got := plainRow(dragdrop.Target{View: core.View{Children: []core.Node{row}}})
	if _, ok := node.(dragdrop.Target); !ok || got != want || got <= plainRowPad {
		t.Errorf("line of a dropped-on row starts at %v in a %T, on its own at %v", got, node, want)
	}
}

// A field stands at the end of its row like every other control, also when the row has a second line, and goes under the text where there is no room for both.
func TestFieldStandsAtTheEndOfItsRow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  core.Points
		beside bool
	}{{"wide", 720, true}, {"narrow", 360, false}} {
		t.Run(tc.name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				Flat.Provide(cx, func() bool { return true })
				return core.View{Style: core.Style{Width: core.Pt(tc.width)}, Children: []core.Node{FormSection{Children: []core.Node{
					FormRow{TestID: "row", Title: "Primary bot", Detail: "Answers when no other bot does", Control: Select[string]{TestID: "field", Value: func() string { return "a" }, Options: []ui.Option[string]{{Value: "a", Label: "Ada"}}}},
				}}}}
			}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
			field, words := app.Find("id:field").WindowFrame(), app.Find("text:Primary bot").WindowFrame()
			if beside := field.Origin.X > words.Origin.X; beside != tc.beside {
				t.Fatalf("the field is at %v, the words at %v", field, words)
			}
			if tc.beside && field.Size.Width != 200 || !tc.beside && field.Size.Width <= 200 {
				t.Errorf("the field is %v wide", field.Size.Width)
			}
			if end := field.Origin.X + field.Size.Width; end != app.Find("id:row").WindowFrame().Origin.X+app.Find("id:row").WindowFrame().Size.Width-plainRowPad {
				t.Errorf("the field ends at %v", end)
			}
		})
	}
}

// What a row says about its thing is words in the compact layout, not a capsule that reads as a button.
func TestStateIsPlainWords(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		Flat.Provide(cx, func() bool { return true })
		return State{TestID: "state", Text: "Connected"}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	if v := app.Find("id:state"); v.Style.BorderWidth != 0 || v.Style.Background != 0 {
		t.Errorf("a rim of %v on %v", v.Style.BorderWidth, v.Style.Background)
	}
	if !app.Exists("id:state >> text:Connected") {
		t.Error("the state does not say Connected")
	}
}

// The rows under a disclosure are rows of the section like the others: a line between each two and none beneath the last.
func TestRevealedRowsKeepTheLinesOfTheirSection(t *testing.T) {
	open := (*core.Signal[bool])(nil)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		Flat.Provide(cx, func() bool { return true })
		open = core.NewSignal(cx, false)
		row := func(id string) core.Node { return core.View{TestID: id, Style: core.Style{Height: core.Pt(40)}} }
		return core.View{Style: core.Style{Width: core.Pt(720)}, Children: []core.Node{FormSection{TestID: "section", Children: []core.Node{
			row("one"),
			Reveal{When: open.Get, Then: func(*core.Scope) core.Node { return core.Group{row("two"), row("three")} }},
		}}}}
	}, nsgotest.Size(1000, 800), nsgotest.Idiom(core.IdiomDesktop))
	height := func() core.Points { return app.Find("id:section").Bounds().Size.Height }
	if h := height(); h != 40 {
		t.Errorf("a single row of 40 points takes %v", h)
	}
	app.Post(func() { open.Set(true) })
	app.WaitFor("id:three", time.Second)
	app.Settle()
	if h := height(); h != 122 {
		t.Errorf("three rows and two lines take %v of 122 points", h)
	}
}
