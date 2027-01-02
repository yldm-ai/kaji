//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewTasksCmd is the kaji tasks group, which reads the task ledger.
func NewTasksCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tasks",
		Short: "The task board, and every task given out on any connected host",
		Long:  "Every daemon keeps a record of each task that was given to one of its sessions, and copies the records of its connected hosts (kaji hub). The records stay after a session is archived or deleted, a daemon restarts or a host goes away. The task board (kaji tasks board) shows them in five columns, along with tasks that no session works on yet.",
	}
	cmd.AddCommand(newTasksListCmd(), newTasksShowCmd(), newTasksCheckCmd("accept", protocol.TaskAccepted, "Record that a task passed its acceptance check"), newTasksCheckCmd("reject", protocol.TaskRejected, "Record that a task did not pass its acceptance check"), newTasksArchiveCmd())
	cmd.AddCommand(newTaskBoardCmds()...)
	return cmd
}

func withTaskLedger(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.TaskLedger {
			return fmt.Errorf("the daemon %s is too old for kaji tasks; update it first", cl.ServerInfo().Version)
		}
		return fn(ctx, cl)
	})
}

// taskHostFlag is --host of kaji tasks list. Everywhere else --host is the address of the daemon to ask, so a value that is one goes there.
type taskHostFlag struct {
	cmd   *cobra.Command
	names []string
}

func (f *taskHostFlag) String() string { return strings.Join(f.names, ",") }
func (f *taskHostFlag) Type() string   { return "name" }
func (f *taskHostFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return fmt.Errorf("a host name is required")
	case strings.ContainsAny(v, ":{"):
		return f.cmd.Root().PersistentFlags().Set("host", v)
	default:
		f.names = append(f.names, v)
	}
	return nil
}

func newTasksListCmd() *cobra.Command {
	var (
		statuses []string
		hosts    taskHostFlag
		since    string
		limit    int
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the tasks of all hosts, the last changed first",
		Long:    "List the tasks of all hosts, the last changed first. --host takes the name of a host, or as with other commands the address of the daemon to ask, such as 127.0.0.1:6767.",
		Example: "  kaji tasks list --status running,needs-input\n  kaji tasks list --host studio --since 24h --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			req := protocol.TaskListRequest{Hosts: hosts.names, Limit: limit}
			for _, s := range statuses {
				status, err := protocol.ParseTaskStatus(s)
				if err != nil {
					return err
				}
				req.Statuses = append(req.Statuses, status)
			}
			if limit < 0 {
				return fmt.Errorf("--limit must not be negative")
			}
			var err error
			if req.Since, err = parseSince(since); err != nil {
				return err
			}
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ListTasks(ctx, req)
				if err != nil {
					return err
				}
				ids := make([]string, 0, len(res.Tasks))
				for _, t := range res.Tasks {
					ids = append(ids, t.ID)
				}
				cmdutil.PrintOutputIDs(res, ids, func() { printTasks(res.Tasks) })
				if n := res.Total - len(res.Tasks); n > 0 {
					fmt.Fprintf(os.Stderr, "%d more tasks match; raise --limit or narrow the filters.\n", n)
				}
				if n := res.OutOfReach; n > 0 {
					fmt.Fprintf(os.Stderr, "Not listed: %d waiting for an answer on offline hosts; --host NAME lists those of one.\n", n)
				}
				warnTaskHosts(cmdutil.Stderr, res.Hosts)
				return nil
			})
		},
	}
	hosts.cmd = cmd
	f := cmd.Flags()
	f.StringSliceVar(&statuses, "status", nil, "Only tasks with this status: "+strings.Join(protocol.TaskStatuses, ", ")+" (repeatable)")
	f.Var(&hosts, "host", "Only tasks of this host (repeatable)")
	f.StringVar(&since, "since", "", "Only tasks that changed since: a duration such as 24h or 7d, a date, or an RFC 3339 time")
	f.IntVar(&limit, "limit", protocol.DefaultTaskListLimit, fmt.Sprintf("How many tasks to list, at most %d", protocol.MaxTaskListLimit))
	return cmd
}

