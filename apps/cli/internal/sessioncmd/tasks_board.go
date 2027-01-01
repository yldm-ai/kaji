//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strings"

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
	var columns []string
	cmd := &cobra.Command{
		Use:     "board",
		Short:   "Show the task board: Backlog, To Do, Doing, In Review and Done",
		Long:    "Show the task board. Every task that is given to a session enters it by itself and moves with the session: to Doing while it works or waits for an answer, and to In Review when it ended, failed or its pull request was merged. It is done only once somebody accepted it with evidence (kaji tasks move ID done --evidence ...).",
		Example: "  kaji tasks board\n  kaji tasks board --column doing,review --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			for i, c := range columns {
				column, err := protocol.ParseTaskColumn(c)
				if err != nil {
					return err
				}
				columns[i] = column
			}
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				b, err := cl.TaskBoard(ctx, protocol.TaskBoardRequest{Hosts: hosts.names})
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

func printTaskBoard(b protocol.TaskBoard) {
	for i, c := range b.Columns {
		if i > 0 {
			fmt.Println()
		}
		fmt.Printf("%s (%d)\n", protocol.TaskColumnName(c.Name), c.Total)
		if len(c.Tasks) == 0 {
			continue
		}
		rows := make([][]string, 0, len(c.Tasks))
		for _, t := range c.Tasks {
			pr := "-"
			if p := t.PullRequest(); p != nil {
				pr = strings.TrimSpace(fmt.Sprintf("#%d %s", p.Number, p.State))
			}
			// What needs somebody stands before everything else.
			state := t.Status
			if a := t.Attention(); a != "" {
				state = strings.ToUpper(a)
				if why := t.AttentionText(); why != "" {
					state += ": " + cmdutil.OneLine(why, 60)
				}
			}
			host := t.HostName
			if t.SessionID == "" && t.Card != nil {
				host = t.Card.Host
			}
			rows = append(rows, []string{t.ID, cmdutil.OrDash(cmdutil.OneLine(cmp.Or(t.Title, t.Prompt), 50)), state, cmdutil.OrDash(host), cmdutil.OrDash(t.Provider), cmdutil.OrDash(t.SessionID), pr})
		}
		cmdutil.PrintTable([]string{"TASK", "TITLE", "STATE", "HOST", "PROVIDER", "SESSION", "PR"}, rows)
		if n := c.Total - len(c.Tasks); n > 0 {
			fmt.Printf("%d more\n", n)
		}
	}
}

