package workspace

import "github.com/nsgo-dev/nsgo/core"

type FindControls struct {
	ID          string
	Value       func() string
	OnChange    func(string)
	Placeholder func() string
	// At is where among how many matches the page stands, and None whether there is nothing to step through.
	At         func() string
	None       func() bool
	Prev, Next func()
	Close      func()
}

var FindBar = core.NewKey[func(FindControls) core.Node]("kaji.workspace.find", nil)

// QuoteBar draws the button that quotes what is selected in a file which is only read, for an app that puts it at the foot of the page. selected is whether something is, and quote cites it in the composer.
var QuoteBar = core.NewKey[func(selected func() bool, quote func()) core.Node]("kaji.workspace.quote", nil)