// parseSince reads a duration back from now, a local date or a point in time; empty is no limit.
func parseSince(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t, err = time.ParseInLocation(time.DateOnly, raw, time.Local)
	}
	if err != nil {
		d, derr := cmdutil.ParseDurationFlag("--since", raw)
		if derr != nil {
			return nil, fmt.Errorf("%w; give a duration such as 24h, a date or an RFC 3339 time", derr)
		}
		t = time.Now().Add(-d)
	}
	t = t.UTC()
	return &t, nil
}

func newTasksShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show ID",
		Short: "Show the record of one task with its history",
		Long:  "Show the record of one task with its history. The ID can be shortened as long as one task has it; the key of a registered task and the ID of its session work too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				t, err := cl.GetTask(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(t, []string{t.ID}, func() { printTask(t) })
				return nil
			})
		},
	}
}

func newTasksCheckCmd(name, status, short string) *cobra.Command {
	var by, note string
	var evidence evidenceFlags
	cmd := &cobra.Command{
		Use:     name + " ID|PULL-REQUEST...",
		Short:   short,
		Long:    short + ". The address of a pull request stands for every task on the board that links it. An accepted task moves to Done on the board once it has evidence, and a rejected one back to To Do. It replaces the outcome of an earlier check; the history keeps both. The host of a task has to be online, unless the task ended or the host is no longer connected at all. Each task is checked by itself: one that is refused does not stop the others, and the command fails then.",
		Example: "  kaji tasks " + name + " tk-1a2b tk-3c4d --note \"Signed in on Safari 27\"\n  kaji tasks " + name + " https://github.com/me/app/pull/7 --note \"Signed in on Safari 27\"",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				by, err := taskActor(ctx, cl, by)
				if err != nil {
					return err
				}
				refs, failed := namedTasks(ctx, cl, args, status == protocol.TaskAccepted)
				return eachTask(refs, failed, func(id string) (protocol.TaskRecord, error) {
					ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmdutil.RequestTimeout)
					defer cancel()
					return cl.AcceptTask(ctx, protocol.TaskAcceptRequest{ID: id, Status: status, By: by, Note: note, Evidence: evidence.list()})
				}, func(t protocol.TaskRecord) {
					fmt.Printf("Task %s is %s by %s.\n", t.ID, t.Acceptance.Status, t.Acceptance.By)
				}, func(t protocol.TaskRecord) {
					if status == protocol.TaskAccepted && t.Card != nil && !t.HasEvidence() {
						fmt.Fprintf(os.Stderr, "%s is not in Done: that needs evidence. kaji tasks move %s done --evidence \"what was checked and what it showed\"\n", t.ID, t.ID)
					}
				})
			})
		},
	}
	if status == protocol.TaskAccepted {
		evidence.bind(cmd)
	}
	cmd.Flags().StringVar(&by, "by", "", "Who did the check (default: the calling session, else the user of this computer)")
	cmd.Flags().StringVar(&note, "note", "", "What was checked or found")
	return cmd
}

// taskRefs are the tasks that a command was given. many says that the answer is a list, also when one task is in it.
type taskRefs struct {
	ids  []string
	many bool
}

