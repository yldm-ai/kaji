//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type rolloutDesktopFlags struct {
	dir          *string
	repo, branch string
	minFree      int64
	maxBuilds    int
}

func newRolloutDesktopCmd(parentDir *string) *cobra.Command {
	f := rolloutDesktopFlags{dir: parentDir}
	cmd := &cobra.Command{
		Use:   "desktop",
		Short: "Build the desktop app, Studio, Muse and Ops on this Mac for each release",
		Long:  "Build the clients for computers from the commit of the newest release of Kaji, on this Mac: test, sign, notarize and publish the desktop app into that release, and Studio, Muse and Ops into their own feeds. `kaji rollout watch` does it by itself on a Mac when it signs releases, so these commands are for another Mac or for another try. It needs the key in NSGO_UPDATES_KEY, the Developer ID certificate in a keychain that is open, an App Store Connect key in ~/.appstoreconnect/private_keys with its issuer in the keychain as dev.yldm.kaji.notary-issuer (or NSGO_NOTARY_KEY, NSGO_NOTARY_KEY_ID and NSGO_NOTARY_ISSUER, or a profile of notarytool in KAJI_NOTARY_PROFILE), the sign-in of gh, and access to the private modules of the apps.",
	}
	common := func(c *cobra.Command) *cobra.Command {
		c.Flags().StringVar(&f.repo, "repo", ".", "A Kaji checkout, whose remote \"origin\" is followed, or the URL of the repository")
		c.Flags().StringVar(&f.branch, "branch", "main", "The branch that has the releases")
		c.Flags().Int64Var(&f.minFree, "min-free", rollout.DefaultMinFree, "How many GB the disk needs before a build starts (0 never waits)")
		c.Flags().IntVar(&f.maxBuilds, "max-builds", 0, "Has no effect")
		_ = c.Flags().MarkDeprecated("max-builds", "the clients for computers take no build slot")
		return c
	}
	watch := common(&cobra.Command{Use: "watch", Short: "Build the clients for each release from now on, until this command ends", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return withDesktopRunner(cmd.Context(), "kaji rollout desktop watch", f, func(ctx context.Context, r *rollout.DesktopRunner) error { return r.Watch(ctx) })
	}})
	now := common(&cobra.Command{Use: "now", Short: "Build what the newest release lacks, also when it failed before", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		err := withDesktopRunner(cmd.Context(), "kaji rollout desktop now", f, func(ctx context.Context, r *rollout.DesktopRunner) error {
			st, err := r.Now(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() { printDesktop(st) })
			if failed := st.Failed(); failed != "" {
				return errors.New(failed)
			}
			return nil
		})
		if !errors.Is(err, config.ErrDaemonRunning) {
			return err
		}
		dir, err := rolloutDir(*f.dir)
		if err != nil {
			return err
		}
		if err := rollout.RequestDesktop(dir); err != nil {
			return err
		}
		cmdutil.PrintDone("requested", dir, "Another `kaji rollout` builds the clients here. It tries the newest release again next; `kaji rollout desktop status` shows it.")
		return nil
	}})
	status := &cobra.Command{Use: "status", Aliases: []string{"ls"}, Short: "Show the clients of the newest release", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		if err := refuseRemoteHost("kaji rollout desktop status"); err != nil {
			return err
		}
		dir, err := rolloutDir(*f.dir)
		if err != nil {
			return err
		}
		st, err := rollout.LoadDesktopState(dir)
		if err != nil {
			return err
		}
		cmdutil.PrintOutput(st, func() { printDesktop(st) })
		return nil
	}}
	cmd.AddCommand(watch, now, status)
	return cmd
}

