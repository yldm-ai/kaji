//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxCommitPage is the most commits the daemon returns at once; it cuts a larger request down to that.
const maxCommitPage = 500

// addCheckoutGitCommands adds the everyday git steps of the app's Git pane to `kaji checkout`.
func addCheckoutGitCommands(cmd *cobra.Command, cwd *string) {
	cmd.AddCommand(
		newCheckoutInitCmd(cwd),
		newCheckoutStatusCmd(cwd),
		newCheckoutLogCmd(cwd),
		newCheckoutBranchesCmd(cwd),
		newCheckoutRepositoriesCmd(cwd),
		newCheckoutCheckBranchCmd(cwd),
		newCheckoutSwitchCmd(cwd),
		newCheckoutPathsCmd(cwd, "stage", "staged", "Stage", "every change", (*client.Client).StageFiles),
		newCheckoutPathsCmd(cwd, "unstage", "unstaged", "Unstage", "every staged change", (*client.Client).UnstageFiles),
		newCheckoutDiscardCmd(cwd),
		newCheckoutCommitCmd(cwd),
		newCheckoutContinueCmd(cwd),
		newCheckoutAbortCmd(cwd),
		newCheckoutPushCmd(cwd),
		newCheckoutPullCmd(cwd),
		newCheckoutFetchCmd(cwd),
		newCheckoutStashCmd(cwd),
	)
}

func newCheckoutInitCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Make a git repository of a folder that is in none, without committing anything",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				before, err := cl.CheckoutStatus(ctx, *cwd, "")
				if err != nil {
					return err
				}
				st, err := cl.InitRepository(ctx, *cwd)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() {
					if before.IsGitRepo {
						fmt.Printf("%s is already a git repository, on branch %s\n", st.Cwd, st.Branch)
						return
					}
					fmt.Printf("Created a git repository in %s on branch %s\n", st.Cwd, st.Branch)
				})
				return nil
			})
		},
	}
}

func newCheckoutStatusCmd(cwd *string) *cobra.Command {
	var base string
	var fetch bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the branch, how far it is ahead and behind, its changes, conflicts and pull request",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if fetch {
					res, err := cl.FetchUpstream(ctx, *cwd)
					if err != nil {
						return err
					}
					if res.Skipped == protocol.FetchSkippedRecent {
						fmt.Fprintln(os.Stderr, fetchedRecently)
					}
				}
				st, err := cl.CheckoutStatus(ctx, *cwd, base)
				if err != nil {
					return err
				}
				if !st.IsGitRepo {
					return notARepo(st, *cwd)
				}
				cmdutil.PrintOutput(st, func() { printCheckoutStatus(st, cl.ServerInfo().Features.CheckoutOperation) })
				return nil
			})
		},
	}
	cmdutil.BranchVar(cmd.Flags(), &base, "base", baseFlagHelp)
	cmd.Flags().BoolVar(&fetch, "fetch", false, "Fetch the upstream branch first, so the count behind is current (at most every five minutes)")
	return cmd
}

const fetchedRecently = "Not fetched: the last fetch is less than five minutes old"

// notARepo says why st, the status of dir, is not that of a repository.
func notARepo(st protocol.CheckoutStatus, dir string) error {
	if st.GitMissing {
		return errors.New("git is not installed on the daemon's computer")
	}
	return fmt.Errorf("%s is not a git repository", dir)
}

// whyNoRepo is notARepo for an answer that only says that dir is in no repository, and nil when it is in one that has no commits yet.
func whyNoRepo(ctx context.Context, cl *client.Client, dir string) error {
	st, err := cl.CheckoutStatus(ctx, dir, "")
	if err != nil {
		return err
	}
	if st.IsGitRepo {
		return nil
	}
	return notARepo(st, dir)
}

