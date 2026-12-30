//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A home without a daemon must not lend its commands to whichever daemon answers on the port it is configured with.
func TestChosenHomeNeverReachesAnotherDaemon(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", "")
	d := startCLIDaemon(t)
	home := filepath.Join(t.TempDir(), "idle")
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ListenAddr = d.Addr() }); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "--home", home, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("--home of an idle home: %v\n%s", err, out)
	}
	t.Setenv("KAJI_HOME", home)
	if out, err := runCLI(t, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("$KAJI_HOME of an idle home: %v\n%s", err, out)
	}
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", home)
	if out, err := runCLI(t, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("$PASEO_HOME of an idle home: %v\n%s", err, out)
	}
	// A daemon that crashed leaves its record, whose process ID and port others have now.
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: d.Addr(), ServerID: "crashed"}); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "--home", home, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("--home with the record of a crashed daemon: %v\n%s", err, out)
	}
}

// A command that defines its own --host hides the global one, and the daemon it names is then ignored.
func TestNoCommandHidesAGlobalFlag(t *testing.T) {
	root := newRootCmd()
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			sub.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if p := sub.CommandPath(); (p == "kaji tasks list" || p == "kaji tasks board") && f.Name == "host" {
					// They filter by the name of a host and hand an address on to the global flag, which TestCLITasks checks.
					return
				}
				if g := root.PersistentFlags().Lookup(f.Name); g != nil && g != f {
					t.Errorf("%s hides the global --%s", sub.CommandPath(), f.Name)
				}
			})
			walk(sub)
		}
	}
	walk(root)
}

func TestRelativeScheduleDirectory(t *testing.T) {
	d := startCLIDaemon(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	want, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "look around", "--every", "1h", "--provider", "claude", "--cwd", "sub")
	if sc.Cwd != want {
		t.Fatalf("cwd = %q, want %q", sc.Cwd, want)
	}
}

// A command that only asks a daemon, or reads what a home has, must not make a home: a mistyped --home would leave one behind.
func TestReadingCommandsMakeNoHome(t *testing.T) {
	for _, name := range []string{"KAJI_HOST", "KAJI_HOME", "PASEO_HOME"} {
		t.Setenv(name, "")
	}
	home := filepath.Join(t.TempDir(), "mistyped")
	for _, args := range [][]string{{"workspace", "ls"}, {"daemon", "status"}, {"daemon", "logs"}, {"daemon", "config", "get"}, {"daemon", "backup", "list"}, {"daemon", "export", filepath.Join(t.TempDir(), "out")}} {
		out, err := runCLI(t, append([]string{"--home", home}, args...)...)
		if err != nil && !strings.Contains(err.Error(), home) {
			t.Errorf("%s does not name the home: %v", strings.Join(args, " "), err)
		}
		if err == nil && args[1] != "status" {
			t.Errorf("%s of a home that is not there: %s", strings.Join(args, " "), out)
		}
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatalf("%s made the home (%v)", strings.Join(args, " "), err)
		}
	}
	if out, err := runCLI(t, "--home", home, "daemon", "config", "set", "keep_awake", "off"); err != nil || !config.Exists(home) {
		t.Fatalf("a setting for a new home: %v\n%s", err, out)
	}
}
