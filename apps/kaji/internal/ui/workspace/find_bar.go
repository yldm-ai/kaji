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
