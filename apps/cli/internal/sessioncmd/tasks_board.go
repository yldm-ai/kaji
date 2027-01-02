//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/user"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const taskColumnsHelp = "backlog, todo, doing, review or done"

func newTaskBoardCmds() []*cobra.Command {
	return []*cobra.Command{newTasksBoardCmd(), newTasksExportCmd(), newTasksCreateCmd(), newTasksEditCmd(), newTasksMoveCmd(), newTasksLinkCmd()}
}

func withTaskBoard(fn func(ctx context.Context, cl *client.Client) error) error {
	return withTaskLedger(func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.TaskBoard {
			return fmt.Errorf("the daemon %s has no task board; update it first", cl.ServerInfo().Version)
		}
		return fn(ctx, cl)
	})
}

// taskActor is who changes a task: the one named, the calling session, or else the user of this computer.
func taskActor(ctx context.Context, cl *client.Client, named string) (string, error) {
	if by := cmp.Or(strings.TrimSpace(named), cmdutil.ResolveCallerSessionID(ctx, cl)); by != "" {
		return by, nil
	}
	u, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("say who does this with --by: %w", err)
	}
	return u.Username, nil
}

func newTasksBoardCmd() *cobra.Command {
	var hosts taskHostFlag
	var columns, priorities, labels, repos, attention []string
	var assignee, search string
	var overdue bool
	var limit int
	cmd := &cobra.Command{
		Use:     "board",
		Short:   "Show the task board: Backlog, To Do, Doing, In Review and Done",
		Long:    "Show the task board. Every task that is given to a session enters it by itself and moves with the session: to Doing while it works or waits for an answer, and to In Review when it ended, failed or its pull request was merged. It is done only once somebody accepted it with evidence (kaji tasks move ID done --evidence ...).",
		Example: "  kaji tasks board\n  kaji tasks board --column doing,review --priority urgent,high --overdue --json\n  kaji tasks board --repo me/app --attention failed,blocked\n  kaji tasks board --column review --search \"login safari\"",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			for i, c := range columns {
				column, err := protocol.ParseTaskColumn(c)
				if err != nil {
					return err
				}
				columns[i] = column
			}
			req := protocol.TaskBoardRequest{Hosts: hosts.names, Priorities: priorities, Labels: splitTaskLabels(labels), Assignee: assignee, Overdue: overdue, Search: search, Attention: attention, Repos: repos}
			if limit > 0 {
				req.Limits = map[string]int{}
				for _, c := range protocol.TaskColumns {
					req.Limits[c] = limit
				}
			}
			if err := req.Normalize(); err != nil {
				return err
			}
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				b, err := cl.TaskBoard(ctx, req)
				if err != nil {
					return err
				}
				if len(columns) > 0 {
					var kept []protocol.TaskColumn
					for _, c := range columns {
						kept = append(kept, b.Column(c))
					}
					b.Columns = kept
				}
				var ids []string
				for _, c := range b.Columns {
					for _, t := range c.Tasks {
						ids = append(ids, t.ID)
					}
				}
				cmdutil.PrintOutputIDs(b, ids, func() { printTaskBoard(b) })
				warnTaskHosts(cmdutil.Stderr, b.Hosts)
				return nil
			})
		},
	}
	hosts.cmd = cmd
	cmd.Flags().Var(&hosts, "host", "Only tasks of this host (repeatable)")
	cmd.Flags().StringSliceVar(&columns, "column", nil, "Only this column: "+taskColumnsHelp+" (repeatable)")
	cmd.Flags().StringSliceVar(&priorities, "priority", nil, "Only tasks with this priority: "+strings.Join(protocol.TaskPriorities, ", ")+" (repeatable)")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Only tasks with this label (repeatable or comma-separated)")
	cmd.Flags().StringVar(&assignee, "assignee", "", "Only tasks assigned to this owner")
	cmd.Flags().BoolVar(&overdue, "overdue", false, "Only overdue tasks")
	cmd.Flags().StringVar(&search, "search", "", "Only tasks with all of these words in the title, the description, the prompt, the ID or a linked #number")
	cmd.Flags().StringSliceVar(&repos, "repo", nil, "Only tasks with an issue or a pull request in this repository, such as owner/name (repeatable)")
	cmd.Flags().StringSliceVar(&attention, "attention", nil, "Only tasks that need somebody because they are failed, blocked or needs-input (repeatable)")
	cmd.Flags().IntVar(&limit, "limit", 0, fmt.Sprintf("How many tasks of a column to show (default %d)", protocol.MaxTaskColumn))
	return cmd
}

func newTasksExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "export",
		Short:   "Print the whole task board as JSON in a stable format, for programs that keep a copy of it",
		Long:    "Print the whole task board as JSON in the format " + protocol.TaskExportSchema + ", for programs that keep a copy of it. Fields are never renamed or removed within it, and all are always there. The state of a task is Backlog, ToDo, Doing, InReview or Done. revision stays the same while no task changed, and a task that is missing left the board. If the command fails, keep the last copy. Kaji has the board: change a task with kaji tasks create, edit, move and link, not in the copy.",
		Example: "  kaji tasks export\n  kaji tasks export | jq '.tasks[] | select(.state == \"InReview\")'",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				e, err := cl.ExportTasks(ctx)
				if err != nil {
					return err
				}
				ids := make([]string, len(e.Tasks))
				for i, t := range e.Tasks {
					ids[i] = t.ID
				}
				var printErr error
				cmdutil.PrintOutputIDs(e, ids, func() {
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					enc.SetEscapeHTML(false)
					printErr = enc.Encode(e)
				})
				return printErr
			})
		},
	}
}

func splitTaskLabels(raw []string) []string {
	var out []string
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func printTaskBoard(b protocol.TaskBoard) {
	now := time.Now()
	headers := []string{"TASK", "TITLE", "PRIORITY", "ASSIGNEE", "DUE", "LABELS", "STATE", "HOST", "PROVIDER", "SESSION", "PR"}
	columns := make([][][]string, len(b.Columns))
	for i, c := range b.Columns {
		rows := make([][]string, 0, len(c.Tasks))
		for _, t := range c.Tasks {
			pr := "-"
			if p := t.PullRequest(); p != nil {
				pr = strings.TrimSpace(fmt.Sprintf("#%d %s", p.Number, p.State))
			}
			// What needs somebody stands before everything else.
			state := t.Status
			if note, rejected := t.Rejection(); rejected {
				state = "REJECTED"
				if note != "" {
					state += ": " + cmdutil.OneLine(note, 60)
				}
			} else if a := t.Attention(); a != "" {
				state = strings.ToUpper(a)
				if why := t.AttentionText(); why != "" {
					state += ": " + cmdutil.OneLine(why, 60)
				}
			} else if open := t.LeftOpen(); open != "" {
				state += ", left open: " + cmdutil.OneLine(open, 60)
			}
			host := t.HostName
			priority, assignee, labels := "", "", ""
			if t.Card != nil {
				if t.SessionID == "" {
					host = t.Card.Host
				}
				priority = protocol.TaskPriorityName(t.Card.Priority)
				assignee = t.Card.Assignee
				labels = strings.Join(t.Card.Labels, ",")
			}
			rows = append(rows, []string{
				t.ID,
				cmdutil.OrDash(cmdutil.OneLine(cmp.Or(t.Title, t.Prompt), 50)),
				cmdutil.OrDash(priority),
				cmdutil.OrDash(assignee),
				cmdutil.OrDash(taskDue(t, now)),
				cmdutil.OrDash(cmdutil.OneLine(labels, 30)),
				state,
				cmdutil.OrDash(shortHost(host)),
				cmdutil.OrDash(t.Provider),
				cmdutil.OrDash(t.SessionID),
				pr,
			})
		}
		columns[i] = rows
	}
	headers = dropEmpty(headers, columns)
	for i, c := range b.Columns {
		if i > 0 {
			fmt.Println()
		}
		fmt.Printf("%s (%d)\n", protocol.TaskColumnName(c.Name), c.Total)
		if len(columns[i]) == 0 {
			continue
		}
		cmdutil.PrintTable(headers, columns[i])
		if n := c.Total - len(c.Tasks); n > 0 {
			fmt.Printf("%d more\n", n)
		}
	}
}

// shortHost is the first label of a computer's name, or all of an address.
func shortHost(name string) string {
	if _, err := netip.ParseAddr(name); err == nil {
		return name
	}
	first, _, _ := strings.Cut(name, ".")
	return first
}

// dropEmpty takes the columns without a value in any row out of every table, so that the tables stay alike.
func dropEmpty(headers []string, tables [][][]string) []string {
	for col := len(headers) - 1; col >= 0; col-- {
		if slices.ContainsFunc(tables, func(rows [][]string) bool {
			return slices.ContainsFunc(rows, func(row []string) bool { return row[col] != "-" })
		}) {
			continue
		}
		headers = slices.Delete(headers, col, col+1)
		for _, rows := range tables {
			for i := range rows {
				rows[i] = slices.Delete(rows[i], col, col+1)
			}
		}
	}
	return headers
}

func newTasksCreateCmd() *cobra.Command {
	var req protocol.TaskCreateRequest
	var labels []string
	var due string
	cmd := &cobra.Command{
		Use:     "create TITLE",
		Aliases: []string{"add"},
		Short:   "Write a task on the board, before a session works on it",
		Long:    "Write a task on the board, before a session works on it. kaji run --task ID starts one on it, kaji tasks link gives it to a session that exists, and kaji control register KEY starts the task that was written with that --key. A task on the board that has the key already is the answer, so the command can be run again.",
		Example: "  kaji tasks create \"Fix the login redirect\" --body \"It loops on Safari\" --column todo --priority high --assignee Evan --due 2027-01-15 --label auth,safari --issue https://github.com/me/app/issues/7",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			dueAt, err := protocol.ParseTaskDueAt(due, time.Now(), time.Local)
			if err != nil {
				return err
			}
			req.DueAt = dueAt
			req.Labels = splitTaskLabels(labels)
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				var err error
				if req.By, err = taskActor(ctx, cl, req.By); err != nil {
					return err
				}
				req.Title = args[0]
				var old protocol.TaskRecord
				if req.Key != "" {
					if old, err = cl.GetTask(ctx, req.Key); err != nil {
						old = protocol.TaskRecord{} // none has the key yet
					}
				}
				t, err := cl.CreateTask(ctx, req)
				if err == nil && t.ID == old.ID {
					fmt.Fprintf(cmdutil.Stderr, "A task with the key %s is already on the board; nothing was changed\n", req.Key)
				}
				return printChangedTask(t, err)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Body, "body", "", "What is to be done")
	f.StringVar(&req.Column, "column", protocol.TaskColumnBacklog, "backlog or todo")
	f.StringVar(&req.Key, "key", "", "Key of the task, such as an issue ID")
	f.StringVar(&req.Priority, "priority", "", "Priority: "+strings.Join(protocol.TaskPriorities, ", "))
	f.StringArrayVar(&labels, "label", nil, "Label on the task (repeatable or comma-separated)")
	f.StringVar(&req.Assignee, "assignee", "", "Who owns the task")
	f.StringVar(&due, "due", "", "When the task is due: YYYY-MM-DD, YYYY-MM-DD HH:MM, RFC 3339, or a duration like 24h or 3d")
	f.StringVar(&req.FailureReason, "failure", "", "Why the task failed")
	f.StringVar(&req.Provider, "provider", "", "Provider the task is meant for")
	f.StringVar(&req.Model, "model", "", "Model the task is meant for")
	f.StringVar(&req.Host, "on", "", "Host the task is meant for")
	f.StringArrayVar(&req.Issues, "issue", nil, "Address of an issue it is about (repeatable)")
	f.StringArrayVar(&req.PullRequests, "pr", nil, "Address of a pull request for it (repeatable)")
	f.StringVar(&req.By, "by", "", "Who writes it (default: the calling session, else the user of this computer)")
	return cmd
}

func printChangedTask(t protocol.TaskRecord, err error) error {
	if err != nil {
		return err
	}
	cmdutil.PrintOutputIDs(t, []string{t.ID}, func() { printTaskPlace(t) })
	return nil
}

func printTaskPlace(t protocol.TaskRecord) {
	column := protocol.TaskColumnNone
	if t.Card != nil {
		column = t.Card.Column
	}
	fmt.Printf("%s  %s  %s\n", t.ID, protocol.TaskColumnName(column), cmdutil.PlainText(t.Title))
}

func newTasksEditCmd() *cobra.Command {
	var title, body, priority, assignee, due, provider, model, host, blocked, failure, by string
	var labels, issues, prs []string
	var evidence evidenceFlags
	cmd := &cobra.Command{
		Use:     "edit ID",
		Short:   "Change what the board says about a task",
		Long:    "Change what the board says about a task. What is left out stays. --label and --issue replace the list, and passing \"\" clears it. Passing \"\" to --priority, --assignee, --due, --blocked or --failure clears that field. The provider, the model and the host can be changed until a session works on the task.",
		Example: "  kaji tasks edit tk-1a2b --title \"Fix the login redirect on Safari\" --priority high --assignee Evan --due 2027-01-15 --label auth,safari\n  kaji tasks edit tk-1a2b --blocked \"waits for the certificate\"\n  kaji tasks edit tk-1a2b --failure \"signing cert expired\"\n  kaji tasks edit tk-1a2b --evidence \"Verified on Safari 27\" --evidence-url https://example.com/login.png",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			evList := evidence.list()
			req := protocol.TaskUpdateRequest{ID: args[0], PullRequests: prs, Evidence: evList}
			changed := len(prs) > 0 || len(evList) > 0
			for name, to := range map[string]struct {
				field **string
				value *string
			}{
				"title":    {&req.Title, &title},
				"body":     {&req.Body, &body},
				"priority": {&req.Priority, &priority},
				"assignee": {&req.Assignee, &assignee},
				"provider": {&req.Provider, &provider},
				"model":    {&req.Model, &model},
				"on":       {&req.Host, &host},
				"blocked":  {&req.Blocked, &blocked},
				"failure":  {&req.FailureReason, &failure},
			} {
				if cmd.Flags().Changed(name) {
					*to.field, changed = to.value, true
				}
			}
			if cmd.Flags().Changed("label") {
				parsed := splitTaskLabels(labels)
				if parsed == nil {
					parsed = []string{}
				}
				req.Labels, changed = &parsed, true
			}
			if cmd.Flags().Changed("due") {
				if strings.TrimSpace(due) == "" {
					req.ClearDueAt, changed = true, true
				} else {
					dueAt, err := protocol.ParseTaskDueAt(due, time.Now(), time.Local)
					if err != nil {
						return err
					}
					req.DueAt, changed = dueAt, true
				}
			}
			if cmd.Flags().Changed("issue") {
				req.Issues, changed = &issues, true
			}
			if !changed {
				return errors.New("say what to change; see kaji tasks edit --help")
			}
			return updateTask(req, by)
		},
	}
	f := cmd.Flags()
	f.StringVar(&title, "title", "", "New title")
	f.StringVar(&body, "body", "", "New description")
	f.StringVar(&priority, "priority", "", "Priority: "+strings.Join(protocol.TaskPriorities, ", ")+"; an empty text clears it")
	f.StringArrayVar(&labels, "label", nil, "Label on the task (repeatable or comma-separated); \"\" clears them")
	f.StringVar(&assignee, "assignee", "", "Who owns the task; an empty text clears it")
	f.StringVar(&due, "due", "", "When the task is due: YYYY-MM-DD, YYYY-MM-DD HH:MM, RFC 3339, or duration; an empty text clears it")
	f.StringVar(&provider, "provider", "", "Provider the task is meant for")
	f.StringVar(&model, "model", "", "Model the task is meant for")
	f.StringVar(&host, "on", "", "Host the task is meant for")
	f.StringVar(&blocked, "blocked", "", "What stops the task; an empty text ends that")
	f.StringVar(&failure, "failure", "", "Why the task failed; an empty text clears it")
	f.StringArrayVar(&issues, "issue", nil, "Address of an issue it is about (repeatable)")
	f.StringArrayVar(&prs, "pr", nil, "Address of another pull request for it (repeatable)")
	evidence.bind(cmd)
	f.StringVar(&by, "by", "", "Who changes it (default: the calling session, else the user of this computer)")
	return cmd
}

