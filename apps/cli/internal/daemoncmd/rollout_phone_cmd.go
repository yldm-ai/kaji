//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type rolloutPhoneFlags struct {
	dir               *string
	repo, branch      string
	quiet, limit      time.Duration
	poll              time.Duration
	minFree           int64
	maxBuilds         int
	buildJobs         int
	dryRun            bool
	requireCI         bool
	nightly           bool
	groups            string
	simTest           string
	simDevice         string
	simTimeout        time.Duration
	testFlightTimeout time.Duration
}

func newRolloutPhoneCmd(parentDir *string) *cobra.Command {
	f := rolloutPhoneFlags{dir: parentDir}
	cmd := &cobra.Command{
		Use:   "phone",
		Short: "Automatically gate, build, and upload iOS phone client updates to TestFlight",
		Long:  "Follow a branch for iOS companion app changes, coalesce rapid merges, run the iOS simulator acceptance gate first (recorded acceptance plus live simulator run, tap, and screenshot), and only then build and upload to TestFlight with minor-only build number increments. Store builds share the host build slot cap with `kaji rollout`; the simulator run takes no slot, so server rollouts go on beside it.",
	}

	addCommon := func(c *cobra.Command) *cobra.Command {
		c.Flags().StringVar(&f.repo, "repo", ".", "A Kaji checkout, whose remote \"origin\" is followed, or the URL of a repository")
		c.Flags().StringVar(&f.branch, "branch", "main", "The branch to follow")
		c.Flags().Int64Var(&f.minFree, "min-free", rollout.DefaultMinFree, "Minimum free GB on disk before checking out and building (0 disables check)")
		c.Flags().IntVar(&f.maxBuilds, "max-builds", 0, "Maximum heavy rollout and client builds running at once on this host (default: rollout.maxConcurrentBuilds, KAJI_MAX_CONCURRENT_BUILDS, or 1)")
		c.Flags().IntVar(&f.buildJobs, "build-jobs", 0, "Maximum parallel build jobs for simulator and iOS store builds (0 uses a bounded Studio default)")
		c.Flags().BoolVar(&f.dryRun, "dry-run", false, "Run change detection, version checks, and acceptance gates, then stop before building or uploading to TestFlight")
		c.Flags().BoolVar(&f.requireCI, "require-ci", true, "Require GitHub client tests (clients-passed.sh) before building a TestFlight package")
		c.Flags().StringVar(&f.groups, "group", "", "TestFlight groups that get the build, by name or ID and separated by commas (default: only groups with access to all builds)")
		c.Flags().StringVar(&f.simTest, "sim-test", rollout.DefaultPhoneSimulatorPattern, "Go test pattern to run on ios_simulator for live run/tap/screenshot acceptance")
		c.Flags().StringVar(&f.simDevice, "sim-device", "", "Name or UDID of the iOS simulator to use (default: the one that is booted)")
		c.Flags().DurationVar(&f.simTimeout, "sim-timeout", rollout.DefaultPhoneSimulatorTimeout, "Timeout for the live iOS simulator acceptance run")
		c.Flags().DurationVar(&f.testFlightTimeout, "testflight-timeout", rollout.DefaultPhoneTestFlightTimeout, "Timeout for App Store Connect processing and TestFlight VALID/IN_BETA_TESTING verification")
		return c
	}

	watch := addCommon(&cobra.Command{
		Use:   "watch",
		Short: "Watch for merged phone changes, run simulator acceptance first, and upload to TestFlight",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validatePhoneWatchFlags(f); err != nil {
				return err
			}
			return withPhoneRunner(cmd.Context(), "kaji rollout phone watch", f, func(ctx context.Context, r *rollout.PhoneRunner) error {
				return r.Watch(ctx)
			})
		},
	})
	watch.Flags().DurationVar(&f.quiet, "quiet-period", rollout.DefaultPhoneQuiet, "Wait until merges pause for this long so rapid merges coalesce into one build")
	watch.Flags().DurationVar(&f.limit, "max-wait", rollout.DefaultPhoneLimit, "Start a build after this long even if merges keep arriving")
	watch.Flags().DurationVar(&f.poll, "poll", rollout.DefaultPhonePoll, "How often to poll the branch")

	now := addCommon(&cobra.Command{
		Use:   "now",
		Short: "Run the phone acceptance gate and TestFlight pipeline once on the newest commit",
		Long:  "Run the phone acceptance gate and TestFlight pipeline once on the newest commit.\n\nWith --nightly it makes the build of the night, for a timer such as launchd to start: this computer tries the app in the iOS simulator and runs the tests of the phone's client, in place of the acceptance that a person records and of the tests on GitHub. A night without a change of the app uploads nothing.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validatePhoneCommonFlags(f); err != nil {
				return err
			}
			err := withPhoneRunner(cmd.Context(), "kaji rollout phone now", f, func(ctx context.Context, r *rollout.PhoneRunner) error {
				ro, err := r.Now(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ro, func() { printPhoneRollout(ro) })
				if ro.Phase == rollout.PhonePhaseFailed {
					return errors.New(ro.Error)
				}
				return nil
			})
			if !errors.Is(err, config.ErrDaemonRunning) || f.dryRun {
				return err
			}
			dir, err := rolloutDir(*f.dir)
			if err != nil {
				return err
			}
			if err := rollout.RequestPhone(dir); err != nil {
				return err
			}
			cmdutil.PrintDone("requested", dir, "Another `kaji rollout phone` runs. If it is watching, it will process the newest commit next; `kaji rollout phone status` shows progress.")
			return nil
		},
	})

	now.Flags().BoolVar(&f.nightly, "nightly", false, "Make the build of the night, which this computer tries by itself, for a group of testers that knows what it gets")
	now.Example = "kaji rollout phone now --nightly --group Internal --sim-device kaji-nightly --repo https://github.com/yldm-ai/kaji.git"

	status := &cobra.Command{
		Use:     "status",
		Aliases: []string{"ls"},
		Short:   "Show the latest iOS phone rollout status, simulator evidence, and TestFlight state",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := refuseRemoteHost("kaji rollout phone status"); err != nil {
				return err
			}
			dir, err := rolloutDir(*f.dir)
			if err != nil {
				return err
			}
			st, err := rollout.LoadPhoneState(dir)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() {
				if st.Head == "" && st.Rollout == nil {
					fmt.Println("No phone rollout has run yet; start one with `kaji rollout phone watch` or `kaji rollout phone now`.")
					return
				}
				if st.LastBuildNumber > 0 {
					fmt.Printf("Last uploaded: %s (%d), commit %.8s, ui %.12s\n", st.LastVersion, st.LastBuildNumber, st.LastUploadedCommit, st.LastUploadedHash)
				}
				if p := st.Pending; p != nil {
					fmt.Printf("Pending:       %.8s, last change %s ago\n", p.Commit, time.Since(p.Changed).Round(time.Second))
				}
				if st.Rollout != nil {
					printPhoneRollout(*st.Rollout)
				} else {
					fmt.Printf("Watching from %.8s.\n", st.Head)
				}
			})
			return nil
		},
	}

	cmd.AddCommand(watch, now, status)
	return cmd
}

