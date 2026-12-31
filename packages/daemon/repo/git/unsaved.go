//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// UnpushedCommits is what UnsavedWork calls commits whose changes no remote has.
const UnpushedCommits = "commits on no remote"

// UnsavedWork lists what a checkout holds that would be lost with its machine: uncommitted changes, commits whose changes are on no remote and stashes, and all of these in its submodules. A worktree answers for itself; the main checkout answers for all branches and for the stashes, which worktrees share.
func (s *Service) UnsavedWork(ctx context.Context, dir, mainCheckout string) ([]string, error) {
	var out []string
	dirty, err := s.LosesChanges(ctx, dir, mainCheckout)
	if err != nil {
		return nil, err
	}
	if dirty {
		out = append(out, "uncommitted changes")
	}
	var tips []string
	// A repository without a commit has no HEAD to count from.
	if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		tips = append(tips, "HEAD")
	} else if dir != mainCheckout {
		return out, nil
	}
	if dir == mainCheckout {
		tips = append(tips, "--branches")
	}
	commits, err := runGit(ctx, dir, append(append([]string{"rev-list"}, tips...), "--not", "--remotes")...)
	if err != nil {
		return nil, err
	}
	if local := strings.Fields(commits); len(local) > 0 && !s.patchesOnRemote(ctx, dir, mainCheckout, local, tips) {
		out = append(out, UnpushedCommits)
	}
	if dir == mainCheckout {
		if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/stash"); err == nil {
			out = append(out, "a stash")
		}
		reclaimed, err := runGit(ctx, dir, "for-each-ref", "--count=1", "--format=%(refname)", strings.TrimSuffix(ReclaimedRefs, "/"))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(reclaimed) != "" {
			out = append(out, "reclaimed worktree snapshots")
		}
	}
	inside, err := unsavedSubmodules(ctx, dir)
	if err != nil {
		return nil, err
	}
	for _, rel := range inside {
		out = append(out, "unsaved work of the submodule "+filepath.ToSlash(rel))
	}
	return out, ctx.Err()
}

// submodules lists the folders of dir, the top of a checkout, that have a repository of their own which dir tracks.
func submodules(ctx context.Context, dir string) ([]string, error) {
	listed, err := runGit(ctx, dir, "--no-optional-locks", "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	var out []string
	for row := range strings.SplitSeq(listed, "\x00") {
		meta, path, _ := strings.Cut(row, "\t")
		if !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		rel := filepath.FromSlash(path)
		if _, err := os.Lstat(filepath.Join(dir, rel, ".git")); err == nil {
			out = append(out, rel)
		}
	}
	return out, nil
}

// unsavedSubmodules lists the submodules of dir, and those inside them, with work that is nowhere else. The repository around them does not tell: its status is clean once it has the commit of a submodule, whether or not that was pushed, and .gitmodules can make it ignore changes in one.
func unsavedSubmodules(ctx context.Context, dir string) ([]string, error) {
	subs, err := submodules(ctx, dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rel := range subs {
		path := filepath.Join(dir, rel)
		if repositoryWork(ctx, dir, path, true) != verdictSaved {
			out = append(out, rel)
			continue
		}
		inside, err := unsavedSubmodules(ctx, path)
		if err != nil {
			return nil, err
		}
		for _, in := range inside {
			out = append(out, filepath.Join(rel, in))
		}
	}
	return out, nil
}
