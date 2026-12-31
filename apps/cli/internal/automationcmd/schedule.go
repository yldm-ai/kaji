//go:build !js

package automationcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scheduleCadenceFlags are shared by schedule and heartbeat create/update.
type scheduleCadenceFlags struct {
	every, cron, at, timezone string
}

func (f *scheduleCadenceFlags) register(cmd *cobra.Command) {
	cmdutil.NamedVar(cmd.Flags(), &f.every, "every", "Fixed interval cadence (e.g. 30m, 2h, 1d)")
	cmdutil.NamedVar(cmd.Flags(), &f.cron, "cron", "Cron cadence expression (e.g. '0 9 * * 1-5')")
	cmdutil.NamedVar(cmd.Flags(), &f.at, "at", "Run once at this time (e.g. 09:00 for the next one, '2026-12-27 09:00' or 2h from now)")
	cmd.Flags().StringVar(&f.timezone, "timezone", "", "IANA time zone for --cron (default: daemon local time) or --at (default: this computer's)")
}

// apply writes the cadence into sc; required=false leaves the cadence untouched when no flag is set.
func (f *scheduleCadenceFlags) apply(sc *protocol.Schedule, required bool) error {
	every, cronExpr, at, tz := strings.TrimSpace(f.every), strings.TrimSpace(f.cron), strings.TrimSpace(f.at), strings.TrimSpace(f.timezone)
	if every != "" && cronExpr != "" || at != "" && every+cronExpr != "" {
		return errors.New("specify at most one of --every, --cron or --at")
	}
	if tz != "" && cronExpr == "" && at == "" {
		return errors.New("--timezone can only be used with --cron or --at")
	}
	switch {
	case at != "":
		loc := time.Local
		if tz != "" {
			l, err := time.LoadLocation(tz)
			if err != nil {
				return fmt.Errorf("--timezone: %w", err)
			}
			loc = l
		}
		t, err := protocol.ParseRunTime(at, time.Now(), loc)
		if err != nil {
			return fmt.Errorf("--at: %w", err)
		}
		sc.At, sc.EveryMs, sc.Cron, sc.Timezone = &t, 0, "", ""
	case every != "":
		d, err := protocol.ParseEveryDuration(every)
		if err != nil {
			return err
		}
		sc.EveryMs, sc.Cron, sc.Timezone, sc.At = d.Milliseconds(), "", "", nil
	case cronExpr != "":
		sc.EveryMs, sc.Cron, sc.Timezone, sc.At = 0, cronExpr, tz, nil
	case required:
		return errors.New("specify exactly one of --every, --cron or --at")
	}
	return nil
}

// applyTimeLimit sets how long a run may take from --time-limit; 0 clears it.
func applyTimeLimit(sc *protocol.Schedule, raw string) error {
	if raw = strings.TrimSpace(raw); raw == "" || raw == "0" {
		sc.TimeLimitMinutes = 0
		return nil
	}
	minutes, err := protocol.ParseTimeLimit(raw)
	if err != nil {
		return fmt.Errorf("--time-limit: %w", err)
	}
	sc.TimeLimitMinutes = minutes
	return nil
}

// requireScheduleOnce refuses what an older daemon would drop without a word.
func requireScheduleOnce(cl *client.Client, sc protocol.Schedule) error {
	if (sc.At != nil || sc.TimeLimitMinutes > 0) && !cl.ServerInfo().Features.ScheduleOnce {
		return errors.New("--at and --time-limit need a newer daemon; update it first")
	}
	if sc.Until != "" && !cl.ServerInfo().Features.Loops {
		return errors.New("--until needs a newer daemon; update it first")
	}
	if sc.ProfileID != "" && !cl.ServerInfo().Features.ScheduleProfile {
		return errors.New("--profile needs a newer daemon; update it first")
	}
	if sc.KeepSession && !cl.ServerInfo().Features.ScheduleKeepSession {
		return errors.New("--keep-session needs a newer daemon; update it first")
	}
	if sc.DeliverTo != "" && !cl.ServerInfo().Features.BotChats {
		return errors.New("--deliver-to needs a newer daemon; update it first")
	}
	return nil
}