// printCheckoutStatus prints st. operates says that the daemon can end an operation that waits.
func printCheckoutStatus(st protocol.CheckoutStatus, operates bool) {
	fmt.Printf("Branch:    %s (base %s)\n", st.Branch, cmdutil.OrDash(st.BaseBranch))
	if st.Upstream == "" {
		fmt.Println("Upstream:  none")
	} else {
		fmt.Printf("Upstream:  %s, %d ahead, %d behind\n", st.Upstream, st.Ahead, st.Behind)
	}
	if st.Unmerged > 0 {
		commits := "commits"
		if st.Unmerged == 1 {
			commits = "commit"
		}
		fmt.Printf("Unmerged:  %d %s not in %s\n", st.Unmerged, commits, st.BaseBranch)
	}
	if st.Dirty {
		fmt.Printf("Changes:   %d staged, %d modified, %d untracked (+%d -%d)\n", st.StagedCount, st.ModifiedCount, st.Untracked, st.Additions, st.Deletions)
	} else if len(st.ConflictFiles) == 0 {
		fmt.Println("Changes:   none")
	}
	if len(st.ConflictFiles) > 0 {
		fmt.Printf("Conflicts: %s\n", strings.Join(st.ConflictFiles, ", "))
	}
	if op := st.Operation; op != "" && operates {
		fmt.Printf("Waiting:   a %s is not finished: `kaji checkout continue` goes on, `kaji checkout abort` undoes it\n", op)
	} else if op != "" {
		fmt.Printf("Waiting:   a %s is not finished: git %s --continue goes on, git %s --abort undoes it\n", op, op, op)
	}
	if pr := st.PullRequest; pr != nil {
		fmt.Printf("%s %s: %s\n           %s\n", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.State, pr.Title, pr.URL)
	}
	if problem := forgeProblem(st.Forge); problem != "" {
		fmt.Printf("Forge:     %s\n", problem)
	}
}

