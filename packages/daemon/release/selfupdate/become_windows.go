package selfupdate

import "errors"

// Supported is set where a process can replace its program.
const Supported = false

func Become(string, Handover) error {
	return errors.New("a process cannot replace its program on Windows")
}

func Inherit() (Handover, bool, error) { return Handover{}, false, nil }
