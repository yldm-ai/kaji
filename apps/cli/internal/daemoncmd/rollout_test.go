//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func TestRolloutAppliesABuild(t *testing.T) {
	base, _, broken := makeSwapTestBinaries(t)
	t.Setenv(standaloneHelperEnv, "1")
	// Each version has bytes of its own, by which a node tells whether it has the build.
	release := func(version string) string {
		return writeTestHelperScript(t, filepath.Dir(base), "kaji-"+version)
	}
	home, err := os.MkdirTemp("/tmp", "kaji-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = control.Stop(home, control.StopOptions{Timeout: 20 * time.Second, Force: true})
		_ = os.RemoveAll(home)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	options := func(binary, version string) rollout.ApplyOptions {
		sum, err := devrelease.Digest(binary)
		if err != nil {
			t.Fatal(err)
		}
		return rollout.ApplyOptions{Home: home, Binary: binary, Version: version, SHA256: sum, Soak: time.Second}
	}
	expect := func(o rollout.ApplyOptions, want rollout.Outcome, version, detail string) {
		t.Helper()
		got := rollout.Apply(ctx, o)
		if got.Outcome != want || !strings.Contains(got.Detail, detail) {
			t.Fatalf("%s: got %+v, want %s (%s)", o.Version, got, want, detail)
		}
		if version != "" {
			if _, inst := connectTo(t, ctx, home); inst.Version != version {
				t.Fatalf("%s runs after %+v, want %s", inst.Version, got, version)
			}
		}
	}

	first, second := release("0.1.0.0"), options(release("0.2.0.0"), "0.2.0.0")
	expect(second, rollout.Skipped, "", "no daemon")
	// With a password, as when it listens on every address, a daemon admits nobody who brings no credential.
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPassword("not told to the rollout"); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Start(control.StartOptions{Home: home, Binary: first, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	damaged := second
	damaged.SHA256 = strings.Repeat("0", 64)
	expect(damaged, rollout.Failed, "0.1.0.0", "damaged")
	expect(second, rollout.Rolled, "0.2.0.0", "")
	expect(second, rollout.Current, "0.2.0.0", "")
	expect(options(first, "0.1.0.0"), rollout.Current, "0.2.0.0", "newer")
	expect(options(broken, "0.3.0.0"), rollout.Failed, "0.2.0.0", "")
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel.Current.Repo != backendrelease.Repository || sel.Current.Version != "0.2.0.0" {
		t.Fatalf("selection %+v, %v", sel, err)
	}

	// during applies a build and sends sig to its daemon once that has taken over.
	during := func(o rollout.ApplyOptions, sig syscall.Signal, then func(control.Instance)) rollout.Result {
		t.Helper()
		done := make(chan rollout.Result, 1)
		go func() { done <- rollout.Apply(ctx, o) }()
		for {
			if inst, ok, err := control.Find(home); err == nil && ok && inst.Version == o.Version {
				if err := syscall.Kill(inst.PID, sig); err != nil {
					t.Fatal(err)
				}
				then(inst)
				return <-done
			}
			select {
			case res := <-done:
				t.Fatalf("%+v before its daemon was seen", res)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	// A crash while it is watched: the previous build starts, and this one is not offered again unasked.
	crashing := options(release("0.4.0.0"), "0.4.0.0")
	crashing.Soak = 30 * time.Second
	if got := during(crashing, syscall.SIGKILL, func(control.Instance) {}); got.Outcome != rollout.Failed || got.From != "0.2.0.0" || !strings.Contains(got.Detail, "went back") {
		t.Fatalf("a crash: %+v", got)
	}
	expect(crashing, rollout.Failed, "0.2.0.0", "went back")
	crashing.Retry, crashing.Soak = true, time.Second
	expect(crashing, rollout.Rolled, "0.4.0.0", "")

	// Whoever watched the build before was stopped, so it is watched to its end, although it runs already.
	resumed := crashing
	resumed.Retry, resumed.Watch = false, true
	expect(resumed, rollout.Current, "0.4.0.0", "")
	resumed.Soak = 30 * time.Second
	_, running := connectTo(t, ctx, home)
	crash := time.AfterFunc(3*time.Second, func() { _ = syscall.Kill(running.PID, syscall.SIGKILL) })
	defer crash.Stop()
	if got := rollout.Apply(ctx, resumed); got.Outcome != rollout.Failed || got.Version != "0.2.0.0" || !strings.Contains(got.Detail, "went back") {
		t.Fatalf("a running build that crashes: %+v", got)
	}
	expect(crashing, rollout.Rolled, "0.4.0.0", "")

	// A daemon that hangs does not crash, so Apply ends it.
	hanging := options(release("0.5.0.0"), "0.5.0.0")
	hanging.Soak = 2 * time.Second
	if got := during(hanging, syscall.SIGSTOP, func(control.Instance) {}); got.Outcome != rollout.Failed || got.Version != "0.4.0.0" || !strings.Contains(got.Detail, "went back to 0.4.0.0") {
		t.Fatalf("a hanging daemon: %+v", got)
	}

	// What somebody selected by hand stays.
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		t.Fatal(err)
	}
	sel.Current.Repo = "/a/checkout"
	if err := devrelease.SaveDaemonSelection(home, sel); err != nil {
		t.Fatal(err)
	}
	pinned := options(release("0.6.0.0"), "0.6.0.0")
	expect(pinned, rollout.Skipped, "0.4.0.0", "by hand")
	pinned.ReplacePinned = true
	expect(pinned, rollout.Rolled, "0.6.0.0", "")
}

func TestServiceStartsTheRolledOutBuild(t *testing.T) {
	home, version, channel := t.TempDir(), server.Version, server.Channel
	t.Cleanup(func() { server.Version, server.Channel = version, channel })
	server.Channel = server.ChannelRelease
	bin := filepath.Join(home, "kaji-cli")
	if err := os.WriteFile(bin, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum, err := devrelease.Digest(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		running, selected, repo string
		want                    bool
	}{
		{"0.2.0.135", "0.2.0.136-dev.1", rollout.Repo, true},
		{"0.2.0.136", "0.2.0.136-dev.1", rollout.Repo, false},
		{"0.2.0.137", "0.2.0.136-dev.1", rollout.Repo, false},
		{"0.2.0.135", "0.2.0.136-dev.1", "/a/checkout", false},
		{"0.2.0.135", "0.2.0.136", backendrelease.Repository, true},
	} {
		server.Version = tt.running
		if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: bin, SHA256: sum, Version: tt.selected, Repo: tt.repo}); err != nil {
			t.Fatal(err)
		}
		if got := newerRelease(home); (got != "") != tt.want {
			t.Errorf("%s with %s of %s selected: %q", tt.running, tt.selected, tt.repo, got)
		}
	}
}

func TestRolloutWatchDefaultsAndFlagValidation(t *testing.T) {
	cmd := NewRolloutCmd()
	watch, _, err := cmd.Find([]string{"watch"})
	if err != nil {
		t.Fatalf("find watch command: %v", err)
	}
	for _, tc := range []struct {
		flag string
		want string
	}{
		{"quiet-period", rollout.DefaultQuiet.String()},
		{"max-wait", rollout.DefaultLimit.String()},
		{"poll", rollout.DefaultPoll.String()},
		{"min-free", strconv.Itoa(rollout.DefaultMinFree)},
	} {
		fl := watch.Flags().Lookup(tc.flag)
		if fl == nil {
			t.Fatalf("missing flag --%s", tc.flag)
		}
		if fl.DefValue != tc.want {
			t.Errorf("--%s default = %q, want %q", tc.flag, fl.DefValue, tc.want)
		}
	}

	for _, args := range [][]string{
		{"watch", "--quiet-period", "-1s"},
		{"watch", "--max-wait", "-1s"},
		{"now", "--min-free", "-1"},
	} {
		c := NewRolloutCmd()
		c.SetArgs(args)
		if err := c.Execute(); err == nil {
			t.Errorf("%v: expected error for negative duration", args)
		}
	}
}

// A new version is asked to rehearse while the watch it is to replace holds the lock.
func TestARehearsalOfTheRolloutWatch(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	prev := cmdutil.FlagHome
	cmdutil.FlagHome = home
	t.Cleanup(func() { cmdutil.FlagHome = prev })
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
	if err := run("--" + rollout.RehearseFlag); err != nil {
		t.Errorf("the rehearsal: %v", err)
	}
	if err := run("--"+rollout.RehearseFlag, "--target", "nowhere"); err == nil {
		t.Error("a target that does not exist passed the rehearsal")
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run("--" + rollout.RehearseFlag); err == nil {
		t.Error("a state that cannot be read passed the rehearsal")
	}
	watch, _, err := NewRolloutCmd().Find([]string{"watch"})
	if err != nil {
		t.Fatal(err)
	}
	if !watch.Flags().Lookup(rollout.RehearseFlag).Hidden {
		t.Error("the help lists the rehearsal")
	}
}

func TestOnlyAProgramOfItsOwnIsReplaced(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prev := cmdutil.FlagHome
	cmdutil.FlagHome = home
	t.Cleanup(func() { cmdutil.FlagHome = prev })
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(store.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, fixed := range map[string]bool{
		filepath.Join(home, "bin", "kaji"):                       false,
		filepath.Join(store.Root, "0.2.2.1", "kaji"):             true,
		"/Applications/Kaji.app/Contents/Resources/bin/kaji-cli": true,
	} {
		if got := fixedProgram(path); (got != "") != fixed {
			t.Errorf("%s: %q", path, got)
		}
	}
}
