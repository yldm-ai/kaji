//go:build unix

package workflows

import "testing"

// A step without variables of its own gets no more of the daemon than one with them.
func TestAStepDoesNotGetThePasswordOfTheDaemon(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "opens-the-daemon")
	for _, env := range [][]string{nil, {"OWN=yes"}} {
		out, err := shellCommand(t.Context(), `printf '%s' "${KAJI_PASSWORD-none}"`, t.TempDir(), env).Output()
		if err != nil || string(out) != "none" {
			t.Errorf("with %v the step sees %q, %v", env, out, err)
		}
	}
}
