package motion

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Text counts from the first key until it is sent, or its form closes. What the form began with is kept elsewhere.
func TestTypedTextIsKnownWhileItsFormIsOpen(t *testing.T) {
	var unsaved func() bool
	var text *core.Signal[string]
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		text, open = core.NewSignal(cx, "as saved"), core.NewSignal(cx, true)
		Typed.Provide(cx, func(f func() bool) func() {
			unsaved = f
			return func() { unsaved = nil }
		})
		return core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
			return Input{TestID: "prompt", Multiline: true, Value: text.Get, OnChange: text.Set}
		}}
	})
	app.Settle()
	if unsaved == nil || unsaved() {
		t.Fatal("text that nobody typed counts")
	}
	app.Type("id:prompt", "and more")
	if !unsaved() {
		t.Error("typed text does not count")
	}
	app.Post(func() { text.Set("") })
	app.Settle()
	if unsaved() {
		t.Error("text that was sent counts")
	}
	app.Post(func() { open.Set(false) })
	app.Settle()
	if unsaved != nil {
		t.Error("the field of a closed form counts")
	}
}