func newCheckoutLogCmd(cwd *string) *cobra.Command {
	var limit, skip int
	var all bool
	cmd := &cobra.Command{
		Use:   "log",
		Short: "List commits, newest first, a page at a time (--all for every local and remote branch)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 || limit > maxCommitPage {
				return fmt.Errorf("--limit must be between 1 and %d", maxCommitPage)
			}
			if skip < 0 {
				return errors.New("--skip must not be negative")
			}
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				commits, err := cl.CheckoutCommits(ctx, protocol.CheckoutCommitsRequest{Cwd: *cwd, Limit: limit, Skip: skip, AllBranches: all})
				if err != nil {
					return err
				}
				if len(commits) == 0 && skip == 0 {
					// The daemon answers a directory outside git with no commits too.
					if err := whyNoRepo(ctx, cl, *cwd); err != nil {
						return err
					}
				}
				cmdutil.PrintOutput(commits, func() {
					if len(commits) == 0 && skip == 0 {
						fmt.Println("No commits yet")
						return
					}
					rows := make([][]string, len(commits))
					for i, c := range commits {
						subject := c.Subject
						if refs := commitRefs(c); refs != "" {
							subject = "(" + refs + ") " + subject
						}
						rows[i] = []string{c.ShortHash, c.Timestamp.Local().Format("2006-01-02 15:04"), c.Author, subject}
					}
					cmdutil.PrintTable([]string{"COMMIT", "DATE", "AUTHOR", "SUBJECT"}, rows)
					if len(commits) == limit {
						fmt.Fprintf(os.Stderr, "older commits: --skip %d\n", skip+limit)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 30, fmt.Sprintf("Commits to list (up to %d)", maxCommitPage))
	cmd.Flags().IntVar(&skip, "skip", 0, "Newest commits to leave out, for the next page")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "Commits of every local and remote branch, not only the checked-out one")
	return cmd
}

// commitRefs names the branches, remote branches and tags on a commit, telling them apart as git log does.
func commitRefs(c protocol.GitCommit) string {
	if len(c.RefList) == 0 {
		return strings.Join(c.Refs, ", ")
	}
	names := make([]string, len(c.RefList))
	for i, r := range c.RefList {
		names[i] = r.Name
		switch {
		case r.Kind == protocol.GitRefTag:
			names[i] = "tag: " + r.Name
		case r.Kind == protocol.GitRefRemote:
			names[i] = "remote: " + r.Name
		case r.Current && r.Kind == protocol.GitRefBranch:
			names[i] = "HEAD -> " + r.Name
		}
	}
	return strings.Join(names, ", ")
}

func newCheckoutBranchesCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "branches",
		Short: "List the local branches",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.CheckoutBranches(ctx, *cwd)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No branches.")
					}
					for _, b := range list {
						fmt.Println(b)
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutCheckBranchCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "check-branch <name>",
		Short: "Check that a branch name is valid and whether it exists locally or on origin",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ValidateBranch(ctx, *cwd, args[0])
				if err != nil {
					return err
				}
				if res.Error != "" {
					return errors.New(res.Error)
				}
				cmdutil.PrintOutput(res, func() {
					switch {
					case !res.Exists:
						fmt.Printf("%s is free\n", args[0])
					case res.IsRemote:
						fmt.Printf("%s exists on origin only\n", res.ResolvedRef)
					default:
						fmt.Printf("%s exists\n", res.ResolvedRef)
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutSwitchCmd(cwd *string) *cobra.Command {
	var create bool
	cmd := &cobra.Command{
		Use:   "switch <branch>",
		Short: "Switch to a branch, or create it from the current commit with --create",
		Long:  "Switch to a branch, or create it from the current commit with --create. A branch that only a remote has is named without the remote, and a local branch that follows it is made. - is the branch that was checked out before.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if create {
				if err := cmdutil.CheckBranch(args[0]); err != nil {
					return err
				}
			}
			return withCheckoutClient(cwd, cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.SwitchBranch(ctx, *cwd, args[0], create); err != nil {
					return err
				}
				branch := args[0]
				if branch == "-" {
					if st, err := cl.CheckoutStatus(ctx, *cwd, ""); err == nil && st.Branch != "" {
						branch = st.Branch
					}
				}
				cmdutil.PrintOutputIDs(map[string]any{"action": "switched", "branch": branch, "created": create}, []string{branch}, func() { fmt.Printf("Switched to %s\n", branch) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&create, "create", "c", false, "Create the branch")
	return cmd
}

// pathsOrAll requires a command on files to name them or to say --all, so that a forgotten argument does not act on everything.
func pathsOrAll(args []string, all bool) error {
	if all == (len(args) > 0) {
		return errors.New("name the files, or pass --all alone")
	}
	for _, p := range args {
		if strings.TrimSpace(p) == "" {
			return errors.New("a file name is empty")
		}
	}
	return nil
}

func newCheckoutPathsCmd(cwd *string, name, done, verb, everything string, run func(*client.Client, context.Context, string, []string) error) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   name + " [path...]",
		Short: fmt.Sprintf("%s files, relative to the checkout, or %s with --all", verb, everything),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := pathsOrAll(args, all); err != nil {
				return err
			}
			return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := run(cl, ctx, *cwd, args); err != nil {
					return err
				}
				return printChangeCounts(ctx, cl, *cwd, done)
			})
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, verb+" "+everything)
	return cmd
}

// printChangeCounts reports an action on files with the checkout's change counts after it.
func printChangeCounts(ctx context.Context, cl *client.Client, cwd, action string) error {
	st, err := cl.CheckoutStatus(ctx, cwd, "")
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(map[string]any{"action": action, "staged": st.StagedCount, "modified": st.ModifiedCount, "untracked": st.Untracked}, func() {
		fmt.Printf("%s%s; now %d staged, %d modified, %d untracked\n", strings.ToUpper(action[:1]), action[1:], st.StagedCount, st.ModifiedCount, st.Untracked)
	})
	return nil
}

func newCheckoutDiscardCmd(cwd *string) *cobra.Command {
	var all, yes bool
	cmd := &cobra.Command{
		Use:   "discard [path...]",
		Short: "Throw away unstaged changes and delete untracked files, after a confirmation",
		Long:  "Throw away the unstaged changes of the named files and folders, or of every file below the checkout path with --all, and delete the untracked ones. What is staged stays. A name that matches nothing stops it before anything is discarded. This cannot be undone; `kaji checkout stash push` keeps the changes instead.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := pathsOrAll(args, all); err != nil {
				return err
			}
			if !yes {
				dir, err := cmdutil.WorkingDir(*cwd)
				if err != nil {
					return err
				}
				what := "the unstaged changes of " + strings.Join(args, ", ")
				if all {
					what = "every unstaged change and untracked file"
				}
				if !cmdutil.Confirm(fmt.Sprintf("Discard %s in %s? This cannot be undone.", what, dir)) {
					return errors.New("discard canceled")
				}
			}
			return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DiscardFiles(ctx, *cwd, args); err != nil {
					return err
				}
				return printChangeCounts(ctx, cl, *cwd, "discarded")
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Discard every unstaged change and untracked file")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Discard without asking for confirmation")
	return cmd
}

func newCheckoutCommitCmd(cwd *string) *cobra.Command {
	var message string
	var all, generate, amend, withSecrets, withoutSecrets bool
	cmd := &cobra.Command{
		Use:   "commit",
		Short: "Commit the staged changes",
		Long:  "Commit the staged changes, or every change with --all. --all is refused while untracked files look like secrets, such as .env or a private key, until --include-secrets or --exclude-secrets says what happens to them. --amend writes the last commit anew with the changes instead, and only its message when nothing is staged. That is refused for a commit that the upstream branch, another branch of a remote or the base branch has already, and while a merge, rebase or cherry-pick is unfinished.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (withSecrets || withoutSecrets) && !all {
				return errors.New("--include-secrets and --exclude-secrets are about the files that --all stages")
			}
			if amend {
				if generate {
					return errors.New("--generate describes only the staged changes, not the whole commit: with --amend pass --message, or neither to keep the message")
				}
				if cmd.Flags().Changed("message") && strings.TrimSpace(message) == "" {
					return errors.New("the message is empty: leave out --message to keep the one the commit has")
				}
				return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
					return amendCommit(ctx, cl, *cwd, message, func() error {
						if !all {
							return nil
						}
						return stageAll(ctx, cl, *cwd, withSecrets, withoutSecrets)
					})
				})
			}
			if generate == (strings.TrimSpace(message) != "") {
				return errors.New("pass either --message, or --generate to have the metadata generation model write it")
			}
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if all {
					if err := stageAll(ctx, cl, *cwd, withSecrets, withoutSecrets); err != nil {
						return err
					}
				}
				if generate {
					// The daemon would commit a stock message where the model fails, so the message is asked for here.
					staged, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: *cwd, Mode: protocol.DiffModeStaged})
					if err != nil {
						return err
					}
					if staged.Problem != "" {
						return errors.New(staged.Problem)
					}
					if len(staged.Files) == 0 {
						return errors.New("nothing staged to commit")
					}
					if message, err = cl.GenerateCommitMessage(ctx, *cwd); err != nil {
						return fmt.Errorf("nothing committed, the message could not be generated: %w", err)
					}
				}
				if err := cl.Commit(ctx, *cwd, message); err != nil {
					return describeCheckoutError(err)
				}
				printCommitted(ctx, cl, *cwd, "Committed")
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "Commit message")
	cmd.Flags().BoolVar(&generate, "generate", false, "Write the message from the staged changes with the metadata generation model")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "Stage every change first, untracked files too")
	cmd.Flags().BoolVar(&amend, "amend", false, "Write the last commit anew with the staged changes, keeping its message without --message")
	cmd.Flags().BoolVar(&withSecrets, "include-secrets", false, "With --all, commit untracked files that look like secrets too")
	cmd.Flags().BoolVar(&withoutSecrets, "exclude-secrets", false, "With --all, leave out untracked files that look like secrets")
	cmd.MarkFlagsMutuallyExclusive("include-secrets", "exclude-secrets")
	return cmd
}

