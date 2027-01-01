//go:build unix && !ios && !android

package daemoncmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

const forwardHelperEnv = "FORWARD_TEST_HELPER_VERSION"

// forwardRoot has the shape of the real command tree.
func forwardRoot() *cobra.Command {
	root := &cobra.Command{Use: "kaji"}
	root.PersistentFlags().String("home", "", "")
	root.PersistentFlags().Bool("json", false, "")
	group := func(name string, subs ...*cobra.Command) *cobra.Command {
		c := &cobra.Command{Use: name}
		c.AddCommand(subs...)
		return c
	}
	root.AddCommand(
		group("run"), group("_pty-worker"),
		group("daemon", group("run"), group("rehearse"), group("status"), group("service", group("install"))),
		group("rollout", group("apply"), group("status")),
	)
	return root
}

// runForwardHelper stands in for an installed release CLI of the given version.
func runForwardHelper(version string, args []string) int {
	server.Version, server.Channel = version, server.ChannelRelease
	ForwardToDaemonBuild(forwardRoot(), args)
	if len(args) > 0 && args[0] == "control" {
		// It runs for a while, and looks for a newer build when its input ends.
		fmt.Println("started")
		_, _ = io.Copy(io.Discard, os.Stdin)
		fmt.Println(NewerDaemonBuild(args))
		return 0
	}
	fmt.Printf("self %s no-forward=%q\n", version, os.Getenv(NoForwardEnv))
	return 0
}

// selectBuild selects a stand-in for the build an update installed, which prints how it was called and exits with 7.
func selectBuild(t *testing.T, home, version, repo string) devrelease.DaemonTarget {
	t.Helper()
	bin := filepath.Join(home, "daemon-builds", "versions", "v"+version, "kaji-cli")
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"build "+version+" no-forward=$KAJI_NO_FORWARD: $*\"\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum, err := devrelease.Digest(bin)
	if err != nil {
		t.Fatal(err)
	}
	target := devrelease.DaemonTarget{Binary: bin, SHA256: sum, Version: version, Repo: repo}
	if _, err := devrelease.SelectDaemon(home, target); err != nil {
		t.Fatal(err)
	}
	return target
}

