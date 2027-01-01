//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
)

// renewHelperEnv makes this test binary a watch that goes on in the program it names.
const renewHelperEnv = "RENEW_TEST_HELPER_BINARY"

// runRenewHelper has its key from the environment, as a watch, and takes it out.
func runRenewHelper(binary string) int {
	secret := os.Getenv(backendrelease.KeyVariable)
	_ = os.Unsetenv(backendrelease.KeyVariable)
	n := newRenewal(os.Args, func(env []string) []string { return append(env, backendrelease.KeyVariable+"="+secret) }, nil)
	fmt.Println("pid", os.Getpid())
	fmt.Println(n.Replace(binary))
	return 3
}

// standIn writes a program for a newer build, which writes its arguments and its environment to the returned file and then runs script.
func standIn(t *testing.T, script string) (binary, said string) {
	t.Helper()
	dir := t.TempDir()
	binary, said = filepath.Join(dir, "kaji-cli"), filepath.Join(dir, "said")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n{ echo \"args $*\"; echo \"pid $$\"; env; } > '"+said+"'\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary, said
}

// lines fails the test unless each of want is a line of the file at path. It does not print the file, which has an environment.
func lines(t *testing.T, path string, want ...string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(string(data), "\n")
	for _, w := range want {
		if !slices.Contains(got, w) {
			name, _, _ := strings.Cut(w, "=")
			t.Errorf("%s is missing or has another value", name)
		}
	}
}

func TestANewerWatchGetsTheKeyAndTheCommandLine(t *testing.T) {
	generated, err := updatekey.Generate(updatekey.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	secret := generated.String()
	key, err := backendrelease.ParseSigningKey(secret, generated.Public().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(NoForwardEnv, "")
	n := newRenewal([]string{"kaji", "rollout", "watch", "--target", "release"}, key.Environ, t.Logf)
	binary, said := standIn(t, "")
	if err := n.Rehearse(t.Context(), binary); err != nil {
		t.Fatal(err)
	}
	lines(t, said, "args rollout watch --target release --rehearse", NoForwardEnv+"=1", backendrelease.KeyVariable+"="+secret)
	if _, ok := os.LookupEnv(backendrelease.KeyVariable); ok {
		t.Error("everything that this process starts gets the key")
	}

	// The same process goes on, so a service does not notice.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, said = standIn(t, "exit 7")
	cmd := exec.Command(self, "rollout", "watch", "--poll", "1m")
	cmd.Env = append(key.Environ(os.Environ()), renewHelperEnv+"="+binary)
	out, err := cmd.Output()
	if code := cmd.ProcessState.ExitCode(); code != 7 || string(out) != fmt.Sprintf("pid %d\n", cmd.Process.Pid) {
		t.Fatalf("exit code %d, %v: %s", code, err, out)
	}
	lines(t, said, "args rollout watch --poll 1m", "pid "+strconv.Itoa(cmd.Process.Pid), NoForwardEnv+"=1", backendrelease.KeyVariable+"="+secret)

	// A program that does not run leaves the process as it is.
	if err := n.Replace(filepath.Join(t.TempDir(), "gone")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a program that is gone: %v", err)
	}
}

func TestARehearsalThatFailsSaysWhy(t *testing.T) {
	n := newRenewal([]string{"kaji", "rollout", "watch"}, func(env []string) []string { return env }, t.Logf)
	binary, _ := standIn(t, "echo 'Usage: kaji'; echo 'unknown flag: --poll' >&2; exit 1")
	if err := n.Rehearse(t.Context(), binary); err == nil || !strings.HasSuffix(err.Error(), "exit status 1: unknown flag: --poll") {
		t.Errorf("%v", err)
	}
	// One that hangs ends with the watch. Its children hold the output.
	binary, _ = standIn(t, "trap 'kill $child; exit 2' TERM; sleep 60 & child=$!; wait")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err := n.Rehearse(ctx, binary); err == nil || time.Since(began) > 20*time.Second {
		t.Errorf("%v after %s", err, time.Since(began))
	}
}

// A newer build rehearses while the watch that it is to replace holds the lock.
func TestARolloutWatchRehearses(t *testing.T) {
	dir, home := t.TempDir(), cmdutil.FlagHome
	cmdutil.FlagHome = t.TempDir()
	t.Cleanup(func() { cmdutil.FlagHome = home })
	lock, err := rollout.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	run := func(args ...string) error {
		cmd := NewRolloutCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(append([]string{"watch", "--dir", dir, "--repo", "https://example.com/kaji.git"}, args...))
		return cmd.ExecuteContext(t.Context())
	}
	if err := run(); !errors.Is(err, config.ErrDaemonRunning) {
		t.Errorf("a second watch: %v", err)
	}
	if err := run("--rehearse"); err != nil {
		t.Errorf("the rehearsal: %v", err)
	}
	if err := run("--rehearse", "--target", "nowhere"); err == nil {
		t.Error("a target that does not exist passed")
	}
	for _, name := range []string{"state.json", "publish.json", "desktop-state.json"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run("--rehearse"); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a damaged %s: %v", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	watch, _, err := NewRolloutCmd().Find([]string{"watch"})
	if err != nil {
		t.Fatal(err)
	}
	if f := watch.Flags().Lookup(rehearseFlag); f == nil || !f.Hidden {
		t.Error("the help lists the rehearsal")
	}
}

func TestRolloutStatusShowsTheBuildOfTheWatch(t *testing.T) {
	dir := t.TempDir()
	started := time.Date(2026, 12, 31, 20, 59, 59, 0, time.Local)
	st := rollout.State{Head: strings.Repeat("a", 40), Watch: &rollout.WatchState{Version: "0.2.6.100", StartedAt: started, Refused: "the watch does not go on in the newer build /v2: its rehearsal failed"}}
	if err := devrelease.WriteJSON(filepath.Join(dir, "state.json"), st); err != nil {
		t.Fatal(err)
	}
	out := rolloutStatus(t, dir)
	for _, want := range []string{"Watch:    0.2.6.100, since 2026-12-31 20:59:59\n", "newer build /v2: its rehearsal failed\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing:\n%s", want, out)
		}
	}
}
