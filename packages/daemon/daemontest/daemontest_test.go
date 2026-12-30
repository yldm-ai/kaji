//go:build unix && !ios && !android

package daemontest

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

const roleEnv = "DAEMONTEST_ROLE"

// TestMain also plays a test process that starts a daemon, and that daemon.
func TestMain(m *testing.M) {
	EndWithTests()
	switch os.Getenv(roleEnv) {
	case "":
		os.Exit(m.Run())
	case "tests":
		daemon := exec.Command(os.Args[0])
		daemon.Env = append(os.Environ(), roleEnv+"="+os.Getenv("DAEMONTEST_DAEMON"))
		daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := daemon.Start(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println(daemon.Process.Pid)
	case "hangs":
		signal.Ignore(syscall.SIGTERM)
	}
	time.Sleep(time.Minute)
}

func TestADaemonEndsWithItsKilledTest(t *testing.T) {
	for daemon, within := range map[string]time.Duration{"daemon": 5 * time.Second, "hangs": closing + 5*time.Second} {
		t.Run(daemon, func(t *testing.T) {
			t.Parallel()
			tests := exec.Command(os.Args[0])
			// A test process of its own, not one that this process started.
			tests.Env = append(os.Environ(), processEnv+"=", roleEnv+"=tests", "DAEMONTEST_DAEMON="+daemon)
			out, err := tests.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := tests.Start(); err != nil {
				t.Fatal(err)
			}
			line, _ := bufio.NewReader(out).ReadString('\n')
			pid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Fatalf("the process of the tests said %q", line)
			}
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			time.Sleep(2 * look)
			if !control.ProcessAlive(pid) {
				t.Fatal("the daemon ended before its tests")
			}
			_ = tests.Process.Kill()
			_ = tests.Wait()
			for deadline := time.Now().Add(within); control.ProcessAlive(pid); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the daemon outlives its tests")
				}
			}
		})
	}
}
