//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type rolloutFlags struct {
	dir, repo, branch       string
	target                  string
	platforms               []string
	quiet, limit, poll      time.Duration
	soak                    time.Duration
	replacePinned           bool
	minFree                 int64
	maxBuilds               int
	version, sha256, commit string
	retry, watch            bool
	desktop, rehearse       bool
}

// NewRolloutCmd builds what is merged on this computer and rolls it in on all hosts.
func NewRolloutCmd() *cobra.Command { return newRolloutCmd(withRunner) }

// newRolloutCmd has run in place of withRunner, which tests replace.
func newRolloutCmd(run func(context.Context, string, rolloutFlags, func(context.Context, *rollout.Runner) error) error) *cobra.Command {
	var f rolloutFlags
	cmd := &cobra.Command{
		Use:   "rollout",
		Short: "Build every merge here and roll it in on this computer and all SSH hosts",
		Long:  "Follow a branch of the Kaji repository without CI. As merges land (or after an optional --quiet-period), the kaji CLI is built on this computer for the platforms that this computer and the hosts have, or those of rollout.platforms or --platforms. With rollout.target in config.yaml, or --target, it is then uploaded to a Cloudflare R2 bucket, from which the hosts download it; otherwise they receive it over SSH. The targets github and release make it the next release of Kaji, such as v0.2.0.171, when the tests of the backend and the CLI pass: it is published as a canary first, which no daemon updates itself to, and installed from there on a new cloud host of the control computer. When the hosts stay online and the agents, a real session and its event work there, it becomes the latest release and goes to the hosts; when anything fails, the rollout stops and says so. The cloud host is destroyed either way. Every other daemon updates itself to a signed release. release needs the key for that in NSGO_UPDATES_KEY; github also publishes without it. A repository set as rollout.github.repo gets development builds as prereleases instead, from which the hosts download them. The build goes to this computer's daemon and then to the hosts added over SSH, where the daemon checks it, replaces itself by it, and goes back when it does not work. Until it stayed healthy on one computer, only one at a time gets it, and a failure stops the rollout; then the others get it at the same time. It needs git, Go and access to the repository. On a Mac, a watch that signs releases also builds the desktop app, Studio, Muse and Ops from each release, as `kaji rollout desktop` does.",
	}
	cmd.PersistentFlags().StringVar(&f.dir, "dir", "", "Where the source, the builds and the state are kept (default: rollouts in the Kaji home)")
	build := func(c *cobra.Command) *cobra.Command {
		c.Flags().StringVar(&f.repo, "repo", ".", "A Kaji checkout, whose remote \"origin\" is followed, or the URL of a repository")
		c.Flags().StringVar(&f.branch, "branch", "main", "The branch to follow")
		c.Flags().StringVar(&f.target, "target", "", "How the build gets to the hosts: ssh, r2, github to publish it as the next release of Kaji, or release to require that it is signed (default: rollout.target in config.yaml, or ssh)")
		c.Flags().StringSliceVar(&f.platforms, "platforms", nil, "What to build for the hosts, such as linux/amd64,darwin/arm64 (default: rollout.platforms in config.yaml, or the platforms this computer and the hosts have, and Linux while the cloud pool is on)")
		c.Flags().DurationVar(&f.soak, "soak", 30*time.Second, "How long a new daemon has to stay healthy before the next host gets it")
		c.Flags().Int64Var(&f.minFree, "min-free", rollout.DefaultMinFree, "How many GB the disk needs before a build and its tests start; below that they wait (0 never waits)")
		c.Flags().IntVar(&f.maxBuilds, "max-builds", 0, "Maximum heavy rollout and client builds running at once on this host (default: rollout.maxConcurrentBuilds, KAJI_MAX_CONCURRENT_BUILDS, or 1)")
		c.Flags().BoolVar(&f.replacePinned, "replace-pinned", false, "Also replace a build that was selected with `kaji daemon swap`")
		return c
	}
	var desktop bool
	watch := build(&cobra.Command{Use: "watch", Short: "Roll out what is merged from now on, until this command ends", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if f.poll < time.Second {
			return errors.New("--poll must be at least 1s")
		}
		if f.quiet < 0 {
			return errors.New("--quiet-period must not be negative")
		}
		if f.limit < 0 {
			return errors.New("--max-wait must not be negative")
		}
		// Not a default of f, which the other commands share: one that ends by itself builds no clients.
		f.desktop = desktop
		return run(cmd.Context(), "kaji rollout watch", f, func(ctx context.Context, r *rollout.Runner) error { return r.Watch(ctx) })
	}})
	watch.Flags().DurationVar(&f.quiet, "quiet-period", rollout.DefaultQuiet, "Wait until nothing was merged for this long so rapid merges coalesce into one build (0 rolls out immediately)")
	watch.Flags().DurationVar(&f.limit, "max-wait", rollout.DefaultLimit, "Roll out after this long although merges keep coming")
	watch.Flags().DurationVar(&f.poll, "poll", rollout.DefaultPoll, "How often to look at the branch")
	watch.Flags().BoolVar(&desktop, "desktop", true, "On a Mac, also build and publish the desktop app, Studio, Muse and Ops for each signed release")
	watch.Flags().BoolVar(&f.rehearse, rehearseFlag, false, "")
	_ = watch.Flags().MarkHidden(rehearseFlag)

	now := build(&cobra.Command{Use: "now", Short: "Roll out the newest commit without waiting, also when it failed before", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		err := run(cmd.Context(), "kaji rollout now", f, func(ctx context.Context, r *rollout.Runner) error {
			ro, err := r.Now(ctx)
			if err != nil {
				return err
			}
			pub, err := rollout.LoadPublication(r.Dir)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(ro, func() { printRollout(ro, pub) })
			if ro.Phase == rollout.PhaseFailed {
				return errors.New(ro.Error)
			}
			return nil
		})
		if !errors.Is(err, config.ErrDaemonRunning) {
			return err
		}
		dir, err := rolloutDir(f.dir)
		if err != nil {
			return err
		}
		if err := rollout.Request(dir); err != nil {
			return err
		}
		cmdutil.PrintDone("requested", dir, "Another `kaji rollout` runs. If it is a watch, it rolls out the newest commit next, with its own flags; `kaji rollout status` shows it.")
		return nil
	}})

	status := &cobra.Command{Use: "status", Aliases: []string{"ls"}, Short: "Show the last rollout and what each host runs", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		if err := refuseRemoteHost("kaji rollout status"); err != nil {
			return err
		}
		dir, err := rolloutDir(f.dir)
		if err != nil {
			return err
		}
		st, err := rollout.LoadState(dir)
		if err != nil {
			return err
		}
		pub, err := rollout.LoadPublication(dir)
		if err != nil {
			return err
		}
		cmdutil.PrintOutput(struct {
			rollout.State
			Publication *rollout.Publication `json:"publication,omitempty"`
		}{st, pub}, func() {
			if st.Head == "" {
				fmt.Println("Nothing was rolled out yet; `kaji rollout watch` starts it.")
				return
			}
			if w := st.Watch; w != nil {
				fmt.Printf("Watch:    %s, since %s\n", w.Version, w.StartedAt.Local().Format(time.DateTime))
				if w.Refused != "" {
					fmt.Println("          " + w.Refused)
				}
			}
			if p := st.Pending; p != nil {
				fmt.Printf("Next:     %.8s, merged %s ago\n", p.Commit, time.Since(p.Changed).Round(time.Second))
				if p.WaitReason != "" {
					fmt.Printf("Waiting:  %s\n", p.WaitReason)
				}
				if p.RetryAt != nil {
					if rem := time.Until(*p.RetryAt).Round(time.Second); rem > 0 {
						fmt.Printf("Retry:    attempt %d in %s (%s)\n", p.Retries+1, rem, p.RetryAt.Local().Format(time.TimeOnly))
					} else {
						fmt.Printf("Retry:    attempt %d due now\n", p.Retries+1)
					}
				}
			}
			if st.Rollout != nil {
				printRollout(*st.Rollout, pub)
			} else {
				fmt.Printf("Watching from %.8s on.\n", st.Head)
			}
		})
		return nil
	}}

	apply := &cobra.Command{Use: "apply", Short: "Offer this binary to the daemon of this computer", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := refuseRemoteHost("kaji rollout apply"); err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		fmt.Fprintln(cmdutil.Stdout, rollout.FormatResult(rollout.Apply(cmd.Context(), rollout.ApplyOptions{Home: cmdutil.FlagHome, Binary: exe, Version: f.version, SHA256: f.sha256, Commit: f.commit, Soak: f.soak, ReplacePinned: f.replacePinned, Retry: f.retry, Watch: f.watch})))
		return nil
	}}
	apply.Flags().StringVar(&f.version, "build-version", "", "")
	apply.Flags().StringVar(&f.sha256, "sha256", "", "")
	apply.Flags().StringVar(&f.commit, "commit", "", "")
	apply.Flags().DurationVar(&f.soak, "soak", 30*time.Second, "")
	apply.Flags().BoolVar(&f.replacePinned, "replace-pinned", false, "")
	apply.Flags().BoolVar(&f.retry, "retry", false, "")
	apply.Flags().BoolVar(&f.watch, "watch", false, "")

	cloudNodes := &cobra.Command{Use: rollout.CloudNodesCommand, Short: "Print the cloud nodes of this computer and their keys, for a watch on another one", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		if err := refuseRemoteHost("kaji rollout " + rollout.CloudNodesCommand); err != nil {
			return err
		}
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			hosts, err := cl.ListHubHosts(ctx)
			if err != nil {
				return err
			}
			opts := jsonv1.DefaultOptionsV1()
			return jsonv2.MarshalEncode(jsontext.NewEncoder(os.Stdout, opts), rollout.ExportCloudNodes(hosts), opts)
		})
	}}

	cmd.AddCommand(watch, now, status, newRolloutPromoteCmd(&f), newRolloutPhoneCmd(&f.dir), newRolloutDesktopCmd(&f.dir), apply, cloudNodes)
	return cmd
}