// amendCommit writes the last commit anew with what is staged after stage. What refuses it is asked first, so that nothing is staged then.
func amendCommit(ctx context.Context, cl *client.Client, cwd, message string, stage func() error) error {
	if !cl.ServerInfo().Features.AmendCommit {
		return errors.New("this daemon is too old to amend a commit; update it first")
	}
	last, err := cl.LastCommit(ctx, cwd)
	if err != nil {
		return err
	}
	if last.Refused != nil {
		return last.Refused
	}
	if err := stage(); err != nil {
		return err
	}
	if message == "" {
		st, err := cl.CheckoutStatus(ctx, cwd, "")
		if err != nil {
			return err
		}
		if st.StagedCount == 0 {
			return errors.New("nothing to amend: nothing is staged, and there is no new --message")
		}
	}
	if err := cl.Amend(ctx, protocol.CheckoutAmendRequest{Cwd: cwd, Hash: last.Hash, Message: message}); err != nil {
		return describeCheckoutError(err)
	}
	printCommitted(ctx, cl, cwd, "Amended")
	return nil
}

// printCommitted reports the commit that was just made. done is what happened to it.
func printCommitted(ctx context.Context, cl *client.Client, cwd, done string) {
	commits, err := cl.CheckoutCommits(ctx, protocol.CheckoutCommitsRequest{Cwd: cwd, Limit: 1})
	if err != nil || len(commits) == 0 {
		cmdutil.PrintDone(strings.ToLower(done), "", done)
		return
	}
	cmdutil.PrintOutputIDs(commits[0], []string{commits[0].Hash}, func() { fmt.Printf("%s %s %s\n", done, commits[0].ShortHash, commits[0].Subject) })
}

