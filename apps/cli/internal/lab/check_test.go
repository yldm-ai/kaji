//go:build !windows

package lab

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A check may leave a server or another helper behind, which keeps the output open.
func TestCheckDoesNotWaitForWhatItsCommandLeft(t *testing.T) {
	start := time.Now()
	result, text := runCheck(exec.Command("sh", "-c", "sleep 20 & echo checked"))
	if waited := time.Since(start); waited > 15*time.Second {
		t.Errorf("the check waited %s", waited)
	}
	if result != "pass" || !strings.Contains(text, "checked") {
		t.Errorf("the check says %s: %q", result, text)
	}
	if result, text = runCheck(exec.Command("sh", "-c", "echo broken; exit 3")); result != "fail" || !strings.Contains(text, "broken") || !strings.Contains(text, "exit status 3") {
		t.Errorf("a failed check says %s: %q", result, text)
	}
}
