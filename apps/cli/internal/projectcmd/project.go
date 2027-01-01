//go:build !js

package projectcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- project ---

func findProject(ctx context.Context, cl *client.Client, id string) (protocol.Project, error) {
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return protocol.Project{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return protocol.Project{}, fmt.Errorf("project not found: %s", id)
}

func printProjects(list []protocol.Project) {
	cmdutil.PrintOutput(list, func() {
		rows := make([][]string, len(list))
		for i, p := range list {
			rows[i] = []string{p.ID, p.Name, p.Path}
		}
		cmdutil.PrintList([]string{"PROJECT ID", "NAME", "PATH"}, rows, "No projects.")
	})
}

func NewProjectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Project management commands"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListProjects(ctx)
				if err != nil {
					return err
				}
				printProjects(list)
				return nil
			})
		},
	}

	createCmd := &cobra.Command{
		Use:     "add [path]",
		Aliases: []string{"create"},
		Short:   "Register a project directory (default: current directory)",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			abs, err := cmdutil.WorkingDir(path)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: abs})
				if err != nil {
					return err
				}
				printProjects([]protocol.Project{p})
				return nil
			})
		},
	}

	var resetName bool
	renameCmd := &cobra.Command{
		Use:   "rename <project-id> [name]",
		Short: "Set a project's display name (--reset uses the directory name)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 2 {
				name = strings.TrimSpace(args[1])
			}
			if resetName == (name != "") {
				return errors.New("provide either a new name or --reset")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if resetName {
					p, err := findProject(ctx, cl, args[0])
					if err != nil {
						return err
					}
					name = protocol.PathName(p.Path)
				}
				p, err := cl.RenameProject(ctx, args[0], name)
				if err != nil {
					return err
				}
				printProjects([]protocol.Project{p})
				return nil
			})
		},
	}
	renameCmd.Flags().BoolVar(&resetName, "reset", false, "Clear the custom name and use the directory name")

	deleteCmd := &cobra.Command{
		Use:   "delete <project-id>",
		Short: "Delete a project and archive its workspaces (worktrees stay on disk)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				if _, err := findProject(ctx, cl, args[0]); err != nil {
					return err
				}
				wss, err := cl.ListWorkspaces(ctx, false)
				if err != nil {
					return err
				}
				archived := 0
				for _, w := range wss {
					if w.ProjectID != args[0] || w.Archived {
						continue
					}
					if _, err := cl.ArchiveWorkspace(ctx, w.ID, false, false); err != nil {
						return fmt.Errorf("archive workspace %s: %w", w.ID, err)
					}
					archived++
				}
				if err := cl.RemoveProject(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"projectId": args[0], "status": "deleted", "archivedWorkspaces": archived}, func() {
					fmt.Printf("Deleted project %s (%d workspace(s) archived)\n", args[0], archived)
				})
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, createCmd, renameCmd, deleteCmd)
	addProjectImportCommands(cmd)
	addProjectShellCommands(cmd)
	addProjectSettingsCommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// --- workspace ---

func printWorkspaces(list []protocol.Workspace) {
	cmdutil.PrintOutput(list, func() {
		rows := make([][]string, len(list))
		for i, w := range list {
			rows[i] = []string{w.ID, w.Title, cmdutil.OrDash(w.CurrentBranch()), w.Cwd}
		}
		cmdutil.PrintList([]string{"WORKSPACE ID", "TITLE", "BRANCH", "CWD"}, rows, "No workspaces.")
		for _, w := range list {
			if w.WorktreeRemovalError != nil {
				fmt.Fprintf(os.Stderr, "\n%s: %s\n", w.ID, worktreeRemovalNote(w.ID, *w.WorktreeRemovalError))
			}
		}
	})
}

// worktreeRemovalNote says why the worktree of an archived workspace is still on disk and how to try again.
func worktreeRemovalNote(workspaceID string, e protocol.WorktreeRemovalError) string {
	what := "the worktree could not be deleted"
	if e.Partial {
		what = "the worktree could not be deleted completely, some of its files may be gone"
	}
	retry := "kaji workspace archive " + workspaceID + cmdutil.OnArg() + " --remove-worktree"
	if e.Force {
		retry += " --force"
	}
	return fmt.Sprintf("%s: %s\nTry again with: %s", what, strings.TrimSpace(e.Message), retry)
}

func NewWorkspaceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workspace", Short: "Workspace management commands"}

	var includeArchived bool
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List active workspaces",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListWorkspaces(ctx, includeArchived)
				if err != nil {
					return err
				}
				printWorkspaces(list)
				return nil
			})
		},
	}
	lsCmd.Flags().BoolVarP(&includeArchived, "all", "a", false, "Include archived workspaces")

	var path, project, title, isolation, mode, slug, newBranch, base, branch, parent, fixes string
	var prNumber int
	var issue issueStart
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace for a directory, optionally in a new git worktree",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := issue.check(); err != nil {
				return err
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), prNumber); err != nil {
				return err
			}
			cwd := path
			if cwd != "" || project == "" {
				abs, err := cmdutil.WorkingDir(cwd)
				if err != nil {
					return err
				}
				cwd = abs
			}
			if isolation == "" && (mode != "" || slug != "" || newBranch != "" || base != "" || branch != "" || prNumber > 0 || issue.issue.Ref != "") {
				isolation = "worktree"
			}
			req, err := cmdutil.WorkspaceRequest("--isolation", "--mode", cwd, title, isolation, mode, slug, newBranch, base, branch, prNumber)
			if err != nil {
				return err
			}
			req.ProjectID = project
			req.FixesTask = strings.TrimSpace(fixes)
			req.ParentWorkspaceID = strings.TrimSpace(parent)
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				req.CallerSessionID = cmdutil.ResolveCallerSessionID(ctx, cl)
				if issue.issue.Ref != "" {
					if err := issue.apply(ctx, cl, &req); err != nil {
						return err
					}
				}
				resp, err := cl.CreateWorkspace(ctx, req)
				if err != nil {
					return err
				}
				printWorkspaces([]protocol.Workspace{resp.Workspace})
				cmdutil.NoteOtherBranch(req, resp.Workspace)
				cmdutil.WarnUntrusted(resp.Workspace)
				return issue.report(resp)
			})
		},
	}
	cf := createCmd.Flags()
	cf.StringVar(&path, "path", "", "Local directory (default: current, or the project's path with --project)")
	cf.StringVar(&project, "project", "", "Existing project ID")
	cf.StringVar(&title, "title", "", "Workspace title")
	cf.StringVar(&isolation, "isolation", "", "local or worktree (implied by worktree options)")
	cf.StringVar(&mode, "mode", "", "Worktree mode: branch-off, checkout-branch or checkout-pr")
	cf.StringVar(&slug, "worktree-slug", "", "Managed worktree directory slug")
	cmdutil.BranchVar(cf, &newBranch, "new-branch", "New branch name (branch-off), or a name for the checked-out branch (checkout-pr)")
	cmdutil.BranchVar(cf, &base, "base", "Base ref (branch-off)")
	cmdutil.BranchVar(cf, &branch, "branch", "Existing branch (checkout-branch)")
	cf.IntVar(&prNumber, "pr-number", 0, "Pull request number (checkout-pr)")
	cf.StringVar(&parent, "parent", "", "Nest the workspace under this workspace ID (same project)")
	cf.StringVar(&fixes, "fixes", "", "The work repairs this task, which is In Review or was rejected; such work starts while new work is paused")
	issue.bind(cf)
	createCmd.MarkFlagsMutuallyExclusive("issue", "pr-number")

	var resetTitle bool
	renameCmd := &cobra.Command{
		Use:   "rename <workspace-id> [title]",
		Short: "Set a workspace's title (--reset reverts to the branch or directory name)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			newTitle := ""
			if len(args) == 2 {
				newTitle = strings.TrimSpace(args[1])
			}
			if resetTitle == (newTitle != "") {
				return errors.New("provide either a new title or --reset")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				// An empty title makes the daemon revert to the branch or directory name, which Kaji owns again.
				w, err := cl.RenameWorkspace(ctx, args[0], newTitle)
				if err != nil {
					return err
				}
				printWorkspaces([]protocol.Workspace{w})
				return nil
			})
		},
	}
	renameCmd.Flags().BoolVar(&resetTitle, "reset", false, "Revert to the branch or directory name")

	cmd.AddCommand(lsCmd, createCmd, renameCmd)
	// archive, setup, recovery and restore come from the workspace lifecycle commands.
	addWorkspaceLifecycleCommands(cmd)
	cmd.AddCommand(newWorkspaceSnoozeCmd(), newWorkspaceMuteCmd(), newWorkspaceLabelCmd())
	cmd.AddCommand(newWorkspaceSetCmd(), newWorkspaceCurrentCmd(), newWorkspaceTitleCmd())
	cmd.AddCommand(newWorkspaceShipCmd(), newWorkspaceRestackCmd(), newWorkspaceRestacksCmd(), newWorkspaceRestackResolveCmd())
	cmd.AddCommand(newWorkspaceBaseCmd())
	addWorkspaceOrganizeCommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// --- permit ---