func updateTask(req protocol.TaskUpdateRequest, by string) error {
	return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
		var err error
		if req.By, err = taskActor(ctx, cl, by); err != nil {
			return err
		}
		t, err := cl.UpdateTask(ctx, req)
		return printChangedTask(t, err)
	})
}

// evidenceFlags are --evidence and --evidence-url of the commands that record acceptance evidence.
type evidenceFlags struct{ texts, urls []string }

func (e *evidenceFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&e.texts, "evidence", nil, "What was checked and what it showed (repeatable)")
	cmd.Flags().StringArrayVar(&e.urls, "evidence-url", nil, "Address of a screenshot, a report or a test run that shows it (repeatable)")
}

func (e *evidenceFlags) list() (out []protocol.TaskEvidence) {
	n := max(len(e.texts), len(e.urls))
	for i := range n {
		var ev protocol.TaskEvidence
		if i < len(e.texts) {
			ev.Text = e.texts[i]
		}
		if i < len(e.urls) {
			ev.URL = e.urls[i]
		}
		out = append(out, ev)
	}
	return out
}

func newTasksMoveCmd() *cobra.Command {
	var evidence evidenceFlags
	var by string
	cmd := &cobra.Command{
		Use:     "move ID... COLUMN",
		Short:   "Move tasks to another column of the board",
		Long:    "Move tasks to backlog, todo, doing, review or done. A task is done only with acceptance evidence: a merge or a rollout leaves it in review. The column none takes it off the board and leaves its record in the ledger. Each task is moved by itself: one that is refused does not stop the others, and the command fails then.",
		Example: "  kaji tasks move tk-1a2b tk-3c4d todo\n  kaji tasks move tk-1a2b done --evidence \"Signed in on Safari 27\" --evidence-url https://example.com/login.png",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			last := len(args) - 1
			column, err := protocol.ParseTaskColumn(args[last])
			if err != nil {
				return err
			}
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				who, err := taskActor(ctx, cl, by)
				if err != nil {
					return err
				}
				return eachTask(taskRefs{ids: args[:last], many: last > 1}, nil, func(id string) (protocol.TaskRecord, error) {
					ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmdutil.RequestTimeout)
					defer cancel()
					return cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: id, Column: column, Evidence: evidence.list(), By: who})
				}, printTaskPlace, func(protocol.TaskRecord) {})
			})
		},
	}
	evidence.bind(cmd)
	cmd.Flags().StringVar(&by, "by", "", "Who moves it (default: the calling session, else the user of this computer)")
	return cmd
}

