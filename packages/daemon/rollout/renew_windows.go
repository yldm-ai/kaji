package rollout

import "errors"

func becomeWatch(string, []string) error {
	return errors.New("a process cannot replace its program on Windows")
}
