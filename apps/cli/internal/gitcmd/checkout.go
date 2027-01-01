package gitcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// changeTimeout bounds a command that has git change the checkout. The daemon gives git two minutes, and its answer has to arrive.
const changeTimeout = 3 * time.Minute

// withCheckoutClient dials the daemon for one checkout command, resolving --cwd to the working directory when empty.
func withCheckoutClient(cwd *string, timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	dir, err := cmdutil.WorkingDir(*cwd)
	if err != nil {
		return err
	}
	*cwd = dir
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// describeCheckoutError adds the conflicting files of a MERGE_CONFLICT, or what a hook or the remote printed, to its message.
func describeCheckoutError(err error) error {
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) && len(ce.ConflictFiles) > 0 {
		return fmt.Errorf("%s (%s): %s", ce.Message, ce.Code, strings.Join(ce.ConflictFiles, ", "))
	}
	if ce != nil && ce.Output != "" {
		return fmt.Errorf("%s (%s)\n%s", ce.Message, ce.Code, ce.Output)
	}
	return err
}

const baseFlagHelp = "Base branch (default: the workspace's base branch, else the repository's default branch)"

func NewCheckoutCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "checkout", Short: "Merge, diff and pull request operations on a git checkout"}
	var cwd string
	cmd.PersistentFlags().StringVar(&cwd, "cwd", "", "Checkout path (default: current directory)")

	var base string
	var squash, requireClean bool
	mergeCmd := &cobra.Command{
		Use:   "merge",
		Short: "Merge the current branch into its base branch locally",
		Long:  "Merge the current branch into its base branch locally, in the worktree that has the base branch checked out, or in this one, which then returns to its branch. It is refused while a merge, rebase or cherry-pick is unfinished there or tracked files have uncommitted changes, and a merge that fails is undone; what was edited in its files meanwhile is kept. A merge that has begun ends in the daemon, also when this command is interrupted.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, cmdutil.MergeTimeout, func(ctx context.Context, cl *client.Client) error {
				req := protocol.MergeToBaseRequest{Cwd: cwd, BaseRef: base, RequireCleanTarget: requireClean, Strategy: protocol.MergeMethodMerge}
				if squash {
					req.Strategy = protocol.MergeMethodSquash
				}
				res, err := cl.MergeToBase(ctx, req)
				if err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintOutput(res, func() { fmt.Printf("Merged into %s in %s\n", res.BaseBranch, res.OperationCwd) })
				return nil
			})
		},
	}
	cmdutil.BranchVar(mergeCmd.Flags(), &base, "base", baseFlagHelp)
	mergeCmd.Flags().BoolVar(&squash, "squash", false, "Squash the branch into one commit on the base")
	mergeCmd.Flags().BoolVar(&requireClean, "require-clean", false, "Refuse to merge while this checkout has uncommitted changes or untracked files")

	var fromBase string
	var allowDirty bool
	mergeFromBaseCmd := &cobra.Command{
		Use:   "merge-from-base",
		Short: "Merge the base branch into the current branch",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, cmdutil.MergeTimeout, func(ctx context.Context, cl *client.Client) error {
				clean := !allowDirty
				if err := cl.MergeFromBase(ctx, protocol.MergeFromBaseRequest{Cwd: cwd, BaseRef: fromBase, RequireCleanTarget: &clean}); err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("merged", "", "Merged base branch")
				return nil
			})
		},
	}
	cmdutil.BranchVar(mergeFromBaseCmd.Flags(), &fromBase, "base", baseFlagHelp)
	mergeFromBaseCmd.Flags().BoolVar(&allowDirty, "allow-dirty", false, "Merge even with uncommitted changes")

	renameCmd := &cobra.Command{
		Use:   "rename-branch <name>",
		Short: "Rename the checked-out branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.RenameBranch(ctx, cwd, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": "renamed", "branch": b}, func() { fmt.Println(b) })
				return nil
			})
		},
	}

	var mode, diffBase, diffFrom, diffTo string
	var ignoreWS, loadAll, patches bool
	var diffPaths []string
	diffCmd := &cobra.Command{
		Use:   "diff",
		Short: "Show changed files (modes: working_tree, staged, branch_base, all, turn)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: protocol.CheckoutDiffMode(mode), BaseRef: diffBase, IgnoreWhitespace: ignoreWS, FromRef: diffFrom, ToRef: diffTo, Paths: diffPaths, LoadGenerated: loadAll})
				if err != nil {
					return err
				}
				if resp.Error != nil {
					return resp.Error
				}
				if resp.Problem != "" {
					return errors.New(resp.Problem)
				}
				cmdutil.PrintOutput(resp, func() {
					if patches {
						printDiffPatches(resp.Files)
						return
					}
					printDiffFiles(resp.Files, resp.Truncated)
				})
				return nil
			})
		},
	}
	diffCmd.Flags().StringVar(&mode, "mode", string(protocol.DiffModeWorkingTree), "Compare mode")
	cmdutil.BranchVar(diffCmd.Flags(), &diffBase, "base", "Base branch for branch_base and all (default: the workspace's base branch, else the repository's default branch)")
	diffCmd.Flags().BoolVarP(&ignoreWS, "ignore-whitespace", "w", false, "Ignore whitespace-only changes")
	diffCmd.Flags().StringVar(&diffFrom, "from", "", "Start checkpoint of a turn diff")
	diffCmd.Flags().StringVar(&diffTo, "to", "", "End checkpoint of a turn diff (the working tree when empty)")

	diffCmd.Flags().StringArrayVar(&diffPaths, "path", nil, "Only this file, relative to the repository root (repeatable)")
	diffCmd.Flags().BoolVar(&loadAll, "load", false, "With --path, load files the diff leaves out as generated or past its size cap")
	diffCmd.Flags().BoolVar(&patches, "patch", false, "Print the patches instead of the list of files")

	var commitPath string
	showCmd := &cobra.Command{
		Use:   "show <sha>",
		Short: "Show the patch a commit introduced",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				var resp protocol.CommitDiffResponse
				var err error
				if commitPath != "" {
					resp, err = cl.CommitFileDiff(ctx, cwd, args[0], commitPath, "")
				} else {
					resp, err = cl.CommitDiff(ctx, cwd, args[0])
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() { fmt.Print(resp.Patch) })
				return nil
			})
		},
	}
	showCmd.Flags().StringVar(&commitPath, "path", "", "Only this file")

	var method string
	prMergeCmd := &cobra.Command{
		Use:   "pr-merge [number]",
		Short: "Merge the pull request (squash, merge or rebase)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalPRNumber(args)
			if err != nil {
				return err
			}
			return withCheckoutClient(&cwd, 2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.MergePRWithMethod(ctx, cwd, n, method); err != nil {
					return err
				}
				cmdutil.PrintDone("merged", "", "Merged pull request")
				return nil
			})
		},
	}
	prMergeCmd.Flags().StringVar(&method, "method", protocol.MergeMethodSquash, "Merge method: squash, merge or rebase")

	var autoMethod string
	autoMergeCmd := &cobra.Command{
		Use:   "auto-merge <on|off> [number]",
		Short: "Enable or disable pull request auto-merge",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			enabled := args[0] == "on"
			if !enabled && args[0] != "off" {
				return fmt.Errorf("expected on or off, got %q", args[0])
			}
			n, err := optionalPRNumber(args[1:])
			if err != nil {
				return err
			}
			m := autoMethod
			if !enabled {
				m = ""
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.SetPRAutoMerge(ctx, cwd, n, enabled, m); err != nil {
					return err
				}
				printAutoMerge(enabled)
				return nil
			})
		},
	}
	autoMergeCmd.Flags().StringVar(&autoMethod, "method", protocol.MergeMethodSquash, "Merge method when enabling: squash, merge or rebase")

	checkCmd := &cobra.Command{
		Use:   "check-logs <details-url>",
		Short: "Show failed jobs and log tails of a GitHub Actions check",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				d, err := cl.CheckDetails(ctx, protocol.CheckDetailsRequest{Cwd: cwd, URL: args[0]})
				if err != nil {
					return err
				}
				if d.WorkflowRunID == 0 {
					return fmt.Errorf("%s is not the address of a GitHub Actions run or job, whose logs are the only ones that Kaji reads", args[0])
				}
				cmdutil.PrintOutput(d, func() {
					fmt.Printf("%s  %s %s\n", d.Name, d.Status, d.Conclusion)
					for _, j := range d.FailedJobs {
						fmt.Printf("\n== %s (%s)\n%s\n", j.Name, j.Conclusion, j.LogTail)
					}
				})
				return nil
			})
		},
	}

	timelineCmd := &cobra.Command{
		Use:   "pr-timeline <number>",
		Short: "Show reviews and comments of a pull request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalPRNumber(args)
			if err != nil {
				return err
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				tl, err := cl.PullRequestTimeline(ctx, cwd, n)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(tl, func() {
					if len(tl.Items) == 0 {
						fmt.Println("No reviews or comments.")
					}
					for _, it := range tl.Items {
						fmt.Printf("%s  %-8s %-18s %s\n", it.CreatedAt.Local().Format(time.DateTime), it.Kind, it.Author+" "+it.State, cmdutil.FirstLine(it.Body))
					}
				})
				return nil
			})
		},
	}

	cmd.AddCommand(mergeCmd, mergeFromBaseCmd, renameCmd, diffCmd, showCmd, prMergeCmd, autoMergeCmd, checkCmd, timelineCmd)
	addCheckoutGitCommands(cmd, &cwd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func optionalPRNumber(args []string) (int, error) {
	if len(args) == 0 {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid pull request number %q", args[0])
	}
	return n, nil
}

var diffBufPool = sync.Pool{
	New: func() any {
		return &bytes.Buffer{}
	},
}

func printDiffFiles(files []protocol.CheckoutDiffFile, truncated bool) {
	writeDiffFiles(os.Stdout, files, truncated)
}

func writeDiffFiles(w io.Writer, files []protocol.CheckoutDiffFile, truncated bool) {
	buf := diffBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if need := len(files)*64 + 64; buf.Cap() < need {
		buf.Grow(need)
	}
	defer func() {
		if buf.Cap() <= 256*1024 {
			buf.Reset()
			diffBufPool.Put(buf)
		}
	}()
	var numBuf [24]byte
	for i := range files {
		f := &files[i]
		buf.WriteString(f.Status)
		for pad := 10 - len(f.Status); pad > 0; pad-- {
			buf.WriteByte(' ')
		}
		buf.WriteString(" +")
		addBytes := strconv.AppendInt(numBuf[:0], int64(f.Additions), 10)
		buf.Write(addBytes)
		for pad := 5 - len(addBytes); pad > 0; pad-- {
			buf.WriteByte(' ')
		}
		buf.WriteString(" -")
		delBytes := strconv.AppendInt(numBuf[:0], int64(f.Deletions), 10)
		buf.Write(delBytes)
		for pad := 5 - len(delBytes); pad > 0; pad-- {
			buf.WriteByte(' ')
		}
		buf.WriteByte(' ')
		if f.OldPath != "" && f.OldPath != f.Path {
			buf.WriteString(f.OldPath)
			buf.WriteString(" -> ")
		}
		buf.WriteString(f.Path)
		if f.Staged {
			buf.WriteString(" (staged)")
		}
		appendDiffFileNote(buf, f)
		buf.WriteByte('\n')
	}
	if truncated {
		buf.WriteString("(diff size cap reached; later files list stats only)\n")
	}
	_, _ = w.Write(buf.Bytes())
}

func appendDiffFileNote(buf *bytes.Buffer, f *protocol.CheckoutDiffFile) {
	switch {
	case f.Binary:
		buf.WriteString(" (binary)")
	case f.TooLarge:
		buf.WriteString(" (too large)")
	case f.Deferred && f.Generated:
		buf.WriteString(" (generated")
		if f.GeneratedReason != "" {
			buf.WriteString(": ")
			buf.WriteString(f.GeneratedReason)
		}
		buf.WriteString(", not loaded)")
	case f.Deferred:
		buf.WriteString(" (not loaded)")
	case f.Generated:
		buf.WriteString(" (generated")
		if f.GeneratedReason != "" {
			buf.WriteString(": ")
			buf.WriteString(f.GeneratedReason)
		}
		buf.WriteByte(')')
	}
}

// diffFileNote says why a file's contents are missing or matter less, or is empty.
func diffFileNote(f protocol.CheckoutDiffFile) string {
	var buf bytes.Buffer
	appendDiffFileNote(&buf, &f)
	return buf.String()
}

func printDiffPatches(files []protocol.CheckoutDiffFile) {
	writeDiffPatches(os.Stdout, files)
}

func writeDiffPatches(w io.Writer, files []protocol.CheckoutDiffFile) {
	est := 0
	for i := range files {
		est += len(files[i].Patch) + len(files[i].NewContent) + 64
	}
	buf := diffBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if need := min(est, 256*1024); buf.Cap() < need {
		buf.Grow(need)
	}
	defer func() {
		if buf.Cap() <= 256*1024 {
			buf.Reset()
			diffBufPool.Put(buf)
		}
	}()
	flush := func() {
		if buf.Len() > 0 {
			_, _ = w.Write(buf.Bytes())
			buf.Reset()
		}
	}
	for i := range files {
		f := &files[i]
		switch {
		case f.Patch != "":
			buf.WriteString(f.Patch)
			if f.Patch[len(f.Patch)-1] != '\n' {
				buf.WriteByte('\n')
			}
		case f.Status == "untracked" && f.NewContent != "":
			buf.WriteString("untracked file ")
			buf.WriteString(f.Path)
			buf.WriteByte('\n')
			rem := strings.TrimSuffix(f.NewContent, "\n")
			for {
				nl := strings.IndexByte(rem, '\n')
				buf.WriteByte('+')
				if nl < 0 {
					buf.WriteString(rem)
					buf.WriteByte('\n')
					break
				}
				buf.WriteString(rem[:nl])
				buf.WriteByte('\n')
				rem = rem[nl+1:]
				if buf.Len() >= 64*1024 {
					flush()
				}
			}
		default:
			buf.WriteString(f.Status)
			buf.WriteString(" file ")
			buf.WriteString(f.Path)
			appendDiffFileNote(buf, f)
			buf.WriteByte('\n')
		}
		if buf.Len() >= 64*1024 {
			flush()
		}
	}
	flush()
}