func newTasksLinkCmd() *cobra.Command {
	var session, by string
	cmd := &cobra.Command{
		Use:     "link ID --session SESSION",
		Short:   "Give a task of the board to a session that exists, on any host",
		Long:    "Give a task of the board to a session that exists, on any host. The session's own record becomes that of the task, with its host, provider and pull requests, and moves the task from then on. Pull requests and issues are linked with kaji tasks edit.",
		Example: "  kaji tasks link tk-1a2b --session se-4ecab949",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				who, err := taskActor(ctx, cl, by)
				if err != nil {
					return err
				}
				t, err := cl.LinkTask(ctx, protocol.TaskLinkRequest{ID: args[0], SessionID: session, By: who})
				return printChangedTask(t, err)
			})
		},
	}
	cmd.Flags().StringVar(&session, "session", "", "The session that works on it")
	_ = cmd.MarkFlagRequired("session")
	cmd.Flags().StringVar(&by, "by", "", "Who links it (default: the calling session, else the user of this computer)")
	return cmd
}

// takenTask is what a run takes over from the task of the board it works on.
type takenTask struct {
	id, prompt string
	// server is the serverId of the computer the task is meant for, when that is another one and the user named none.
	server string
}

// takeTask reads the task that o names and gives the run what the user left out: the prompt when unsaid is set, the provider, the model and the computer.
func takeTask(cmd *cobra.Command, o *runOptions, unsaid bool) (taken takenTask, err error) {
	// Any daemon of the fleet has the board. The one of --on may be "auto".
	on := cmdutil.FlagOn
	cmdutil.FlagOn = ""
	defer func() {
		if cmdutil.FlagOn = on; taken.server != "" {
			cmdutil.FlagOn = onAuto
		}
	}()
	err = withTaskBoard(func(ctx context.Context, cl *client.Client) error {
		t, err := cl.GetTask(ctx, o.task)
		if err != nil {
			return err
		}
		if err := t.CheckAgain(); err != nil {
			return err
		}
		taken.id = t.ID
		var took []string
		if unsaid {
			if taken.prompt = t.StartPrompt(); taken.prompt == "" {
				return fmt.Errorf("the task %s says nothing to do; give a prompt", t.ID)
			}
			took = append(took, "the prompt")
		}
		flags := cmd.Flags()
		if t.Provider != "" && o.profile == "" && !flags.Changed("provider") {
			if err := flags.Set("provider", t.Provider); err != nil {
				return err
			}
			took = append(took, "provider "+t.Provider)
			if t.Model != "" && !flags.Changed("model") {
				if err := flags.Set("model", t.Model); err != nil {
					return err
				}
				took = append(took, "model "+t.Model)
			}
		}
		if info := cl.ServerInfo(); on == "" && o.workspace == "" && t.SessionID == "" && t.Card != nil && t.Card.Host != "" && t.Card.Host != info.Name && t.Card.Host != info.Hostname && t.Card.Host != info.ServerID {
			list, err := cl.ListTasks(ctx, protocol.TaskListRequest{Limit: 1})
			if err != nil {
				return err
			}
			for _, h := range list.Hosts {
				if t.Card.Host == h.Name || t.Card.Host == h.HostID || t.Card.Host == h.ServerID {
					taken.server = h.ServerID
				}
			}
			if taken.server == "" {
				return fmt.Errorf("the task %s is meant for %s, which is not connected; choose another computer with --on or kaji tasks edit --on", t.ID, t.Card.Host)
			}
			took = append(took, "host "+t.Card.Host)
		}
		if len(took) > 0 && !cmdutil.FlagQuiet {
			fmt.Fprintf(cmdutil.Stderr, "From the task %s: %s\n", t.ID, strings.Join(took, ", "))
		}
		return nil
	})
	return taken, err
}

// runTaskLabel is the label that has a new session work on the task of the board with this ID, which a session that ended may have worked on before.
func runTaskLabel(ctx context.Context, cl *client.Client, id string) (string, error) {
	t, err := cl.GetTask(ctx, id)
	if err != nil {
		return "", err
	}
	if t.SessionID == "" && t.Status != protocol.TaskArchived {
		return t.ID, t.CheckAgain()
	}
	if !cl.ServerInfo().Features.TaskAgain {
		return "", fmt.Errorf("the session %s worked on the task %s, and the daemon %s cannot give it to another one; update it first", t.SessionID, t.ID, cl.ServerInfo().Version)
	}
	by, err := taskActor(ctx, cl, "")
	if err != nil {
		return "", err
	}
	again, err := cl.StartTaskAgain(ctx, protocol.TaskAgainRequest{ID: t.ID, By: by})
	if err == nil && again.ID != t.ID && !cmdutil.FlagQuiet {
		fmt.Fprintf(cmdutil.Stderr, "The task goes on as %s, as %s keeps the record of %s\n", again.ID, cmp.Or(t.HostName, "the other computer"), t.ID)
	}
	return again.ID, err
}
