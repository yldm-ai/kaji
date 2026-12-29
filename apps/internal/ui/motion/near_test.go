package motion

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestNearBuildsOnlyTheRowsNearTheScreen(t *testing.T) {
	type entry struct{ id, text string }
	var rows *core.Signal[[]entry]
	built := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		all := make([]entry, 500)
		for i := range all {
			all[i] = entry{fmt.Sprintf("r%03d", i), fmt.Sprintf("Row %03d", i)}
		}
		rows = core.NewSignalFunc(cx, all, func(a, b []entry) bool { return false })
		return core.Scroll{TestID: "page", Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.View{Style: core.Style{Height: core.Pt(120)}},
			Near[entry, string]{
				Items: rows.Get, Key: func(e entry) string { return e.id }, Equal: func(a, b entry) bool { return a == b }, Height: 40, Gap: 2, Lined: true,
				Row: func(cx *core.Scope, item func() entry) core.Node {
					built++
					return core.View{TestID: item().id, Style: core.Style{Height: core.Pt(56)}, Children: []core.Node{core.Text{ContentFunc: func() string { return item().text }}}}
				},
			},
			core.View{TestID: "end", Style: core.Style{Height: core.Pt(20)}},
		}}
	}, nsgotest.Size(390, 800))
	app.Settle()
	if built > 60 {
		t.Fatalf("%d of 500 rows were built for a page of 800 points", built)
	}
	app.WaitFor("id:r003 >> text:Row 003", 0)

	// A change reaches the row on screen without building it, or any other, again.
	was := built
	app.Post(func() {
		next := append([]entry(nil), rows.GetUntracked()...)
		next[3].text = "Renamed"
		rows.Set(next)
	})
	app.Settle()
	if app.WaitFor("id:r003 >> text:Renamed", 0); built != was {
		t.Fatalf("a new text built %d rows", built-was)
	}

	// A row above goes: what is under it moves up.
	app.Post(func() { rows.Set(rows.GetUntracked()[1:]) })
	app.Settle()
	if app.Exists("id:r000") || !app.Exists("id:r001") {
		t.Fatal("the first row did not go")
	}

	// The page is as long as its rows, so its end is reached, and the rows left behind are not kept.
	for range 4 {
		app.ScrollIntoView("id:end")
		app.Settle()
	}
	if !app.Exists("id:r499") || app.Exists("id:r100") {
		t.Fatal("the end does not show the last row alone")
	}
}