func parseExpiresIn(raw string) (*time.Time, error) {
	d, err := protocol.ParseEveryDuration(raw)
	if err != nil {
		return nil, fmt.Errorf("--expires-in: %w", err)
	}
	t := time.Now().UTC().Add(d)
	return &t, nil
}

// applyPreRunFlags sets the schedule's pre-run gate from --pre-run (empty removes it) and --pre-run-timeout (0 clears it); flags that were not given leave that part unchanged.
func applyPreRunFlags(sc *protocol.Schedule, changed func(string) bool, command string, timeout time.Duration) error {
	if changed("pre-run") {
		if strings.TrimSpace(command) == "" {
			sc.PreRun = nil
		} else {
			hook := protocol.ScheduleHook{Command: strings.TrimSpace(command)}
			if sc.PreRun != nil {
				hook.TimeoutMs = sc.PreRun.TimeoutMs
			}
			sc.PreRun = &hook
		}
	}
	if !changed("pre-run-timeout") {
		return nil
	}
	if timeout < 0 {
		return errors.New("--pre-run-timeout must not be negative")
	}
	if sc.PreRun == nil {
		return errors.New("--pre-run-timeout needs a --pre-run command")
	}
	sc.PreRun.TimeoutMs = int(timeout.Milliseconds())
	return nil
}

// runStatusLabel adds how a finished silent or gated run ended to its status: quiet, alerted or transient.
func runStatusLabel(r protocol.ScheduleRun) string {
	switch {
	case r.Quiet():
		return r.Status + " (quiet)"
	case r.Notified:
		return r.Status + " (alerted)"
	case r.Status == protocol.ScheduleRunFailed && r.Hook != nil && r.Hook.Transient:
		return r.Status + " (transient)"
	}
	return r.Status
}

// deferredLabel describes a schedule whose runs keep being deferred, e.g. "3 times since 2026-12-01 09:00 (session-running), retry 09:15"; "" when it is not deferred.
func deferredLabel(d *protocol.ScheduleDeferral) string {
	if d == nil {
		return ""
	}
	return fmt.Sprintf("%d times since %s (%s), retry %s", d.Count, formatOptTime(&d.Since), d.LastReason, formatOptTime(&d.RetryAt))
}

func scheduleStatus(sc protocol.Schedule) string {
	switch {
	case sc.Completed:
		return "completed"
	case sc.Paused:
		return "paused"
	}
	return "active"
}

// scheduleProvider is the provider whose choices the schedule's model, mode and thinking level are: its own, or the one of its profile, whose ID it keeps.
func scheduleProvider(ctx context.Context, cl *client.Client, sc *protocol.Schedule) (protocol.ProviderSnapshotEntry, error) {
	provider := sc.Provider
	if sc.ProfileID != "" {
		profile, err := cmdutil.FindProfile(ctx, cl, sc.ProfileID)
		if err != nil {
			return protocol.ProviderSnapshotEntry{}, err
		}
		sc.ProfileID = profile.ID
		if provider == "" {
			provider = profile.Provider
		}
	}
	return cmdutil.FindProvider(ctx, cl, provider)
}

func scheduleTarget(sc protocol.Schedule) string {
	if sc.TargetsSession() {
		return "session:" + shortID(sc.TargetSessionID)
	}
	target := "new-session:"
	if sc.KeepSession {
		target = "one-session:"
	}
	if sc.ProfileID != "" && sc.Provider == "" {
		return target + "profile " + sc.ProfileID
	}
	target += sc.Provider
	if sc.Model != "" {
		target += "/" + sc.Model
	}
	return target
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func formatOptTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func printSchedules(list []protocol.Schedule) {
	rows := make([][]string, len(list))
	for i, sc := range list {
		rows[i] = []string{sc.ID, scheduleStatus(sc), sc.CadenceLabel(), scheduleTarget(sc), formatOptTime(sc.NextRunAt), sc.Name}
	}
	cmdutil.PrintTable([]string{"ID", "STATUS", "CADENCE", "TARGET", "NEXT RUN", "NAME"}, rows)
}

func withScheduleClient(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, fn)
}

// createdSchedule is what schedule create prints for scripts; Run is the first run that --run-now started.
type createdSchedule struct {
	protocol.Schedule
	Run *protocol.ScheduleRun `json:"run,omitempty"`
}

