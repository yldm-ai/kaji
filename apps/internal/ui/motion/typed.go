package motion

import "github.com/nsgo-dev/nsgo/core"

// Typed is told of every field for longer text while it is shown, with a function that reports whether it has text that somebody typed there. The app does not restart into an update meanwhile. It is nil where nothing restarts by itself.
var Typed = core.NewKey[func(unsaved func() bool) (forget func())]("kaji.typed", nil)

// typed is the OnChange of in that also remembers that somebody typed. A field of one line is left out: most are searches and filters, which keep their text for as long as their page is open.
func (in Input) typed(cx *core.Scope) func(string) {
	tell := Typed.Use(cx)
	if tell == nil || !in.Multiline || in.Value == nil {
		return in.OnChange
	}
	typed, change := false, in.OnChange
	cx.Cleanup(tell(func() bool { return typed && in.Value() != "" }))
	return func(text string) {
		typed = true
		if change != nil {
			change(text)
		}
	}
}