type PendingPermission struct {
	ID          string `json:"id"`
	SessionID   string `json:"sessionId"`
	Tool        string `json:"tool"`
	Description string `json:"description"`
	// Command and File are what the tool would run or touch. The agent wrote the description, so it is no substitute for them.
	Command string `json:"command,omitempty"`
	File    string `json:"file,omitempty"`
	// Input is all that the agent hands to the tool.
	Input map[string]any `json:"input,omitempty"`
	cmdutil.RequestHost
}

// operation is the request on one line as its terminal shows it: the whole command or file, or the description of a tool that has neither. Characters that would move the cursor or not be seen are written out, so that nothing hides a part of it.
func (p PendingPermission) operation() string {
	text := cmdutil.FirstNonEmpty(p.Command, p.File, p.Description)
	return cmdutil.Visible(cmdutil.OneLine(text, utf8.RuneCountInString(text)))
}

func collectPermissions(sessions []protocol.SessionSnapshot) []PendingPermission {
	var out []PendingPermission
	for _, a := range sessions {
		for _, p := range a.PendingPermissions {
			out = append(out, PendingPermission{
				ID:          p.ID,
				SessionID:   a.ID,
				Tool:        p.ToolName,
				Description: cmdutil.FirstNonEmpty(p.Description, p.Command, p.FilePath, p.Title),
				Command:     p.Command,
				File:        p.FilePath,
				Input:       p.Input,
			})
		}
	}
	return out
}

// permissionArg returns the permission ID of a permit command, "" when none was given. An empty one is refused, because without an ID every pending request is answered.
func permissionArg(args []string, all bool) (string, error) {
	switch {
	case len(args) < 2:
		return "", nil
	case all:
		return "", errors.New("pass either a permission ID or --all, not both")
	case strings.TrimSpace(args[1]) == "":
		return "", errors.New("the permission ID is empty")
	}
	return strings.TrimSpace(args[1]), nil
}

// selectPermissions picks the requests to answer: all of them, or the one matching reqID (exact or a unique prefix).
func selectPermissions(pending []protocol.SessionPermissionRequest, reqID string, all bool) ([]protocol.SessionPermissionRequest, error) {
	if all || reqID == "" {
		return pending, nil
	}
	var found []protocol.SessionPermissionRequest
	ids := make([]string, len(pending))
	for i, p := range pending {
		if p.ID == reqID {
			return []protocol.SessionPermissionRequest{p}, nil
		}
		if strings.HasPrefix(p.ID, reqID) {
			found = append(found, p)
		}
		ids[i] = p.ID
	}
	switch len(found) {
	case 0:
	case 1:
		return found, nil
	default:
		return nil, fmt.Errorf("permission request %q is ambiguous (available: %s)", reqID, strings.Join(ids, ", "))
	}
	return nil, fmt.Errorf("permission request not found: %s (available: %s)", reqID, strings.Join(ids, ", "))
}

// waitingPermission finds the session in which the permission id waits, for a command that names no session. Only the whole ID counts: a part of it must not allow something by accident. notFound is the answer when nothing waits under it.
func waitingPermission(ctx context.Context, cl *client.Client, id string, notFound error) (protocol.SessionSnapshot, error) {
	sessions, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	var found []protocol.SessionSnapshot
	var ids []string
	for _, a := range sessions {
		if slices.ContainsFunc(a.PendingPermissions, func(p protocol.SessionPermissionRequest) bool { return p.ID == id }) {
			found, ids = append(found, a), append(ids, a.ID)
		}
	}
	switch len(found) {
	case 0:
		return protocol.SessionSnapshot{}, fmt.Errorf("%w; no permission with this ID waits either, see \"kaji permit ls%s\"", notFound, cmdutil.OnArg())
	case 1:
		return found[0], nil
	}
	return protocol.SessionSnapshot{}, fmt.Errorf("permission %s waits in %d sessions, so give the session before it: %s", id, len(found), strings.Join(ids, ", "))
}

