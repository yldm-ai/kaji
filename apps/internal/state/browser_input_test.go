package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBrowserClickInput(t *testing.T) {
	plain := browserClickInput(10, 20, "left", false, nil)
	if plain != core.WebClick(10, 20) {
		t.Fatalf("a plain click is %+v, want a primary click", plain)
	}
	in := browserClickInput(10, 20, "right", true, []string{"Shift", "Meta", "Alt", "Control"})
	if in.Kind != core.WebInputClick || in.Button != core.MouseButtonRight || in.Clicks != 2 || in.Modifiers != (core.Modifiers{Shift: true, Platform: true, Alt: true, Control: true}) {
		t.Fatalf("a right double click with modifiers is %+v", in)
	}
	if got := browserClickInput(0, 0, "middle", false, nil).Button; got != core.MouseButtonMiddle {
		t.Fatalf("a middle click presses %v", got)
	}
}

func TestBrowserDragInputs(t *testing.T) {
	ins := browserDragInputs(0, 0, 100, 40)
	kinds := []core.WebInputKind{core.WebInputDown, core.WebInputMove, core.WebInputMove, core.WebInputUp}
	if len(ins) != len(kinds) {
		t.Fatalf("%d inputs, want %d", len(ins), len(kinds))
	}
	for i, in := range ins {
		if in.Kind != kinds[i] {
			t.Fatalf("input %d is kind %v, want %v", i, in.Kind, kinds[i])
		}
		if in.Kind == core.WebInputMove && in.Button != core.MouseButtonLeft {
			t.Fatalf("move %d does not hold the button: %+v", i, in)
		}
	}
	if ins[1].Point != (core.Point{X: 50, Y: 20}) || ins[3].Point != (core.Point{X: 100, Y: 40}) {
		t.Fatalf("the drag passes %v and ends at %v", ins[1].Point, ins[3].Point)
	}
}

// A page on an iPhone gets script events: its web view takes no input from the app, and sending one ended the app.
func TestPagesOnIOSGetNoTrustedInput(t *testing.T) {
	for os, want := range map[core.OS]bool{core.OSIOS: false, core.OSMacOS: true} {
		var gives bool
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			gives = givesWebInput(cx.Env(), core.WebClick(10, 20), core.WebText("a"), core.WebKey("Enter"))
			return nil
		}, nsgotest.Environment(core.Environment{OS: os, HasWebView: true, CanSendInput: true}))
		if gives != want {
			t.Errorf("%v gives a page the user's input: %v, want %v", os, gives, want)
		}
	}
}