// namedTasks replaces the addresses of pull requests in args with the tasks on the board that link them, each task once. With open, those that are in Done already are left as they are. The error names the addresses that stand for no task.
func namedTasks(ctx context.Context, cl *client.Client, args []string, open bool) (taskRefs, error) {
	refs := taskRefs{many: len(args) > 1}
	add := func(id string) {
		if !slices.Contains(refs.ids, id) {
			refs.ids = append(refs.ids, id)
		}
	}
	var failed error
	var board *protocol.TaskExport
	for _, arg := range args {
		if arg = strings.TrimSpace(arg); !strings.Contains(arg, "://") {
			add(arg)
			continue
		}
		refs.many = true
		pr, ok := protocol.ParseChangeRequestURL(arg)
		if !ok {
			failed = errors.Join(failed, fmt.Errorf("%s: not the address of a pull request", arg))
			continue
		}
		if board == nil {
			// The board itself leaves out tasks of a long column.
			e, err := cl.ExportTasks(ctx)
			if err != nil {
				return refs, errors.Join(failed, fmt.Errorf("%s: %w", arg, err))
			}
			board = &e
		}
		found := false
		for _, t := range board.Tasks {
			if !slices.ContainsFunc(t.PullRequests, func(p protocol.ExportedPullRequest) bool {
				ref, ok := protocol.ParseChangeRequestURL(p.URL)
				return ok && ref.URL == pr.URL
			}) {
				continue
			}
			found = true
			if open && t.State == protocol.TaskStateDone {
				fmt.Fprintf(os.Stderr, "%s is in Done already and stays as it is.\n", t.ID)
				continue
			}
			add(t.ID)
			others := 0
			for _, p := range t.PullRequests {
				if ref, ok := protocol.ParseChangeRequestURL(p.URL); p.State == "open" && !(ok && ref.URL == pr.URL) {
					others++
				}
			}
			if others > 0 {
				fmt.Fprintf(os.Stderr, "%s links %d more open pull requests, which this covers too.\n", t.ID, others)
			}
		}
		if !found {
			failed = errors.Join(failed, fmt.Errorf("%s: no task on the board links it", arg))
		}
	}
	return refs, failed
}

// eachTask changes the tasks one after the other and prints what became of each: say for people, and then note beside the answer. The error has failed and every task that was refused.
func eachTask(refs taskRefs, failed error, change func(id string) (protocol.TaskRecord, error), say, note func(protocol.TaskRecord)) error {
	done := []protocol.TaskRecord{}
	var ids []string
	for _, id := range refs.ids {
		t, err := change(id)
		if err != nil {
			if refs.many {
				err = fmt.Errorf("%s: %w", id, err)
			}
			failed = errors.Join(failed, err)
			continue
		}
		done, ids = append(done, t), append(ids, t.ID)
	}
	if len(done) == 0 && failed != nil {
		return failed
	}
	var out any = done
	if !refs.many {
		out = done[0]
	}
	cmdutil.PrintOutputIDs(out, ids, func() {
		for _, t := range done {
			say(t)
		}
	})
	for _, t := range done {
		note(t)
	}
	return failed
}

func newTasksArchiveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "archive ID...",
		Short: "Put away tasks that ended without a session, or whose host is out of reach",
		Long:  "Put away tasks that ended without a session, such as those that no host had room for. They leave the task board and the inbox of the control center, and the ledger keeps their records. A task that is archived already, such as one that failed, leaves the board too. What is done stays in Done. A task with a session is archived with it (kaji session archive). A task that has not ended on a host that is offline, and any task of a host that is no longer connected, is put away here with that reason; if the host comes back, the task is again as it is there.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
				var done []protocol.TaskRecord
				var ids []string
				var failed error
				for _, id := range args {
					t, err := cl.ArchiveTask(ctx, id)
					if err != nil {
						failed = errors.Join(failed, fmt.Errorf("%s: %w", id, err))
						continue
					}
					done, ids = append(done, t), append(ids, t.ID)
				}
				if len(done) > 0 {
					cmdutil.PrintOutputIDs(done, ids, func() {
						for _, t := range done {
							fmt.Printf("Archived %s %s\n", t.ID, cmdutil.PlainText(t.Title))
						}
					})
				}
				return failed
			})
		},
	}
}