type permitResult struct {
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId"`
	Tool      string `json:"tool"`
	Result    string `json:"result"`
}

// errNoPermission asks for what kaji permit deny needs.
var errNoPermission = errors.New("permission ID is required unless --all is specified")

// respondPermissions answers the pending requests that reqID and all choose. ref is their session, or a permission ID when reqID is empty. With one they have to be a single request, and with named no request is answered that was not chosen by its ID or all.
func respondPermissions(ref, reqID string, all, one, named bool, build func(last bool) protocol.PermissionResponseRequest, result string) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		a, err := cmdutil.ResolveSession(ctx, cl, ref)
		if id := strings.TrimSpace(ref); err != nil && id != "" && reqID == "" {
			if a, err = waitingPermission(ctx, cl, id, err); err == nil && all {
				return errors.New("--all takes a session, not a permission")
			}
			reqID = id
		}
		if err != nil {
			return err
		}
		if named && reqID == "" && !all {
			return errNoPermission
		}
		if len(a.PendingPermissions) == 0 {
			return fmt.Errorf("no pending permissions for session %s", a.ID)
		}
		targets, err := selectPermissions(a.PendingPermissions, reqID, all)
		if err != nil {
			return err
		}
		if one && len(targets) > 1 {
			return fmt.Errorf("--input is for one request, but %d are pending; give the permission ID too (see \"kaji permit ls%s\")", len(targets), cmdutil.OnArg())
		}
		var results []permitResult
		for i, p := range targets {
			// Interrupting stops the turn and cancels every other pending request, so only the last response carries it.
			req := build(i == len(targets)-1)
			req.SessionID = a.ID
			req.PermissionID = p.ID
			if err := cl.ResolvePermission(ctx, req); err != nil {
				return fmt.Errorf("respond to %s: %w (use \"kaji permit ls%s\" to check whether it is still pending)", p.ID, err, cmdutil.OnArg())
			}
			results = append(results, permitResult{RequestID: p.ID, SessionID: a.ID, Tool: p.ToolName, Result: result})
		}
		cmdutil.PrintOutput(results, func() {
			rows := make([][]string, len(results))
			for i, r := range results {
				rows[i] = []string{r.RequestID, r.SessionID, r.Tool, r.Result}
			}
			cmdutil.PrintTable([]string{"REQUEST ID", "SESSION", "TOOL", "RESULT"}, rows)
		})
		return nil
	})
}

func printPermissionRules(rules []protocol.PermissionRule) {
	if rules == nil {
		rules = []protocol.PermissionRule{}
	}
	cmdutil.PrintOutput(rules, func() {
		if len(rules) == 0 {
			fmt.Println("Nothing is allowed for the rest of the session.")
			return
		}
		rows := make([][]string, len(rules))
		for i, r := range rules {
			covers := "with any arguments"
			switch {
			case r.Command == "":
				covers = "whatever it runs"
			case r.Exact:
				covers = "exactly this command"
			}
			rows[i] = []string{r.ID, cmdutil.OneLine(cmp.Or(r.Command, r.Tool), 60), covers}
		}
		cmdutil.PrintTable([]string{"RULE", "ALLOWED", "COVERS"}, rows)
	})
}

func NewPermitCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "permit", Short: "Manage pending session permission requests"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List all pending permissions",
		Long:  "List all pending permissions of the daemon, and on the control computer those of the connected hosts too. Answer one of a host with --on and its name.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				var items []PendingPermission
				if err := cmdutil.EachAskingHost(ctx, cl, func(h cmdutil.RequestHost, sessions []protocol.SessionSnapshot) {
					for _, p := range collectPermissions(sessions) {
						p.RequestHost = h
						items = append(items, p)
					}
				}); err != nil {
					return err
				}
				cmdutil.PrintOutput(items, func() {
					if len(items) == 0 {
						fmt.Println("No pending permissions.")
						return
					}
					rows := make([][]string, len(items))
					for i, p := range items {
						rows[i] = []string{p.SessionID, p.ID, cmdutil.OrDash(p.HostName), p.Tool, cmdutil.OrDash(p.operation())}
					}
					cmdutil.PrintTable([]string{"SESSION", "REQ_ID", "HOST", "TOOL", "OPERATION"}, rows)
				})
				return nil
			})
		},
	}

	var allowAll, always bool
	var input, scope string
	allowCmd := &cobra.Command{
		Use:   "allow <session-id> [permission-id]",
		Short: "Allow a pending permission (all pending ones of a session when no ID is given)",
		Long:  "Allow a pending permission, or all pending ones of a session when no permission ID is given. The permission ID may also stand alone: the session it waits in is found by it.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var updated map[string]any
			if input != "" {
				if err := jsonv2.Unmarshal([]byte(input), &updated, jsonv1.DefaultOptionsV1()); err != nil {
					return fmt.Errorf("invalid JSON for --input: %w", err)
				}
			}
			reqID, err := permissionArg(args, allowAll)
			if err != nil {
				return err
			}
			switch {
			case scope != protocol.PermissionScopeTool && scope != protocol.PermissionScopeCommand:
				return fmt.Errorf("invalid --scope %q (use %s or %s)", scope, protocol.PermissionScopeTool, protocol.PermissionScopeCommand)
			case cmd.Flags().Changed("scope") && !always:
				return errors.New("--scope needs --always")
			}
			answer := protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowOnce, UpdatedInput: updated}
			if always {
				answer.Decision, answer.Scope = protocol.PermissionAllowAlways, scope
			}
			return respondPermissions(args[0], reqID, allowAll, input != "", false, func(bool) protocol.PermissionResponseRequest {
				return answer
			}, "allowed")
		},
	}
	allowCmd.Flags().BoolVar(&allowAll, "all", false, "Allow all pending permissions for this session")
	allowCmd.Flags().StringVar(&input, "input", "", "Modified tool input parameters (JSON object), for one request")
	allowCmd.Flags().BoolVar(&always, "always", false, "Do not ask again for the rest of the session (see --scope)")
	allowCmd.Flags().StringVar(&scope, "scope", protocol.PermissionScopeTool, "What --always covers: tool (whatever the tool runs) or command (what this shell command does, e.g. \"go test\")")

	var denyAll, interrupt bool
	var message string
	denyCmd := &cobra.Command{
		Use:   "deny <session-id> [permission-id]",
		Short: "Deny a pending permission",
		Long:  "Deny a pending permission, or all pending ones of a session with --all. The permission ID may also stand alone: the session it waits in is found by it.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			reqID, err := permissionArg(args, denyAll)
			if err != nil {
				return err
			}
			return respondPermissions(args[0], reqID, denyAll, false, true, func(last bool) protocol.PermissionResponseRequest {
				return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: message, Interrupt: interrupt && last}
			}, "denied")
		},
	}
	denyCmd.Flags().BoolVar(&denyAll, "all", false, "Deny all pending permissions for this session")
	denyCmd.Flags().StringVar(&message, "message", "", "Denial reason passed to the session")
	denyCmd.Flags().BoolVar(&interrupt, "interrupt", false, "Stop the session after denial")

	rulesCmd := &cobra.Command{
		Use:   "rules <session-id>",
		Short: "List what is allowed for the rest of a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				printPermissionRules(a.PermissionRules)
				return nil
			})
		},
	}

	var revokeAll bool
	revokeCmd := &cobra.Command{
		Use:   "revoke <session-id> [rule-id]",
		Short: "Ask again about something that was allowed for the rest of a session",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 2) == revokeAll {
				return errors.New("give either a rule ID (see \"kaji permit rules\") or --all")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				req := protocol.PermissionRuleRemoveRequest{SessionID: a.ID}
				if len(args) == 2 {
					req.RuleID = args[1]
				}
				if a, err = cl.RemovePermissionRule(ctx, req); err != nil {
					return err
				}
				printPermissionRules(a.PermissionRules)
				return nil
			})
		},
	}
	revokeCmd.Flags().BoolVar(&revokeAll, "all", false, "Take back everything that was allowed")

	cmd.AddCommand(lsCmd, allowCmd, denyCmd, rulesCmd, revokeCmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}
