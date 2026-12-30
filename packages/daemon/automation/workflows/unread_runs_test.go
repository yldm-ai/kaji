//go:build !js

package workflows

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

// A start that cannot read the unfinished runs says so once.
func TestUnreadRunsAreLogged(t *testing.T) {
	st := openStore(t)
	eng, _ := newTestEngine(t, st, nil)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	eng.RecoverStepRuns()
	eng.RecoverMachineRuns()
	eng.RecoverWaitingGates()
	if got := logged.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "the unfinished runs cannot be read") {
		t.Errorf("the log says %q", got)
	}
}