// warnTaskHosts names the hosts whose records may be missing. The offline ones share a line without their errors: kaji host ls says why a link is down, and a "deadline exceeded" for each reads as if the command itself had failed.
func warnTaskHosts(w io.Writer, hosts []protocol.TaskHost) {
	const named = 5
	var offline []string
	for _, h := range hosts {
		switch {
		case !h.Online:
			offline = append(offline, h.Name)
		case h.Error != "":
			fmt.Fprintf(w, "Records of %s may be missing or out of date: %s\n", h.Name, cmdutil.PlainText(cmdutil.OneLine(h.Error, 200)))
		}
	}
	if n := len(offline); n > named {
		offline = append(offline[:named:named], fmt.Sprintf("%d more", n-named))
	}
	if len(offline) > 0 {
		fmt.Fprintf(w, "Records of offline hosts may be missing or out of date: %s (kaji host ls says why they are offline)\n", strings.Join(offline, ", "))
	}
}

func printTasks(tasks []protocol.TaskRecord) {
	if len(tasks) == 0 {
		fmt.Println("No task matches.")
		return
	}
	rows := make([][]string, 0, len(tasks))
	for _, t := range tasks {
		pr, checked := "-", "-"
		if p := t.PullRequest(); p != nil {
			pr = strings.TrimSpace(fmt.Sprintf("#%d %s", p.Number, p.State))
		}
		if t.Acceptance != nil {
			checked = t.Acceptance.Status
		}
		rows = append(rows, []string{t.ID, cmdutil.OrDash(cmdutil.OneLine(cmp.Or(t.Title, t.Prompt), 40)), taskState(t), taskHost(t), cmdutil.OrDash(cmdutil.OneLine(t.Branch, 40)), pr, checked, taskTime(t.UpdatedAt)})
	}
	cmdutil.PrintTable([]string{"TASK", "TITLE", "STATUS", "HOST", "BRANCH", "PR", "ACCEPTANCE", "UPDATED"}, rows)
}

// taskState is the status with what matters most about it.
func taskState(t protocol.TaskRecord) string {
	detail := ""
	switch t.Status {
	case protocol.TaskNeedsInput:
		if len(t.Needs) > 0 {
			detail = taskAge(t.Needs[0].AgeSeconds)
		}
	case protocol.TaskRunning:
		if detail = t.Phase; t.Progress != nil && t.Progress.Total > 0 {
			detail = strings.TrimSpace(fmt.Sprintf("%s %d/%d", detail, t.Progress.Done, t.Progress.Total))
		}
	case protocol.TaskArchived:
		detail = t.Outcome
	}
	if detail == "" {
		return t.Status
	}
	return t.Status + " (" + cmdutil.OneLine(detail, 40) + ")"
}

func taskHost(t protocol.TaskRecord) string {
	host := cmdutil.OrDash(t.HostName)
	if t.HostOffline {
		host += " (offline)"
	}
	return host
}

func taskTime(at time.Time) string { return at.Local().Format("2006-01-02 15:04") }

func taskDue(t protocol.TaskRecord, now time.Time) string {
	due := t.DueAt()
	if due == nil {
		return ""
	}
	s := taskTime(*due)
	if t.IsOverdue(now) {
		s += " (overdue)"
	}
	return s
}

// taskAge is a wait in minutes.
func taskAge(seconds int64) string {
	return waitedFor(protocol.ControlNeedsInput{AgeSeconds: seconds})
}

// pullRequestFailure says why the state of p is not the one of now, or "".
func pullRequestFailure(p protocol.TaskPullRequest) string {
	why := ""
	switch p.Failure {
	case "":
		return ""
	case protocol.ForgeFailureNotFound:
		why = "it was not found, or the account of the control computer may not read it"
	case protocol.ForgeFailureNotAuthenticated:
		why = "the control computer is not signed in there"
	case protocol.ForgeFailureCLIMissing:
		why = "the control computer lacks the command line tool for it"
	default:
		why = "it could not be read"
	}
	if p.State == "" {
		return "State unknown: " + why
	}
	return "Last known state: " + why
}

