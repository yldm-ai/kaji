//go:build unix && !ios && !android

package rollout

import (
	"fmt"
	"os"
	"syscall"
)

// becomeWatch replaces the program of this process by the file program. It returns only an error.
func becomeWatch(program string, args []string) error {
	return fmt.Errorf("run %s: %w", program, syscall.Exec(program, args, append(os.Environ(), renewedEnv+"=1")))
}
