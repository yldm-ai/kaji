//go:build !js

package git

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

const (
	// maxPatchCommits is up to how many local commits are compared by their patches. More than that are a history of their own.
	maxPatchCommits = 200
	// maxPatchPaths is up to how many changed paths narrow the search in the remote branches; the command line has to hold them.
	maxPatchPaths = 500
	// maxRemotePatches is how many commits of the remote branches are looked through, the newest first.
	maxRemotePatches = 2000
)

// patchVerdict is what patchesOnRemote found for the commits and remote branches named by key.
type patchVerdict struct {
	key   string
	saved bool
}

// patchesOnRemote reports whether the remote branches, as last fetched, have a commit with the same patch for each of the commits local, as after a rebase, a cherry-pick or the squash of a single commit. tips are the revisions that local was listed from. Only a full match counts: white space, binary files and modes included. Merges, empty commits and whatever cannot be compared answer false, so false means "not proven". It asks git again only after one of the two sides changed.
func (s *Service) patchesOnRemote(ctx context.Context, dir, mainCheckout string, local, tips []string) bool {
	if len(local) > maxPatchCommits {
		return false
	}
	remotes, err := runGit(ctx, dir, "for-each-ref", "--format=%(objectname)", "refs/remotes")
	if err != nil || strings.TrimSpace(remotes) == "" {
		return false
	}
	key := strings.Join(local, " ") + "\n" + remotes
	at := mainCheckout + "\x00" + dir
	if known, ok := s.patchVerdicts.Load(at); ok && known.(patchVerdict).key == key {
		return known.(patchVerdict).saved
	}
	saved := comparePatches(ctx, dir, local, tips)
	// Cut short, the comparison proves nothing.
	if ctx.Err() == nil {
		s.patchVerdicts.Store(at, patchVerdict{key: key, saved: saved})
	}
	return saved
}

func comparePatches(ctx context.Context, dir string, local, tips []string) bool {
	mine, err := patchIDs(ctx, dir, local)
	if err != nil || len(mine) != len(local) {
		return false
	}
	listed, err := runGitStdin(ctx, dir, strings.Join(local, "\n")+"\n", "diff-tree", "--stdin", "--root", "-r", "--no-renames", "--no-commit-id", "--name-only", "-z")
	if err != nil {
		return false
	}
	paths := strings.Split(strings.TrimRight(listed, "\x00"), "\x00")
	slices.Sort(paths)
	paths = slices.Compact(paths)
	args := []string{"--literal-pathspecs", "rev-list", "--no-merges", "--full-history", "--max-count", strconv.Itoa(maxRemotePatches), "--remotes", "--not"}
	args = append(append(args, tips...), "--")
	if len(paths) <= maxPatchPaths {
		// The paths of diff-tree start at the top of the checkout, and dir is that.
		args = append(args, paths...)
	}
	out, err := runGit(ctx, dir, args...)
	theirs := strings.Fields(out)
	if err != nil || len(theirs) == 0 {
		return false
	}
	have, err := patchIDs(ctx, dir, theirs)
	if err != nil {
		return false
	}
	found := make(map[string]bool, len(have))
	for _, id := range have {
		found[id] = true
	}
	for _, id := range mine {
		if !found[id] {
			return false
		}
	}
	return true
}

// patchIDs returns the patch ID of each commit that has one, by commit. Merges and empty commits have none.
func patchIDs(ctx context.Context, dir string, commits []string) (map[string]string, error) {
	// Settings and attributes of the user must not leave anything out of the patch.
	patches, err := runGitStdin(ctx, dir, strings.Join(commits, "\n")+"\n", "diff-tree", "--stdin", "--root", "-r", "-p", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	// Without --verbatim, two patches that differ in white space only are the same to git.
	out, err := runGitStdin(ctx, dir, patches, "patch-id", "--verbatim")
	if err != nil {
		return nil, err
	}
	ids := make(map[string]string, len(commits))
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) == 2 {
			ids[f[1]] = f[0]
		}
	}
	return ids, nil
}