// stageAll stages every change for a commit. Files that look like secrets stop it until include or exclude says what happens to them.
func stageAll(ctx context.Context, cl *client.Client, cwd string, include, exclude bool) error {
	how := protocol.SecretFilesRefuse
	switch {
	case include:
		how = protocol.SecretFilesInclude
	case exclude:
		if !cl.ServerInfo().Features.SecretFiles {
			return errors.New("this daemon is too old to leave out files that look like secrets; stage the files you want with `kaji checkout stage` instead")
		}
		how = protocol.SecretFilesLeaveOut
	}
	err := cl.StageAsking(ctx, cwd, nil, how)
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) && ce.Code == protocol.CheckoutErrSecretFiles {
		return fmt.Errorf("nothing committed, because these untracked files look like secrets: %s\npass --exclude-secrets to leave them out, or --include-secrets to commit them too", strings.Join(ce.SecretFiles, ", "))
	}
	return err
}

func newCheckoutPushCmd(cwd *string) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Push the current branch, setting its upstream on origin when it has none",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				push := cl.Push
				if force {
					push = cl.ForcePush
				}
				if err := push(ctx, *cwd); err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("pushed", "", "Pushed the current branch")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force-with-lease", false, "Replace the remote branch after a rewrite, unless it has commits this checkout has not fetched")
	return cmd
}

func newCheckoutPullCmd(cwd *string) *cobra.Command {
	var rebase bool
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Fast-forward the current branch to its upstream, or replay local commits onto it with --rebase",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				pull := cl.Pull
				if rebase {
					pull = cl.PullRebase
				}
				if err := pull(ctx, *cwd); err != nil {
					var ce *protocol.CheckoutError
					if errors.As(err, &ce) && ce.Code == protocol.CheckoutErrDiverged {
						return fmt.Errorf("%s. `kaji checkout pull --rebase` puts your commits on top of the others", ce.Message)
					}
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("pulled", "", "Pulled from the upstream branch")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&rebase, "rebase", false, "Replay local commits onto the upstream branch")
	return cmd
}

func newCheckoutFetchCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "fetch",
		Short: "Fetch the branch the current one pulls from (at most every five minutes) and report whether it moved",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.FetchUpstream(ctx, *cwd)
				if err != nil {
					return err
				}
				if res.Skipped == protocol.FetchSkippedNotGitRepo {
					return whyNoRepo(ctx, cl, *cwd)
				}
				cmdutil.PrintOutput(res, func() {
					switch {
					case res.Moved:
						fmt.Println("The upstream branch moved")
					case res.Skipped == protocol.FetchSkippedRecent:
						fmt.Println(fetchedRecently)
					case res.Skipped == protocol.FetchSkippedNoUpstream:
						fmt.Println("Nothing to fetch: the current branch has no upstream branch on a remote")
					case res.Skipped == protocol.FetchSkippedDetached:
						fmt.Println("Nothing to fetch: no branch is checked out")
					default:
						fmt.Println("Nothing new upstream")
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutStashCmd(cwd *string) *cobra.Command {
	cmd := &cobra.Command{Use: "stash", Short: "Set uncommitted changes aside and bring them back"}
	action := func(use, short string) *cobra.Command {
		var message string
		c := &cobra.Command{
			Use:   use,
			Short: short,
			RunE: func(cmd *cobra.Command, args []string) error {
				return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
					out, err := cl.Stash(ctx, *cwd, use, message)
					if err != nil {
						return describeCheckoutError(err)
					}
					out = strings.TrimSpace(out)
					cmdutil.PrintOutput(map[string]string{"output": out}, func() {
						switch {
						case out != "":
							fmt.Fprintln(cmdutil.Stdout, out)
						case use == "list":
							fmt.Println("No stashes.")
						}
					})
					return nil
				})
			},
		}
		if use == "push" {
			c.Flags().StringVarP(&message, "message", "m", "", "Describe the stash")
		}
		return c
	}
	cmd.AddCommand(
		action("push", "Stash every uncommitted change, untracked files too"),
		action("pop", "Apply the newest stash made on this branch and drop it"),
		action("list", "List the stashes"),
	)
	return cmd
}