func findSchedule(ctx context.Context, cl *client.Client, id string) (protocol.Schedule, error) {
	list, err := cl.ListSchedules(ctx)
	if err != nil {
		return protocol.Schedule{}, err
	}
	for _, sc := range list {
		if sc.ID == id {
			return sc, nil
		}
	}
	return protocol.Schedule{}, fmt.Errorf("schedule %q not found", id)
}

func NewScheduleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "schedule", Short: "Manage sessions that start on a schedule or once at a time"}
	cmd.AddCommand(
		newScheduleCreateCmd(),
		newScheduleLsCmd(),
		newScheduleInspectCmd(),
		newScheduleLogsCmd(),
		newScheduleResultsCmd(),
		newSchedulePauseCmd(true),
		newSchedulePauseCmd(false),
		newScheduleDeleteCmd(),
		newScheduleRunOnceCmd(),
		newScheduleUpdateCmd(),
		newScheduleHooksCmd(),
		newScheduleRuntimeCmd(),
	)
	return cmd
}

func newScheduleCreateCmd() *cobra.Command {
	var cadence scheduleCadenceFlags
	var triggers scheduleTriggerFlags
	var name, bot, provider, profile, mode, thinking, cwd, isolation, expiresIn, timeLimit, until, deliverTo string
	var maxRuns int
	var runNow, archiveOnFinish, keepSession, silent bool
	var preRun string
	var preRunTimeout time.Duration
	c := &cobra.Command{
		Use:   "create <prompt>",
		Short: "Create a schedule that starts a new session on each run: on a cadence, once at a time, on webhook deliveries or PR changes",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sc := protocol.Schedule{
				Name:            name,
				Prompt:          strings.Join(args, " "),
				Mode:            cmdutil.StartMode(mode, profile),
				ThinkingOption:  thinking,
				Isolation:       isolation,
				ArchiveOnFinish: archiveOnFinish,
				KeepSession:     keepSession,
				MaxRuns:         maxRuns,
				Until:           until,
				DeliverTo:       deliverTo,
			}
			if err := triggers.apply(&sc, cmd.Flags().Changed); err != nil {
				return err
			}
			// A schedule with a webhook or PR trigger may run on its events alone.
			if err := cadence.apply(&sc, !sc.HasTrigger()); err != nil {
				return err
			}
			if err := applyTimeLimit(&sc, timeLimit); err != nil {
				return err
			}
			if err := applyPreRunFlags(&sc, cmd.Flags().Changed, preRun, preRunTimeout); err != nil {
				return err
			}
			// A gated schedule is a check: it stays silent unless --silent=false says otherwise.
			sc.Silent = sc.PreRun != nil
			if cmd.Flags().Changed("silent") {
				sc.Silent = silent
			}
			// provider/model shorthand, e.g. codex/gpt-6.3-astra
			sc.Provider, sc.Model = cmdutil.SplitProviderModel(provider)
			sc.ProfileID = strings.TrimSpace(profile)
			host, err := cmdutil.RemoteHost()
			if err != nil {
				return err
			}
			if cwd == "" && host != "" && bot == "" {
				return errors.New("--cwd is required with --host or $KAJI_HOST (the local directory does not exist on the remote daemon)")
			}
			if sc.Cwd, err = cmdutil.WorkingDir(cwd); err != nil {
				return err
			}
			if maxRuns < 0 {
				return errors.New("--max-runs must be a positive integer")
			}
			if expiresIn != "" {
				exp, err := parseExpiresIn(expiresIn)
				if err != nil {
					return err
				}
				sc.ExpiresAt = exp
			}
			timeout := cmdutil.ProviderCheckTimeout
			if runNow {
				timeout += cmdutil.WorktreeTimeout
			}
			return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
				if err := requireScheduleOnce(cl, sc); err != nil {
					return err
				}
				if bot != "" {
					b, err := cl.GetBot(ctx, bot)
					if err != nil {
						return err
					}
					sc.BotID, sc.Cwd, sc.Provider, sc.Model = b.ID, b.Dir, b.Provider, b.Model
				} else {
					if sc.ProfileID == "" && !cmd.Flags().Changed("provider") {
						agent, err := cmdutil.StartAgent(ctx, cl, "", sc.Cwd)
						if err != nil {
							return err
						}
						sc.Provider, sc.Model = agent.Provider, agent.Model
					}
					p, err := scheduleProvider(ctx, cl, &sc)
					if err != nil {
						return err
					}
					if _, err := cmdutil.CheckProviderChoice(ctx, cl, p, cmdutil.ProviderChoice{Model: sc.Model, Mode: sc.Mode, Thinking: sc.ThinkingOption, Dir: sc.Cwd}); err != nil {
						return err
					}
				}
				saved, err := cl.CreateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				created := createdSchedule{Schedule: saved}
				show := func() {
					cmdutil.PrintOutput(created, func() {
						fmt.Printf("Created schedule %s (%s)\n", saved.ID, saved.CadenceLabel())
						err = printNewWebhook(ctx, cl, saved)
					})
				}
				if !runNow {
					show()
					return err
				}
				// The schedule is kept whatever becomes of its first run, so a person sees it before the run starts; scripts get one document with both.
				if !cmdutil.StructuredOutput() {
					show()
				}
				run, runErr := cl.RunScheduleOnce(ctx, saved.ID)
				if runErr == nil {
					created.Run = &run
					if run.Status == protocol.ScheduleRunFailed {
						runErr = errors.New(run.Error)
					}
				}
				if cmdutil.StructuredOutput() {
					show()
				} else if runErr == nil && !cmdutil.FlagQuiet {
					fmt.Fprintf(cmdutil.Stdout, "Started run %s (%s)\n", run.ID, run.Status)
				}
				if runErr != nil {
					return fmt.Errorf("schedule %s was created, but its first run failed: %w", saved.ID, runErr)
				}
				return err
			})
		},
	}
	cadence.register(c)
	triggers.register(c, false)
	c.Flags().StringVar(&name, "name", "", "Schedule name")
	c.Flags().StringVar(&provider, "provider", "", "Agent provider, or provider/model (e.g. codex/gpt-6.3-astra); the default is the agent set for the project, else the host's default agent")
	c.Flags().StringVar(&profile, "profile", "", "Session profile each run's session starts from, by name or ID (see kaji profile ls); other flags override it")
	cmdutil.NamedVar(c.Flags(), &bot, "bot", "Bot that takes the prompt of each run, by handle or ID; it brings its own folder, provider and permissions")
	c.Flags().StringVar(&mode, "mode", "", "Mode of the sessions, or supervised to approve each step (default: the provider's)")
	c.Flags().StringVar(&thinking, "thinking", "", "Thinking option ID")
	c.Flags().StringVar(&cwd, "cwd", "", "Working directory (default: current; required with --host)")
	c.Flags().StringVar(&isolation, "isolation", "", "Create a workspace per run: local or worktree")
	c.Flags().BoolVar(&runNow, "run-now", false, "Fire one immediate run on creation")
	c.Flags().BoolVar(&archiveOnFinish, "archive-on-finish", false, "Archive each run's session and per-run workspace when the run ends")
	c.Flags().BoolVar(&keepSession, "keep-session", false, "Use one session for all runs, so each run can read what the earlier ones wrote")
	c.Flags().IntVar(&maxRuns, "max-runs", 0, "Complete the schedule after this many runs")
	cmdutil.NamedVar(c.Flags(), &expiresIn, "expires-in", "Complete the schedule after this duration (e.g. 7d)")
	c.Flags().StringVar(&until, "until", "", "Complete the schedule once a run finds this condition to hold")
	c.Flags().StringVar(&deliverTo, "deliver-to", "", "Chat that the answer of each finished run is sent to (see kaji bot chats)")
	c.Flags().StringVar(&timeLimit, "time-limit", "", "Stop a run that takes longer than this (e.g. 45m)")
	registerPreRunFlags(c, &preRun, &preRunTimeout, &silent)
	for _, own := range []string{"provider", "profile", "mode", "thinking", "cwd", "isolation", "archive-on-finish", "keep-session"} {
		c.MarkFlagsMutuallyExclusive("bot", own)
	}
	c.MarkFlagsMutuallyExclusive("archive-on-finish", "keep-session")
	return c
}

