//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
)

// HiddenChanges lists the tracked files of worktreeDir that differ from what git has although git status does not say so, because the user told git to skip them (`git update-index --skip-worktree` or `--assume-unchanged`), as people do with their own version of a settings file. git removes them with a worktree without a word. A file left out of a sparse checkout is not there, so it does not count.
func (s *Service) HiddenChanges(ctx context.Context, worktreeDir string) ([]string, error) {
	var top string
	if layout, ok := s.repoLayout(ctx, worktreeDir); ok && layout.topLevel != "" {
		top = layout.topLevel
	} else {
		out, err := runGit(ctx, worktreeDir, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		top = filepath.FromSlash(strings.TrimRight(out, "\r\n"))
	}
	listed, err := runGit(ctx, top, "--no-optional-locks", "ls-files", "-z", "-v", "--stage")
	if err != nil {
		return nil, err
	}
	var changed, paths, ids []string
	for row := range strings.SplitSeq(listed, "\x00") {
		// "S 100644 <id> 0\t<path>"; S means skipped, a small letter assumed to be unchanged.
		meta, path, ok := strings.Cut(row, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 || fields[0] != "S" && fields[0] == strings.ToUpper(fields[0]) {
			continue
		}
		info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(path)))
		switch {
		case err != nil || info.IsDir():
		case !info.Mode().IsRegular() || strings.Contains(path, "\n"):
			// Not worth its own comparison: when in doubt it counts.
			changed = append(changed, path)
		default:
			paths, ids = append(paths, path), append(ids, fields[2])
		}
	}
	if len(paths) == 0 {
		return changed, nil
	}
	// It applies the filters and line endings of each path, as git status would.
	out, err := runGitStdin(ctx, top, strings.Join(paths, "\n")+"\n", "hash-object", "--stdin-paths")
	if err != nil {
		return nil, err
	}
	now := strings.Fields(out)
	if len(now) != len(paths) {
		return nil, fmt.Errorf("git hash-object named %d of %d files", len(now), len(paths))
	}
	for i, id := range now {
		if id != ids[i] {
			changed = append(changed, paths[i])
		}
	}
	return changed, nil
}

// LosesChanges reports whether deleting the files of worktreeDir would lose changes that are not committed: those of WorktreeDirty, and those that git status does not show.
func (s *Service) LosesChanges(ctx context.Context, worktreeDir, mainCheckout string) (bool, error) {
	if dirty, err := s.WorktreeDirty(ctx, worktreeDir, mainCheckout); err != nil || dirty {
		return dirty, err
	}
	hidden, err := s.HiddenChanges(ctx, worktreeDir)
	return len(hidden) > 0, err
}

// runGitStdin is runGit with stdin for git to read.
func runGitStdin(ctx context.Context, cwd, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := gitbin.Command(ctx, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = cwd, gitEnv(), strings.NewReader(stdin)
	stdout, stderr := gitbin.NewAnswer(maxGitAnswer), &gitbin.Messages{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = gitGrace
	procgroup.StopSession(cmd)
	if err := stdout.Err(cmd.Run()); err != nil {
		return stdout.String(), &gitCmdError{args: args, stdout: stdout.String(), stderr: stderr.String(), err: err}
	}
	return stdout.String(), nil
}
