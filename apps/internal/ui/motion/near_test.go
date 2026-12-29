package motion

import (
	"bytes"
	"fmt"
	"log"
	"strings"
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

func TestNearRecyclesCellsWithTestIDFunc(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	type entry struct{ id, text string }
	var rows *core.Signal[[]entry]
	built := 0
	var pressed string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		all := make([]entry, 500)
		for i := range all {
			all[i] = entry{fmt.Sprintf("r%03d", i), fmt.Sprintf("Row %03d", i)}
		}
		rows = core.NewSignalFunc(cx, all, func(a, b []entry) bool { return false })
		return core.Scroll{TestID: "page", Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			Near[entry, string]{
				Items: rows.Get, Key: func(e entry) string { return e.id }, Equal: func(a, b entry) bool { return a == b }, Height: 48, Gap: 2, Recycle: true,
				Row: func(cx *core.Scope, item func() entry) core.Node {
					built++
					return Button{
						TestIDFunc: func() string { return item().id },
						LabelFunc:  func() string { return item().text },
						OnPress:    func(core.PressEvent) { pressed = core.Untracked(cx, item).id },
						Style:      core.Style{Height: core.Pt(48)},
						Children:   []core.Node{core.Text{ContentFunc: func() string { return item().text }}},
					}
				},
			},
			core.View{TestID: "end", Style: core.Style{Height: core.Pt(20)}},
		}}
	}, nsgotest.Size(390, 800))
	app.Settle()
	initialBuilt := built
	if initialBuilt == 0 || initialBuilt > 60 {
		t.Fatalf("%d of 500 rows were built initially", initialBuilt)
	}
	app.Press("id:r003")
	app.Settle()
	if pressed != "r003" {
		t.Fatalf("pressed %q, want r003", pressed)
	}

	// Remove the first row: existing cells update their TestIDFunc in place without rebuilding.
	app.Post(func() { rows.Set(rows.GetUntracked()[1:]) })
	app.Settle()
	if app.Exists("id:r000") || !app.Exists("id:r001") {
		t.Fatal("reactive TestIDFunc did not update after removing first row")
	}
	if built > initialBuilt {
		t.Fatalf("recycled Near rebuilt %d extra cells on mutation", built-initialBuilt)
	}

	// Scroll to the end: recycled cells update TestIDFunc and handlers for the new items with zero churn warnings.
	for range 4 {
		app.ScrollIntoView("id:end")
		app.Settle()
	}
	app.Press("id:r499")
	app.Settle()
	if pressed != "r499" {
		t.Fatalf("pressed %q after scroll, want r499", pressed)
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in recycled Near: %q", out)
	}
}