// withDesktopRunner runs fn with a runner for the flags, as the only one in its directory, until SIGINT or SIGTERM.
func withDesktopRunner(ctx context.Context, command string, f rolloutDesktopFlags, fn func(context.Context, *rollout.DesktopRunner) error) error {
	if err := refuseRemoteHost(command); err != nil {
		return err
	}
	if f.minFree < 0 {
		return errors.New("--min-free must not be negative")
	}
	if f.maxBuilds < 0 {
		return errors.New("--max-builds must not be negative")
	}
	if runtime.GOOS != "darwin" {
		return errors.New("the clients for computers are built and signed on a Mac")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := rolloutDir(*f.dir)
	if err != nil {
		return err
	}
	url, err := rollout.OriginOf(ctx, f.repo)
	if err != nil {
		return err
	}
	mgr, err := OpenLocalConfig(command)
	if err != nil {
		return err
	}
	target, err := rollout.NewTarget(ctx, protocol.RolloutConfig{Target: protocol.RolloutRelease}, url)
	if err != nil {
		return err
	}
	release, ok := target.(*rollout.Release)
	if !ok {
		return errors.New("the clients are published only as releases of Kaji")
	}
	lock, err := rollout.DesktopLock(dir)
	if err != nil {
		return err
	}
	defer lock.Release()
	log := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "%s  %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, args...))
	}
	src := rollout.Source{URL: url, Branch: f.branch, Dir: dir, MinFree: f.minFree * 1e9}
	return fn(ctx, desktopRunner(release, src, mgr.HomeDir(), log))
}

func desktopRunner(release *rollout.Release, src rollout.Source, home string, log func(string, ...any)) *rollout.DesktopRunner {
	return &rollout.DesktopRunner{
		Dir: src.Dir, URL: src.URL, Branch: src.Branch, Release: release, PhoneUI: phoneui.New(home), MinFree: src.MinFree,
		Poll: rollout.DefaultDesktopPoll, Retry: rollout.DefaultDesktopRetry, Log: log,
		Tell: func(eventType string, r protocol.HookRollout) {
			if err := rolloutlog.Append(home, eventType, r); err != nil {
				log("the event %s could not be recorded: %v", eventType, err)
			}
		},
	}
}

// watchDesktop lets runner build the clients beside a watch that releases the daemon, which goes on whatever becomes of them. The function it returns ends that (see beside).
func watchDesktop(ctx context.Context, runner *rollout.DesktopRunner, log func(string, ...any)) func() {
	if runtime.GOOS != "darwin" {
		log("the desktop app, Studio, Muse and Ops are not built here, as that takes a Mac: run `kaji rollout desktop watch` on one")
		return func() {}
	}
	lock, err := rollout.DesktopLock(runner.Dir)
	if err != nil {
		log("the desktop app, Studio, Muse and Ops are not built by this watch: %v", err)
		return func() {}
	}
	return beside(ctx, func(ctx context.Context) {
		defer lock.Release()
		if err := runner.Watch(ctx); err != nil {
			log("the desktop app, Studio, Muse and Ops are not built by this watch: %v", err)
		}
	})
}

// beside runs work next to the caller. The function it returns ends work and waits for it. It does not count on the end of ctx, which goes on when the caller returns an error.
func beside(ctx context.Context, work func(context.Context)) func() {
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		work(ctx)
	}()
	return func() {
		stop()
		<-done
	}
}

func printDesktop(st rollout.DesktopState) {
	if st.Version == "" {
		fmt.Println("No client was built here yet; `kaji rollout watch` or `kaji rollout desktop watch` on a Mac does it for each release.")
		return
	}
	fmt.Printf("Release:  %s (%.8s)\n", st.Version, st.Commit)
	if st.Error != "" {
		fmt.Println("Error:    " + st.Error)
	}
	if st.RetryAt != nil {
		fmt.Printf("Retry:    %s\n", st.RetryAt.Local().Format(time.TimeOnly))
	}
	if len(st.Clients) == 0 {
		if st.Settled && st.Error == "" {
			fmt.Println("Every client has a version from it.")
		}
		return
	}
	rows := make([][]string, 0, len(st.Clients))
	for _, c := range st.Clients {
		rows = append(rows, []string{c.Name, c.Version, c.Phase, c.StartedAt.Local().Format(time.DateTime), c.Error})
	}
	cmdutil.PrintTable([]string{"CLIENT", "VERSION", "STATE", "SINCE", "DETAIL"}, rows)
}
