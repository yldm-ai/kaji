//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// salvageRefs is where a bundle of SalvageBundle has what no branch leads to.
const salvageRefs = "refs/kaji/salvage/"

// ReclaimedRefs is where reclaimed failed worktree snapshots are pinned so uncommitted work survives worktree removal and cloud salvage.
const ReclaimedRefs = "refs/kaji/reclaimed/"

// SalvageBundle writes what the repository holds and no remote has to file, as a Git bundle: all branches, and below refs/kaji/salvage the commit of each worktree, its uncommitted and untracked files, what is staged there, and every stash. trees are the worktrees, the main checkout first. It fails when a bundle would leave something of these out, such as the content of LFS files and submodules, and then only a copy of the folders has everything.
func (s *Service) SalvageBundle(ctx context.Context, trees []string, file string) error {
	if len(trees) == 0 {
		return errors.New("the repository has no checkout")
	}
	main := trees[0]
	out, err := runGit(ctx, main, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	common := strings.TrimRight(out, "\r\n")
	for _, dir := range []string{"modules", filepath.Join("lfs", "objects")} {
		if _, err := os.Lstat(filepath.Join(common, dir)); err == nil {
			return fmt.Errorf("the repository keeps content in %s, which a bundle does not hold", dir)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := DeleteRefs(ctx, main, salvageRefs); err != nil {
		return err
	}
	defer func() { _ = DeleteRefs(context.WithoutCancel(ctx), main, salvageRefs) }()
	for i, dir := range trees {
		if err := s.pinTree(ctx, dir, main, fmt.Sprintf("%s%d/", salvageRefs, i)); err != nil {
			return err
		}
	}
	stashes, err := runGit(ctx, main, "stash", "list", "--format=%H")
	if err != nil {
		return err
	}
	for i, sha := range strings.Fields(stashes) {
		if err := PinRef(ctx, main, fmt.Sprintf("%sstash/%d", salvageRefs, i), sha); err != nil {
			return err
		}
	}
	if _, err := runGit(ctx, main, "bundle", "create", file, "--branches", "--glob="+salvageRefs+"*", "--glob="+ReclaimedRefs+"*", "--not", "--remotes"); err != nil {
		return err
	}
	_, err = runGit(ctx, main, "bundle", "verify", file)
	return err
}

// pinTree pins the commit of a worktree and its changes below prefix.
func (s *Service) pinTree(ctx context.Context, dir, main, prefix string) error {
	if head, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		if err := PinRef(ctx, dir, prefix+"head", strings.TrimSpace(head)); err != nil {
			return err
		}
	}
	if bare, err := runGit(ctx, dir, "rev-parse", "--is-bare-repository"); err != nil || strings.TrimSpace(bare) == "true" {
		return err
	}
	subs, err := submodules(ctx, dir)
	if err != nil {
		return err
	}
	if len(subs) > 0 {
		return fmt.Errorf("the checkout has the submodule %s, which a bundle does not hold", subs[0])
	}
	hidden, err := s.HiddenChanges(ctx, dir)
	if err != nil {
		return err
	}
	if len(hidden) > 0 {
		return fmt.Errorf("git was told to skip %s, which has changes", hidden[0])
	}
	dirty, err := s.WorktreeDirty(ctx, dir, main)
	if err != nil || !dirty {
		return err
	}
	files, err := PinSnapshot(ctx, dir, prefix+"files")
	if err != nil {
		return err
	}
	listed, err := runGit(ctx, dir, "ls-tree", "-r", files)
	if err != nil {
		return err
	}
	if hasGitlink(listed) {
		return errors.New("the checkout holds another repository, which a bundle does not hold")
	}
	// Conflicts cannot be staged as a tree; their files are in the snapshot.
	if staged, err := runGit(ctx, dir, "write-tree"); err == nil {
		if _, err := PinTree(ctx, dir, prefix+"staged", strings.TrimSpace(staged)); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// SalvageState writes to w what tells one state of the work that SalvageBundle packs from another: the branches and stashes, and of each worktree its commit, its files and what is staged, those of the repositories inside included. It is the same until somebody changes one of them.
func (s *Service) SalvageState(ctx context.Context, trees []string, w io.Writer) error {
	if len(trees) == 0 {
		return errors.New("the repository has no checkout")
	}
	refs, err := runGit(ctx, trees[0], "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", strings.TrimSuffix(ReclaimedRefs, "/"))
	if err != nil {
		return err
	}
	stashes, err := runGit(ctx, trees[0], "stash", "list", "--format=%H")
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "refs %q\nstashes %q\n", refs, stashes)
	for _, dir := range trees {
		head, _ := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
		fmt.Fprintf(w, "tree %q %q\n", dir, head)
		if bare, err := runGit(ctx, dir, "rev-parse", "--is-bare-repository"); err != nil {
			return err
		} else if strings.TrimSpace(bare) == "true" {
			continue
		}
		files, err := SnapshotTree(ctx, dir)
		if err != nil {
			return err
		}
		staged, _ := runGit(ctx, dir, "write-tree")
		fmt.Fprintf(w, "files %s\nstaged %q\n", files, staged)
		hidden, err := s.HiddenChanges(ctx, dir)
		if err != nil {
			return err
		}
		for _, rel := range hidden {
			if info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
				fmt.Fprintf(w, "hidden %q %d %d\n", rel, info.Size(), info.ModTime().UnixNano())
			}
		}
		listed, err := runGit(ctx, dir, "ls-tree", "-r", "-z", files)
		if err != nil {
			return err
		}
		for row := range strings.SplitSeq(listed, "\x00") {
			meta, rel, _ := strings.Cut(row, "\t")
			if !strings.HasPrefix(meta, "160000 ") {
				continue
			}
			inside := filepath.Join(dir, filepath.FromSlash(rel))
			if _, err := os.Lstat(filepath.Join(inside, ".git")); err != nil {
				continue
			}
			if err := s.SalvageState(ctx, []string{inside}, w); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
