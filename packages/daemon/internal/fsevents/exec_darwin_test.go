package fsevents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
)

// execEnv names the folder that a copy of the test watches before it replaces itself.
const execEnv = "KAJI_TEST_FSEVENTS_EXEC"

func TestMain(m *testing.M) {
	if dir := os.Getenv(execEnv); dir != "" {
		watchAndExec(dir)
	}
	os.Exit(m.Run())
}

// watchAndExec is a daemon in small: it watches, is busy, and becomes another program.
func watchAndExec(dir string) {
	w, err := New()
	if err == nil {
		err = w.Add(dir)
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	go func() {
		for range w.Events {
		}
	}()
	busy, reports := time.Now().Add(3*time.Second), 0
	for range runtime.NumCPU() {
		go func() {
			for time.Now().Before(busy) {
				runtime.GC()
			}
		}()
	}
	for i := 0; time.Now().Before(busy); i++ {
		if os.WriteFile(filepath.Join(dir, fmt.Sprint(i%500)), nil, 0o600) == nil {
			reports++
		}
	}
	w.Close()
	fmt.Println(reports, "changes")
	fmt.Println(selfupdate.Exec("/bin/echo", []string{"echo", "replaced"}, nil))
	os.Exit(1)
}

// The daemon changes its version by replacing its own program. Go first waits until every thread got the signals it sent to them, and those to a thread that belongs to the system never arrive. macOS then waits until every other thread has ended, and the idle ones that FSEvents leaves behind do not run while the computer is busy.
func TestAProgramThatWatchedCanBeReplaced(t *testing.T) {
	if !Prompt() {
		t.Skip("FSEvents answers late on this computer")
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0])
		cmd.Env = append(os.Environ(), execEnv+"="+t.TempDir())
		out, err := cmd.CombinedOutput()
		cancel()
		t.Logf("%s", out)
		if err != nil {
			t.Fatalf("the program was not replaced: %v", err)
		}
	}
}