func registerPreRunFlags(c *cobra.Command, preRun *string, preRunTimeout *time.Duration, silent *bool) {
	c.Flags().StringVar(preRun, "pre-run", "", "Shell command run before each run with the run context as JSON on stdin: exit 0 starts the session, exit 2 skips the run, anything else fails it")
	c.Flags().DurationVar(preRunTimeout, "pre-run-timeout", 0, "Kill the pre-run command and fail the run after this long (0: no timeout)")
	c.Flags().BoolVar(silent, "silent", false, "Successful runs do not notify; the session calls schedule_notify when you must look (default: on with --pre-run)")
}

func newScheduleLsCmd() *cobra.Command {
	var all bool
	c := &cobra.Command{
		Use:   "ls",
		Short: "List new-session schedules",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSchedules(ctx)
				if err != nil {
					return err
				}
				out := make([]protocol.Schedule, 0, len(list))
				for _, sc := range list {
					if all || !sc.TargetsSession() {
						out = append(out, sc)
					}
				}
				cmdutil.PrintOutput(out, func() {
					if len(out) == 0 {
						fmt.Println("No schedules configured.")
						return
					}
					printSchedules(out)
				})
				return nil
			})
		},
	}
	c.Flags().BoolVar(&all, "all", false, "Include heartbeats that target existing sessions")
	return c
}

func newScheduleInspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <id>",
		Short: "Show a schedule's configuration and state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				sc, err := findSchedule(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(sc, func() {
					rows := [][2]string{
						{"ID", sc.ID}, {"Name", sc.Name}, {"Status", scheduleStatus(sc)},
						{"Cadence", sc.CadenceLabel()}, {"Target", scheduleTarget(sc)}, {"Profile", sc.ProfileID}, {"Cwd", sc.Cwd},
						{"Mode", sc.Mode}, {"Thinking", sc.ThinkingOption}, {"Isolation", sc.Isolation},
						{"Archive on finish", fmt.Sprint(sc.ArchiveOnFinish)}, {"One session", fmt.Sprint(sc.KeepSession)}, {"Session", sc.KeptSessionID},
						{"Pre-run", preRunLabel(sc)}, {"Silent", fmt.Sprint(sc.Silent)}, {"Triggers", triggersLabel(sc)},
						{"Runs", runsLabel(sc)}, {"Time limit", timeLimitLabel(sc)}, {"Expires", formatOptTime(sc.ExpiresAt)}, {"Until", sc.Until}, {"Deliver to", sc.DeliverTo},
						{"Next run", formatOptTime(sc.NextRunAt)}, {"Last run", formatOptTime(sc.LastRunAt) + " " + sc.LastStatus},
						{"Deferred", deferredLabel(sc.Deferred)},
						{"Prompt", sc.Prompt},
					}
					for _, r := range rows {
						if strings.TrimSpace(r[1]) == "" {
							continue
						}
						fmt.Printf("%-18s %s\n", r[0]+":", r[1])
					}
				})
				return nil
			})
		},
	}
}

func preRunLabel(sc protocol.Schedule) string {
	if sc.PreRun == nil {
		return ""
	}
	if sc.PreRun.TimeoutMs > 0 {
		return fmt.Sprintf("%s (timeout %s)", sc.PreRun.Command, time.Duration(sc.PreRun.TimeoutMs)*time.Millisecond)
	}
	return sc.PreRun.Command
}

func timeLimitLabel(sc protocol.Schedule) string {
	if sc.TimeLimitMinutes <= 0 {
		return ""
	}
	return protocol.FormatEveryDuration(sc.TimeLimit())
}

func runsLabel(sc protocol.Schedule) string {
	if sc.MaxRuns > 0 {
		return fmt.Sprintf("%d/%d", sc.RunCount, sc.MaxRuns)
	}
	return fmt.Sprint(sc.RunCount)
}