func printTask(t protocol.TaskRecord) {
	line := func(name, value string) {
		if strings.TrimSpace(value) != "" {
			fmt.Printf("%-14s %s\n", name+":", value)
		}
	}
	line("Task", t.ID)
	line("Key", t.Key)
	line("Title", t.Title)
	line("Prompt", t.Prompt)
	line("Status", taskState(t))
	line("Failure", t.FailureText())
	if t.Card != nil && t.Card.FailureReason != "" && t.Failure != "" && t.Card.FailureReason != t.Failure {
		line("Session error", t.Failure)
	}
	if c := t.Card; c != nil {
		line("Column", protocol.TaskColumnName(c.Column))
		line("Priority", protocol.TaskPriorityName(c.Priority))
		line("Assignee", c.Assignee)
		line("Due", taskDue(t, time.Now()))
		line("Labels", strings.Join(c.Labels, ", "))
		line("Description", c.Body)
		line("Planned for", c.Host)
		for _, i := range c.Issues {
			line("Issue", i)
		}
	}
	if t.Attention() == protocol.TaskAttentionBlocked {
		line("Blocked", t.AttentionText())
	}
	line("Left open", t.LeftOpen())
	if p := t.Progress; p != nil {
		done := fmt.Sprint(p.Done)
		if p.Total > 0 {
			done += fmt.Sprintf("/%d", p.Total)
		}
		line("Progress", strings.TrimSpace(done+" "+p.Step))
	}
	line("Checkpoint", t.Checkpoint)
	for _, n := range t.Needs {
		line("Needs", fmt.Sprintf("%s for %s: %s", n.Kind, taskAge(n.AgeSeconds), n.Text))
	}
	line("Dispatched by", t.DispatchedBy.String())
	line("Host", taskHost(t))
	line("Model", strings.Trim(t.Provider+"/"+t.Model, "/"))
	line("Session", t.SessionID)
	line("Branch", t.Branch)
	line("Worktree", t.Worktree)
	for _, p := range t.PullRequests {
		line("Pull request", strings.TrimSpace(fmt.Sprintf("#%d %s %s", p.Number, p.State, p.Title)))
		line("", p.URL)
		line("", pullRequestFailure(p))
		line("Merge commit", p.MergeCommit)
		if p.Rollout != nil {
			line("Rolled out", p.Rollout.Version+", seen "+taskTime(p.Rollout.SeenAt))
		}
	}
	accepted := "not checked"
	if a := t.Acceptance; a != nil {
		accepted = fmt.Sprintf("%s by %s, %s", a.Status, a.By, taskTime(a.At))
		if a.Note != "" {
			accepted += ": " + a.Note
		}
	}
	line("Acceptance", accepted)
	if t.Card != nil {
		for _, e := range t.Card.Evidence {
			ev := strings.TrimSpace(fmt.Sprintf("%s %s (%s, %s)", e.Text, e.URL, cmp.Or(e.By, "unknown"), taskTime(e.At)))
			if !t.EvidenceCounts(e) {
				ev += " [before rejection]"
			}
			line("Evidence", ev)
		}
	}
	line("Created", taskTime(t.CreatedAt))
	line("Updated", taskTime(t.UpdatedAt))
	if t.FinishedAt != nil {
		line("Finished", taskTime(*t.FinishedAt))
	}
	if len(t.History) == 0 {
		return
	}
	fmt.Println()
	rows := make([][]string, 0, len(t.History))
	for _, ev := range t.History {
		rows = append(rows, []string{ev.At.Local().Format("2006-01-02 15:04:05"), ev.Type, cmdutil.OrDash(ev.Status), cmdutil.OrDash(cmdutil.OneLine(ev.Detail, 100))})
	}
	cmdutil.PrintTable([]string{"TIME", "EVENT", "STATUS", "DETAIL"}, rows)
}
