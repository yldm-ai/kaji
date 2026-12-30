package daemontest

import (
	"fmt"
	"os"
	"testing"
)

// tempEnv names the directory of OwnTemp to all that the tests start.
const tempEnv = "TEST_TEMP_OF_ITS_OWN"

// OwnTemp gives the tests of this process, and what they start, a temporary directory of their own, which remove takes away with all that is in it. A daemon leaves the folder of a demo project for its user, and the file with the tools of an agent for a session that may go on, so both would stay for every run. The name is one that garbage collection takes, for the tests that are killed before they remove it. A copy of the test binary that a test starts, to play another program, stays in the directory of that test.
func OwnTemp() (remove func(), err error) {
	if os.Getenv(tempEnv) == os.TempDir() {
		return func() {}, nil
	}
	// Windows reads the other two.
	places := map[string][]string{os.TempDir(): {"TMPDIR", "TMP", "TEMP"}}
	// Go builds may have a place of their own, on another disk.
	if dir := os.Getenv("GOTMPDIR"); dir != "" {
		places[dir] = append(places[dir], "GOTMPDIR")
	}
	var made []string
	remove = func() {
		for _, dir := range made {
			_ = os.RemoveAll(dir)
		}
	}
	for place, names := range places {
		dir, err := os.MkdirTemp(place, "kaji-playtest-")
		if err != nil {
			remove()
			return nil, err
		}
		made = append(made, dir)
		for _, name := range names {
			if err := os.Setenv(name, dir); err != nil {
				remove()
				return nil, err
			}
		}
	}
	if err := os.Setenv(tempEnv, os.TempDir()); err != nil {
		remove()
		return nil, err
	}
	return remove, nil
}

// Run runs the tests with OwnTemp and returns the exit code.
func Run(m *testing.M) int {
	remove, err := OwnTemp()
	if err != nil {
		fmt.Fprintln(os.Stderr, "a temporary directory for the tests:", err)
		return 1
	}
	defer remove()
	return m.Run()
}