func newScheduleLogsCmd() *cobra.Command {
	var limit int
	c := &cobra.Command{
		Use:   "logs <id>",
		Short: "Show recent schedule run logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				runs, err := cl.ScheduleLogs(ctx, args[0], limit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(runs, func() {
					if len(runs) == 0 {
						fmt.Println("No runs yet.")
						return
					}
					for _, r := range runs {
						fmt.Printf("%-14s %-22s %-17s %-14s %s\n", r.ID, runStatusLabel(r), r.StartedAt.Local().Format("2006-01-02 15:04"), shortID(r.SessionID), runDetail(r))
					}
				})
				return nil
			})
		},
	}
	c.Flags().IntVar(&limit, "limit", 20, "Maximum number of runs")
	return c
}

// runDetail is what came of a run, on one line.
func runDetail(r protocol.ScheduleRun) string {
	detail := r.Error
	if detail == "" {
		detail = cmdutil.FirstLine(r.Summary)
	}
	if r.DeliveryError != "" {
		detail = strings.TrimSpace("not delivered: " + cmdutil.FirstLine(r.DeliveryError) + ". " + detail)
	}
	if r.Trigger != nil {
		detail = strings.TrimSpace("[" + r.Trigger.Label() + "] " + detail)
	}
	return detail
}

func newScheduleResultsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "results",
		Short: "Show what came of the runs of all schedules in the last 7 days",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.ScheduleResults {
					return errors.New("the daemon is too old for this; update it, or ask for one schedule with `kaji schedule logs`")
				}
				results, err := cl.ScheduleResults(ctx)
				if err != nil {
					return err
				}
				schedules, err := cl.ListSchedules(ctx)
				if err != nil {
					return err
				}
				names := map[string]string{}
				for _, sc := range schedules {
					names[sc.ID] = sc.Name
				}
				cmdutil.PrintOutput(results, func() {
					if len(results.Runs) == 0 {
						fmt.Println("No results yet.")
					}
					for _, r := range results.Runs {
						fmt.Printf("%-17s %-22s %-24s %s\n", r.StartedAt.Local().Format("2006-01-02 15:04"), runStatusLabel(r), cmp.Or(names[r.ScheduleID], r.ScheduleID), runDetail(r))
					}
					if results.Quiet > 0 {
						fmt.Printf("Runs with nothing to report: %d\n", results.Quiet)
					}
				})
				return nil
			})
		},
	}
}

func newSchedulePauseCmd(pause bool) *cobra.Command {
	use, short, verb := "pause <id>", "Pause a schedule", "Paused"
	if !pause {
		use, short, verb = "resume <id>", "Resume a paused schedule", "Resumed"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				sc, err := findSchedule(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if sc.Completed {
					return fmt.Errorf("schedule %s is already completed", sc.ID)
				}
				sc.Paused = pause
				saved, err := cl.UpdateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("%s schedule %s\n", verb, saved.ID) })
				return nil
			})
		},
	}
}

func newScheduleDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a schedule and its run history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if _, err := findSchedule(ctx, cl, args[0]); err != nil {
					return err
				}
				if err := cl.DeleteSchedule(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"id": args[0], "deleted": true}, func() { fmt.Printf("Deleted schedule %s\n", args[0]) })
				return nil
			})
		},
	}
}

func newScheduleRunOnceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run-once <id>",
		Short: "Trigger a single run without affecting the cadence",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The run's worktree is created before the daemon answers.
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				run, err := cl.RunScheduleOnce(ctx, args[0])
				if err != nil {
					return err
				}
				failed := run.Status == protocol.ScheduleRunFailed
				if failed && !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
					return fmt.Errorf("run %s failed: %s", run.ID, run.Error)
				}
				cmdutil.PrintOutput(run, func() {
					fmt.Printf("Started run %s (%s)", run.ID, run.Status)
					if run.Error != "" {
						fmt.Printf(": %s", run.Error)
					}
					fmt.Println()
				})
				if failed {
					return fmt.Errorf("run %s failed: %s", run.ID, run.Error)
				}
				return nil
			})
		},
	}
}

