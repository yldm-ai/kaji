package appupdate

import "errors"

// Supported is false, as Kaji ships nothing for Windows.
const Supported = false

var errUnsupported = errors.New("updates are watched only on macOS")

func copyTree(string, string) error         { return errUnsupported }
func startDetached(string, ...string) error { return errUnsupported }

type system struct{}

func (system) alive(int) bool              { return false }
func (system) verify(string, string) error { return errUnsupported }
func (system) end(string)                  {}
func (system) open(string) error           { return errUnsupported }