func validatePhoneCommonFlags(f rolloutPhoneFlags) error {
	if f.minFree < 0 {
		return errors.New("--min-free must not be negative")
	}
	if f.maxBuilds < 0 {
		return errors.New("--max-builds must not be negative")
	}
	if f.buildJobs < 0 {
		return errors.New("--build-jobs must not be negative")
	}
	if f.simTimeout <= 0 {
		return errors.New("--sim-timeout must be positive")
	}
	if f.testFlightTimeout <= 0 {
		return errors.New("--testflight-timeout must be positive")
	}
	return nil
}

func validatePhoneWatchFlags(f rolloutPhoneFlags) error {
	if err := validatePhoneCommonFlags(f); err != nil {
		return err
	}
	if f.poll < time.Second {
		return errors.New("--poll must be at least 1s")
	}
	if f.quiet < 0 {
		return errors.New("--quiet-period must not be negative")
	}
	if f.limit < 0 {
		return errors.New("--max-wait must not be negative")
	}
	return nil
}

func withPhoneRunner(ctx context.Context, command string, f rolloutPhoneFlags, fn func(context.Context, *rollout.PhoneRunner) error) error {
	if err := refuseRemoteHost(command); err != nil {
		return err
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
	home, err := config.ResolveHomeDir(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	maxBuilds := f.maxBuilds
	if maxBuilds == 0 {
		if mgr, err := OpenLocalConfig(command); err == nil {
			maxBuilds = mgr.Config().Rollout.MaxConcurrentBuilds
		}
	}
	lock, err := rollout.PhoneLock(dir)
	if err != nil {
		return err
	}
	defer lock.Release()

	log := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "%s  %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, args...))
	}
	slots := devrelease.NewBuildSlotPool(devrelease.BuildSlotDir(home), maxBuilds)
	src := &rollout.PhoneSource{
		URL:               url,
		Branch:            f.branch,
		Dir:               dir,
		MinFree:           f.minFree * 1e9,
		BuildSlots:        slots,
		BuildJobs:         f.buildJobs,
		SimulatorPattern:  f.simTest,
		SimulatorDevice:   f.simDevice,
		SimulatorTimeout:  f.simTimeout,
		TestFlightTimeout: f.testFlightTimeout,
		RequireCI:         f.requireCI,
		Nightly:           f.nightly,
		Groups:            f.groups,
		Log:               log,
	}
	runner := &rollout.PhoneRunner{
		Dir:    dir,
		Source: src,
		DryRun: f.dryRun,
		Poll:   f.poll,
		Quiet:  f.quiet,
		Limit:  f.limit,
		Log:    log,
		Tell: func(eventType string, r protocol.HookRollout) {
			if err := rolloutlog.Append(home, eventType, r); err != nil {
				log("event %s could not be recorded: %v", eventType, err)
			}
		},
	}
	return fn(ctx, runner)
}

func printPhoneRollout(ro rollout.PhoneRollout) {
	version := ro.Version
	if ro.BuildNumber > 0 {
		version = fmt.Sprintf("%s (%d)", version, ro.BuildNumber)
	}
	if version == "" {
		version = "unversioned"
	}
	mode := ""
	if ro.DryRun {
		mode = " [dry-run]"
	}
	fmt.Printf("Phone rollout: %s (%.8s), %s%s\n", version, ro.Commit, ro.Phase, mode)
	if ro.UIHash != "" {
		fmt.Printf("UI hash:       %s\n", ro.UIHash)
	}
	if len(ro.PendingChanges) > 0 {
		fmt.Printf("Phone changes: %d pending\n", len(ro.PendingChanges))
	}
	if ro.AcceptanceSummary != "" {
		fmt.Printf("Acceptance:    %s\n", ro.AcceptanceSummary)
	}
	if ro.Simulator != nil {
		status := "FAIL"
		if ro.Simulator.Passed {
			status = "PASS"
		}
		fmt.Printf("Simulator:     %s (%d screenshots: %s)\n", status, len(ro.Simulator.Screenshots), strings.Join(ro.Simulator.Screenshots, ", "))
	}
	if ro.TestFlight != nil {
		fmt.Printf("TestFlight:    build %d, processing %s, beta %s\n", ro.TestFlight.BuildNumber, ro.TestFlight.ProcessingState, ro.TestFlight.TestFlightState)
	}
	if ro.Error != "" {
		fmt.Printf("Error:         %s\n", ro.Error)
	}
}