func newScheduleUpdateCmd() *cobra.Command {
	var cadence scheduleCadenceFlags
	var triggers scheduleTriggerFlags
	var name, prompt, provider, profile, model, mode, thinking, cwd, isolation, expiresIn, timeLimit, until, deliverTo string
	var maxRuns int
	var archiveOnFinish, keepSession, clearMaxRuns, clearExpires, silent bool
	var preRun string
	var preRunTimeout time.Duration
	c := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an existing schedule in place",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := func(flag string) bool { return cmd.Flags().Changed(flag) }
			anyChanged := false
			for _, f := range []string{"every", "cron", "at", "time-limit", "timezone", "name", "prompt", "provider", "profile", "model", "mode", "thinking", "cwd", "isolation", "archive-on-finish", "keep-session", "max-runs", "no-max-runs", "expires-in", "no-expires-in", "until", "deliver-to", "pre-run", "pre-run-timeout", "silent"} {
				anyChanged = anyChanged || changed(f)
			}
			anyChanged = anyChanged || triggers.any(changed)
			if !anyChanged {
				return errors.New("specify at least one field to update")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				sc, err := findSchedule(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if changed("timezone") && !changed("cron") && !changed("every") && !changed("at") && sc.EveryMs == 0 && sc.At == nil {
					sc.Timezone = strings.TrimSpace(cadence.timezone)
				} else if err := cadence.apply(&sc, false); err != nil {
					return err
				}
				if changed("time-limit") {
					if err := applyTimeLimit(&sc, timeLimit); err != nil {
						return err
					}
				}
				if err := requireScheduleOnce(cl, sc); err != nil {
					return err
				}
				newSessionOnly := changed("provider") || changed("profile") || changed("model") || changed("mode") || changed("thinking") || changed("cwd") || changed("isolation") || changed("archive-on-finish") || changed("keep-session")
				if newSessionOnly && sc.TargetsSession() {
					return errors.New("--provider/--profile/--model/--mode/--thinking/--cwd/--isolation/--archive-on-finish/--keep-session only apply to new-session schedules")
				}
				if newSessionOnly && sc.BotID != "" {
					return errors.New("--provider/--profile/--model/--mode/--thinking/--cwd/--isolation/--archive-on-finish/--keep-session do not apply to the schedule of a bot, which brings its own; see kaji bot set")
				}
				if changed("name") {
					sc.Name = name
				}
				if changed("prompt") {
					sc.Prompt = prompt
				}
				if changed("profile") {
					// The new sessions start as the profile says, but for what the other flags give.
					sc.ProfileID = strings.TrimSpace(profile)
					if sc.ProfileID != "" {
						sc.Provider, sc.Model, sc.Mode, sc.ThinkingOption = "", "", "", ""
					} else if sc.Provider == "" && !changed("provider") {
						return errors.New("give --provider as well: the schedule had it from its profile")
					}
					if err := requireScheduleOnce(cl, sc); err != nil {
						return err
					}
				}
				if changed("provider") {
					p, m := cmdutil.SplitProviderModel(provider)
					if p != sc.Provider {
						// Models and thinking levels belong to a provider.
						sc.Provider, sc.Model, sc.ThinkingOption = p, "", ""
					}
					if m != "" {
						sc.Model = m
					}
				}
				if changed("model") {
					sc.Model = model
				}
				if changed("mode") {
					sc.Mode = cmdutil.StartMode(mode, sc.ProfileID)
				}
				if changed("thinking") {
					sc.ThinkingOption = strings.TrimSpace(thinking)
				}
				if changed("cwd") {
					dir, err := cmdutil.WorkingDir(cwd)
					if err != nil {
						return err
					}
					sc.Cwd = dir
				}
				if changed("provider") || changed("profile") || changed("model") || changed("mode") || changed("thinking") {
					p, err := scheduleProvider(ctx, cl, &sc)
					if err != nil {
						return err
					}
					// Only what the flags change is checked, so that a choice the provider no longer lists does not keep the rest from being edited.
					choice := cmdutil.ProviderChoice{CurrentModel: sc.Model, Dir: sc.Cwd}
					if changed("provider") || changed("model") {
						choice.Model = sc.Model
					}
					if changed("provider") || changed("model") || changed("thinking") {
						choice.Thinking = sc.ThinkingOption
					}
					if changed("mode") {
						choice.Mode = sc.Mode
					}
					if _, err := cmdutil.CheckProviderChoice(ctx, cl, p, choice); err != nil {
						return err
					}
				}
				if changed("isolation") {
					sc.Isolation = isolation
				}
				if changed("keep-session") {
					sc.KeepSession = keepSession
					if err := requireScheduleOnce(cl, sc); err != nil {
						return err
					}
				}
				if archiveOnFinish && sc.KeepSession {
					return errors.New("--archive-on-finish does not go with one session for all runs; give --keep-session=false with it")
				}
				if changed("archive-on-finish") {
					sc.ArchiveOnFinish = archiveOnFinish
				}
				if err := applyPreRunFlags(&sc, changed, preRun, preRunTimeout); err != nil {
					return err
				}
				if changed("silent") {
					sc.Silent = silent
				}
				hadWebhook := sc.Webhook != nil
				if err := triggers.apply(&sc, changed); err != nil {
					return err
				}
				switch {
				case clearMaxRuns:
					sc.MaxRuns = 0
				case changed("max-runs"):
					if maxRuns <= 0 {
						return errors.New("--max-runs must be a positive integer")
					}
					sc.MaxRuns = maxRuns
				}
				switch {
				case clearExpires:
					sc.ExpiresAt = nil
				case expiresIn != "":
					exp, err := parseExpiresIn(expiresIn)
					if err != nil {
						return err
					}
					sc.ExpiresAt = exp
				}
				if changed("until") {
					sc.Until = until
					if err := requireScheduleOnce(cl, sc); err != nil {
						return err
					}
				}
				if changed("deliver-to") {
					if sc.DeliverTo = strings.TrimSpace(deliverTo); sc.DeliverTo == "" {
						sc.DeliverTo = protocol.ScheduleDeliverNone
					}
					if err := requireScheduleOnce(cl, sc); err != nil {
						return err
					}
				}
				saved, err := cl.UpdateSchedule(ctx, sc)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() {
					fmt.Printf("Updated schedule %s (%s)\n", saved.ID, saved.CadenceLabel())
					if !hadWebhook {
						err = printNewWebhook(ctx, cl, saved)
					}
				})
				return err
			})
		},
	}
	cadence.register(c)
	triggers.register(c, true)
	c.Flags().StringVar(&name, "name", "", "Rename the schedule")
	c.Flags().StringVar(&prompt, "prompt", "", "Replace the prompt")
	c.Flags().StringVar(&provider, "provider", "", "Provider of new sessions, or provider/model")
	c.Flags().StringVar(&profile, "profile", "", "Session profile of new sessions, by name or ID, which takes the place of the provider, model, mode and thinking level (empty clears it)")
	c.Flags().StringVar(&model, "model", "", "New session model")
	c.Flags().StringVar(&mode, "mode", "", "Mode of new sessions, or supervised to approve each step; default is the provider's own")
	c.Flags().StringVar(&thinking, "thinking", "", "New session thinking option ID (empty: the model's default)")
	c.Flags().StringVar(&cwd, "cwd", "", "New working directory")
	c.Flags().StringVar(&isolation, "isolation", "", "Per-run workspace: local, worktree, or empty to reuse the cwd")
	c.Flags().BoolVar(&archiveOnFinish, "archive-on-finish", false, "Archive each run's session and per-run workspace when the run ends")
	c.Flags().BoolVar(&keepSession, "keep-session", false, "Use one session for all runs, so each run can read what the earlier ones wrote")
	c.Flags().IntVar(&maxRuns, "max-runs", 0, "Set the run limit")
	c.Flags().BoolVar(&clearMaxRuns, "no-max-runs", false, "Clear the run limit")
	cmdutil.NamedVar(c.Flags(), &expiresIn, "expires-in", "Set the time to live from now")
	c.Flags().BoolVar(&clearExpires, "no-expires-in", false, "Clear the expiration")
	c.Flags().StringVar(&until, "until", "", "Set the condition the schedule ends on (empty clears it)")
	c.Flags().StringVar(&deliverTo, "deliver-to", "", "Chat that the answer of each finished run is sent to (see kaji bot chats; none stops it)")
	c.Flags().StringVar(&timeLimit, "time-limit", "", "Stop a run that takes longer than this (e.g. 45m; 0 clears the limit)")
	registerPreRunFlags(c, &preRun, &preRunTimeout, &silent)
	c.MarkFlagsMutuallyExclusive("max-runs", "no-max-runs")
	c.MarkFlagsMutuallyExclusive("expires-in", "no-expires-in")
	return c
}
