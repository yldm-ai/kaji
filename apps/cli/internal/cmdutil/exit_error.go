//go:build !js

package cmdutil

import "fmt"

// ExitError ends kaji with the exit code of a command that it ran for the user. All there is to say was printed already.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("the command ended with exit code %d", e.Code) }