func newTasksCreateCmd() *cobra.Command {
	var req protocol.TaskCreateRequest
	cmd := &cobra.Command{
		Use:     "create TITLE",
		Aliases: []string{"add"},
		Short:   "Write a task on the board, before a session works on it",
		Long:    "Write a task on the board, before a session works on it. kaji run --task ID starts one on it, kaji tasks link gives it to a session that exists, and kaji control register KEY starts the task that was written with that --key. A task on the board that has the key already is the answer, so the command can be run again.",
		Example: "  kaji tasks create \"Fix the login redirect\" --body \"It loops on Safari\" --column todo --issue https://github.com/me/app/issues/7",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withTaskBoard(func(ctx context.Context, cl *client.Client) error {
				var err error
				if req.By, err = taskActor(ctx, cl, req.By); err != nil {
					return err
				}
				req.Title = args[0]
				t, err := cl.CreateTask(ctx, req)
				return printChangedTask(t, err)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Body, "body", "", "What is to be done")
	f.StringVar(&req.Column, "column", protocol.TaskColumnBacklog, "backlog or todo")
	f.StringVar(&req.Key, "key", "", "Key of the task, such as an issue ID")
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
	cmdutil.PrintOutputIDs(t, []string{t.ID}, func() {
		column := protocol.TaskColumnNone
		if t.Card != nil {
			column = t.Card.Column
		}
		fmt.Printf("%s  %s  %s\n", t.ID, protocol.TaskColumnName(column), cmdutil.PlainText(t.Title))
	})
	return nil
}

func newTasksEditCmd() *cobra.Command {
	var title, body, provider, model, host, blocked, by string
	var issues, prs []string
	cmd := &cobra.Command{
		Use:     "edit ID",
		Short:   "Change what the board says about a task",
		Long:    "Change what the board says about a task. What is left out stays. --issue replaces the linked issues, and --issue \"\" removes them. The provider, the model and the host can be changed until a session works on the task.",
		Example: "  kaji tasks edit tk-1a2b --title \"Fix the login redirect on Safari\" --pr https://github.com/me/app/pull/8\n  kaji tasks edit tk-1a2b --blocked \"waits for the certificate\"\n  kaji tasks edit tk-1a2b --blocked \"\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.TaskUpdateRequest{ID: args[0], PullRequests: prs}
			changed := len(prs) > 0
			for name, to := range map[string]struct {
				field **string
				value *string
			}{"title": {&req.Title, &title}, "body": {&req.Body, &body}, "provider": {&req.Provider, &provider}, "model": {&req.Model, &model}, "on": {&req.Host, &host}, "blocked": {&req.Blocked, &blocked}} {
				if cmd.Flags().Changed(name) {
					*to.field, changed = to.value, true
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
	f.StringVar(&provider, "provider", "", "Provider the task is meant for")
	f.StringVar(&model, "model", "", "Model the task is meant for")
	f.StringVar(&host, "on", "", "Host the task is meant for")
	f.StringVar(&blocked, "blocked", "", "What stops the task; an empty text ends that")
	f.StringArrayVar(&issues, "issue", nil, "Address of an issue it is about (repeatable)")
	f.StringArrayVar(&prs, "pr", nil, "Address of another pull request for it (repeatable)")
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

// evidenceFlags are --evidence and --evidence-url of the commands that accept a task.
type evidenceFlags struct{ texts, urls []string }

func (e *evidenceFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&e.texts, "evidence", nil, "What was checked and what it showed (repeatable)")
	cmd.Flags().StringArrayVar(&e.urls, "evidence-url", nil, "Address of a screenshot, a report or a test run that shows it (repeatable)")
}

func (e *evidenceFlags) list() (out []protocol.TaskEvidence) {
	for _, t := range e.texts {
		out = append(out, protocol.TaskEvidence{Text: t})
	}
	for _, u := range e.urls {
		out = append(out, protocol.TaskEvidence{URL: u})
	}
	return out
}

func newTasksMoveCmd() *cobra.Command {
	var evidence evidenceFlags
	var by string
	cmd := &cobra.Command{
		Use:     "move ID COLUMN",
		Short:   "Move a task to another column of the board",
		Long:    "Move a task to backlog, todo, doing, review or done. A task is done only with acceptance evidence: a merge or a rollout leaves it in review. The column none takes it off the board and leaves its record in the ledger.",
		Example: "  kaji tasks move tk-1a2b todo\n  kaji tasks move tk-1a2b done --evidence \"Signed in on Safari 27\" --evidence-url https://example.com/login.png",
		Args:    cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			column, err := protocol.ParseTaskColumn(args[1])
			if err != nil {
				return err
			}
			return updateTask(protocol.TaskUpdateRequest{ID: args[0], Column: column, Evidence: evidence.list()}, by)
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

// runTaskLabel is the label that has a new session work on the task ref of the board.
func runTaskLabel(ctx context.Context, cl *client.Client, ref string) (string, error) {
	if !cl.ServerInfo().Features.TaskBoard {
		return "", fmt.Errorf("the daemon %s has no task board; update it first", cl.ServerInfo().Version)
	}
	t, err := cl.GetTask(ctx, ref)
	switch {
	case err != nil:
		return "", err
	case t.SessionID != "":
		return "", fmt.Errorf("the session %s works on the task %s already; write to it with kaji session send", t.SessionID, t.ID)
	case t.Status == protocol.TaskArchived:
		return "", fmt.Errorf("the task %s was put away", t.ID)
	}
	return t.ID, nil
}
