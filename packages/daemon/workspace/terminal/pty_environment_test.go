//go:build unix && !ios && !android

package terminal

import (
	"io"
	"strings"
	"testing"
)

func TestATerminalDoesNotGetThePasswordOfTheDaemon(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "opens-the-daemon")
	p, err := startPTY("/bin/sh", []string{"-c", `printf '<%s>' "${KAJI_PASSWORD-none}"`}, t.TempDir(), nil, 24, 80)
	if err != nil {
		t.Fatal(err)
	}
	// Linux ends the read of a closed terminal with an error.
	out, _ := io.ReadAll(p.RW)
	if p.Wait(); !strings.Contains(string(out), "<none>") {
		t.Fatalf("the terminal sees %q", out)
	}
}