// runningDaemon makes home look like a daemon of the build with the hash sum serves it.
func runningDaemon(t *testing.T, home, sum string) {
	t.Helper()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := mgr.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lock.Release)
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), BuildSHA256: sum}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandsRunInTheDaemonsBuild(t *testing.T) {
	const own = "0.2.0.128"
	for _, tt := range []struct {
		name, channel, selected, repo string
		// daemon is the running daemon: "" for none, "selected" or "other".
		daemon string
		broken bool
		want   bool
	}{
		{name: "updated daemon", selected: "0.2.0.164", daemon: "selected", want: true},
		{name: "rolled-out daemon", selected: "0.2.0.164-dev.1", repo: rollout.Repo, daemon: "selected", want: true},
		{name: "no daemon", selected: "0.2.0.164", want: true},
		{name: "no daemon and a damaged build", selected: "0.2.0.164", broken: true},
		{name: "daemon that has not switched yet", selected: "0.2.0.164", daemon: "other"},
		{name: "daemon as old as the CLI", selected: own, daemon: "selected"},
		{name: "older daemon", selected: "0.2.0.100", daemon: "selected"},
		{name: "pinned by hand", selected: "0.2.0.164", repo: "/a/checkout", daemon: "selected"},
		{name: "development CLI", channel: server.ChannelDev, selected: "0.2.0.164", daemon: "selected"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			version, channel := server.Version, server.Channel
			t.Cleanup(func() { server.Version, server.Channel = version, channel })
			server.Version, server.Channel = own, server.ChannelRelease
			if tt.channel != "" {
				server.Channel = tt.channel
			}
			if tt.repo == "" {
				tt.repo = backendrelease.Repository
			}
			home := t.TempDir()
			target := selectBuild(t, home, tt.selected, tt.repo)
			if tt.broken {
				if err := os.WriteFile(target.Binary, []byte("cut off"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			switch tt.daemon {
			case "selected":
				runningDaemon(t, home, target.SHA256)
			case "other":
				runningDaemon(t, home, "0123")
			}
			want := ""
			if tt.want {
				want = target.Binary
			}
			if got := daemonBuildBinary(home); got != want {
				t.Errorf("binary = %q, want %q", got, want)
			}
		})
	}
}

// A command that runs for days learns of the build that the running daemon updated itself to, and of none while no daemon runs.
func TestNewerDaemonBuildNeedsARunningDaemon(t *testing.T) {
	version, channel := server.Version, server.Channel
	t.Cleanup(func() { server.Version, server.Channel = version, channel })
	server.Version, server.Channel = "0.2.0.128", server.ChannelRelease
	home := t.TempDir()
	args := []string{"control", "follow", "--file", "x", "--home", home}
	target := selectBuild(t, home, "0.2.0.164", backendrelease.Repository)
	if got := NewerDaemonBuild(args); got != "" {
		t.Errorf("without a daemon: %q", got)
	}
	runningDaemon(t, home, target.SHA256)
	if got := NewerDaemonBuild(args); got != target.Binary {
		t.Errorf("binary = %q, want %q", got, target.Binary)
	}
}

// The kaji command is a link that the daemon points at its own build when it takes over, so it does not say what a process runs that was started through it before.
func TestNewerDaemonBuildBehindTheKajiCommand(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home, link := t.TempDir(), filepath.Join(t.TempDir(), "kaji")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), link, "control", "follow", "--home", home)
	cmd.Env = append(os.Environ(), forwardHelperEnv+"=0.2.0.128")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	said := bufio.NewReader(out)
	if line, err := said.ReadString('\n'); line != "started\n" {
		t.Fatalf("%q, %v", line, err)
	}
	target := selectBuild(t, home, "0.2.0.164", backendrelease.Repository)
	runningDaemon(t, home, target.SHA256)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target.Binary, link); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	got, err := said.ReadString('\n')
	if got != target.Binary+"\n" {
		t.Errorf("binary = %q, %v, want %q", got, err, target.Binary)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestForwardedCommandLines(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--home", "/h"}, false},
		{[]string{"--help"}, true},
		{[]string{"--version"}, true},
		{[]string{"--flag-of-a-newer-build"}, true},
		{[]string{"daemon", "status"}, true},
		{[]string{"run", "daemon run"}, true},
		{[]string{"command-of-a-newer-build", "--flag"}, true},
		{[]string{"rollout", "status"}, true},
		{[]string{"daemon", "rehearse", "--home", "x"}, false},
		{[]string{"--home", "/h", "--json", "daemon", "run"}, false},
		{[]string{"daemon", "service", "install", "--listen", "127.0.0.1:0"}, false},
		{[]string{"rollout", "apply"}, false},
		{[]string{"_pty-worker"}, false},
	} {
		if got := forwards(forwardRoot(), tt.args); got != tt.want {
			t.Errorf("forwards(%q) = %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestHomeFlagBeforeParsing(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"ls"}, ""},
		{[]string{"--home", "/h", "ls"}, "/h"},
		{[]string{"ls", "--unknown", "--home=/h", "-h"}, "/h"},
		{[]string{"run", "-o", "json", "--home", "/h"}, "/h"},
		{[]string{"plugin", "run", "x", "--", "--home", "/h"}, ""},
	} {
		if got := homeFlag(tt.args); got != tt.want {
			t.Errorf("homeFlag(%q) = %q, want %q", tt.args, got, tt.want)
		}
	}
}

// The installed CLI is replaced by the daemon's build, which gets the same arguments and whose exit code counts.
func TestOldCLIBecomesTheDaemonsBuild(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	target := selectBuild(t, home, "0.2.0.164", backendrelease.Repository)
	runningDaemon(t, home, target.SHA256)
	call := func(env string, args ...string) (string, int) {
		cmd := exec.Command(self, args...)
		cmd.Env = append(os.Environ(), forwardHelperEnv+"=0.2.0.128", "KAJI_HOME="+home, env)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return string(out), cmd.ProcessState.ExitCode()
	}
	if out, code := call("X=", "session", "new-command", "two words"); out != "build 0.2.0.164 no-forward=1: session new-command two words\n" || code != 7 {
		t.Errorf("forwarded: %q, exit code %d", out, code)
	}
	if out, code := call(NoForwardEnv+"=1", "version"); out != "self 0.2.0.128 no-forward=\"\"\n" || code != 0 {
		t.Errorf("switched off: %q, exit code %d", out, code)
	}
	if out, _ := call("X=", "daemon", "run"); out != "self 0.2.0.128 no-forward=\"\"\n" {
		t.Errorf("daemon run: %q", out)
	}
	if out, _ := call("X=", "--home", t.TempDir(), "version"); out != "self 0.2.0.128 no-forward=\"\"\n" {
		t.Errorf("home without an update: %q", out)
	}
}

// A build that never gets to its first instruction, as when the system holds a new program back, must not take kaji with it.
func TestABuildThatHangsDoesNotHangTheCLI(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	target := selectBuild(t, home, "0.2.0.164", backendrelease.Repository)
	if err := os.WriteFile(target.Binary, []byte("#!/bin/sh\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if target.SHA256, err = devrelease.Digest(target.Binary); err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(home, target); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, self, args...)
		cmd.Env = append(os.Environ(), forwardHelperEnv+"=0.2.0.128", "KAJI_HOME="+home)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("kaji %q: %v", args, err)
		}
		return string(out)
	}
	const own = "self 0.2.0.128 no-forward=\"\"\n"
	// Without a daemon the build is tried first.
	if out := call("ls"); out != own {
		t.Errorf("ls: %q", out)
	}
	// With one it is not, and bare kaji does not depend on it either way.
	runningDaemon(t, home, target.SHA256)
	if out := call(); out != own {
		t.Errorf("bare kaji: %q", out)
	}
}