func rolloutDir(dir string) (string, error) {
	if dir != "" {
		return filepath.Abs(dir)
	}
	home, err := config.ResolveHomeDir(cmdutil.FlagHome)
	return rollout.DirIn(home), err
}

// withRunner runs fn with a runner for the flags, as the only one in its directory, until SIGINT or SIGTERM.
func withRunner(ctx context.Context, command string, f rolloutFlags, fn func(context.Context, *rollout.Runner) error) error {
	if err := refuseRemoteHost(command); err != nil {
		return err
	}
	if f.minFree < 0 {
		return errors.New("--min-free must not be negative")
	}
	if f.maxBuilds < 0 {
		return errors.New("--max-builds must not be negative")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := rolloutDir(f.dir)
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
	all := mgr.Config()
	cfg := all.Rollout
	// Loading the config checked them already.
	pool, _, _ := all.CloudPool.Resolve(all.Cloud)
	if f.target != "" {
		cfg.Target = f.target
	}
	if len(f.platforms) > 0 {
		cfg.Platforms = f.platforms
	}
	target, err := rollout.NewTarget(ctx, cfg, url)
	if err != nil {
		return err
	}
	if f.rehearse {
		// The watch that asks holds the locks and may be at work, so nothing is changed here.
		_, stateErr := rollout.LoadState(dir)
		_, pubErr := rollout.LoadPublication(dir)
		_, desktopErr := rollout.LoadDesktopState(dir)
		return errors.Join(stateErr, pubErr, desktopErr)
	}
	lock, err := rollout.Lock(dir)
	if err != nil {
		return err
	}
	defer lock.Release()
	log := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "%s  %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, args...))
	}
	if err := rollout.Sweep(dir); err != nil {
		log("what an earlier rollout left could not be removed: %v", err)
	}
	maxBuilds := f.maxBuilds
	if maxBuilds == 0 {
		maxBuilds = cfg.MaxConcurrentBuilds
	}
	slots := devrelease.NewBuildSlotPool(devrelease.BuildSlotDir(mgr.HomeDir()), maxBuilds)
	src := rollout.Source{URL: url, Branch: f.branch, Dir: dir, Log: log, MinFree: f.minFree * 1e9, MacKey: filepath.Join(mgr.HomeDir(), devrelease.MacKeyFile), BuildSlots: slots}
	listHosts := rolloutHosts(dir, log)
	src.Platforms = func(ctx context.Context) []string {
		if len(cfg.Platforms) > 0 {
			return cfg.Platforms
		}
		hosts, _, err := listHosts(ctx)
		if err != nil {
			log("building for all platforms, because the hosts could not be listed: %v", err)
			return protocol.RolloutPlatforms
		}
		platforms := rollout.Fleet{Dir: dir, Log: log}.Platforms(ctx, hosts)
		if pool.Enabled {
			platforms = rollout.WithCloud(platforms)
		}
		return platforms
	}
	environ := func(env []string) []string { return env }
	if release, ok := target.(*rollout.Release); ok {
		environ = release.Environ
		release.Bind(&src)
		if !release.Signed() {
			fmt.Fprintf(os.Stderr, "Warning: the releases are not signed, so other daemons see a new version that they cannot install. Set %s to the key that signs releases.\n", backendrelease.KeyVariable)
		}
	}
	home, err := config.ResolveHomeDir(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	renewal := newRenewal(os.Args, environ, log)
	if release, ok := target.(*rollout.Release); ok && f.desktop && release.Signed() {
		desktop := desktopRunner(release, src, home, log)
		if renewal != nil {
			renewal.Desktop = desktop
		}
		defer watchDesktop(ctx, desktop, log)()
	}
	hostname, _ := os.Hostname()
	nodeOptions := rollout.NodeOptions{Home: cmdutil.FlagHome, Hostname: hostname, Soak: f.soak, ReplacePinned: f.replacePinned, Target: target}
	return fn(ctx, &rollout.Runner{
		Dir:        dir,
		Head:       src.Head,
		Fetch:      src.Fetch,
		Build:      src.Build,
		Before:     src.Before,
		Room:       src.Room,
		CanPrepare: src.CanPrepare,
		Target:     target,
		Accept:     acceptCanary(dir, canaryFleet{hosts: listHosts, opts: nodeOptions}),
		Changes:    src.Changes,
		Repository: src.Repository(),
		Tell: func(eventType string, r protocol.HookRollout) {
			// The daemon reads them from there and passes them on.
			if err := rolloutlog.Append(home, eventType, r); err != nil {
				log("the event %s could not be recorded: %v", eventType, err)
			}
		},
		Nodes: func(ctx context.Context) ([]rollout.Node, error) {
			hosts, self, err := listHosts(ctx)
			if err != nil {
				return nil, err
			}
			o := nodeOptions
			o.ServerID = self
			return rollout.Nodes(slices.DeleteFunc(slices.Clone(hosts), rollout.IsCanaryHost), o), nil
		},
		Log:     log,
		Version: server.Version,
		Renewal: renewal,
		Poll:    f.poll, Quiet: f.quiet, Limit: f.limit, Retry: time.Minute, Check: 5 * time.Minute,
	})
}

func printRollout(ro rollout.Rollout, pub *rollout.Publication) {
	if ro.Version != "" {
		fmt.Printf("Rollout:  %s (%.8s), %s\n", ro.Version, ro.Commit, ro.Phase)
	} else {
		fmt.Printf("Rollout:  (%.8s), %s\n", ro.Commit, ro.Phase)
	}
	switch {
	case pub == nil:
	case pub.Released != nil:
		fmt.Printf("Released: %s, %s\n", pub.Build.Version, pub.Released.Local().Format(time.DateTime))
	case pub.Canary != nil:
		fmt.Printf("Canary:   %s, %s\n", pub.Build.Version, pub.Canary.Local().Format(time.DateTime))
	default:
		fmt.Printf("Upload:   %s is under way\n", pub.Build.Version)
	}
	if pub != nil {
		if pub.Error != "" {
			fmt.Printf("Upload:   %s failed and is tried again: %s\n", pub.Build.Version, pub.Error)
		}
		if pub.Acceptance != nil {
			for _, line := range pub.Acceptance.Lines() {
				fmt.Printf("          %s\n", line)
			}
		}
	}
	if ro.Error != "" {
		fmt.Println("Error:    " + ro.Error)
	}
	if len(ro.Nodes) == 0 {
		return
	}
	rows := make([][]string, 0, len(ro.Nodes))
	for _, n := range ro.Nodes {
		rows = append(rows, []string{n.Name, string(n.Outcome), n.Version, n.At.Local().Format(time.DateTime), n.Detail})
	}
	fmt.Println()
	cmdutil.PrintTable([]string{"HOST", "OUTCOME", "VERSION", "SINCE", "DETAIL"}, rows)
}
