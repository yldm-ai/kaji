//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// How much of a folder that .gitignore excludes RestoreKeeping keeps. More than that are installed packages or build output, which would stay in the repository for as long as the session.
const (
	keptIgnoredFiles = 1000
	keptIgnoredBytes = 100 << 20
)

// RestoreKeeping is RestoreSnapshot that can be taken back: before it writes, it pins the files as they are under ref, together with those that .gitignore excludes and the snapshot writes over, and returns that commit, or "" when there is nothing to write. It writes nothing when it cannot keep everything, and when the snapshot goes back only in part, the files are put back as they were.
func RestoreKeeping(ctx context.Context, cwd, snapshot, ref string) (before string, err error) {
	if !objectExists(ctx, cwd, snapshot) {
		return "", errors.New("the repository no longer holds the files of that time")
	}
	keepCtx, cancel := withMutationTimeout(ctx)
	defer cancel()
	tree, err := snapshotTree(keepCtx, cwd, true)
	if err != nil {
		return "", err
	}
	out, err := runGit(keepCtx, cwd, "--no-optional-locks", "diff", "--name-status", "-z", "--no-renames", "--ignore-submodules=all", tree, snapshot, "--", ".")
	if err != nil {
		return "", err
	}
	var hidden []string
	writes := false
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] != "D" {
			writes = true
			// A changed file is in tree. In the place of any other there may be something that is not.
			if fields[i] != "M" {
				hidden = append(hidden, fields[i+1])
			}
		}
	}
	if !writes {
		return "", nil
	}
	if tree, err = keepInPlaceOf(keepCtx, cwd, tree, hidden); err != nil {
		return "", err
	}
	if before, err = PinTree(keepCtx, cwd, ref, tree); err != nil {
		return "", err
	}
	if err := RestoreSnapshot(ctx, cwd, snapshot); err != nil {
		// What stopped it may be the end of ctx.
		backCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if back := RestoreSnapshot(backCtx, cwd, before); back != nil {
			return before, fmt.Errorf("%w; some files may have gone back, and all of them are kept as they were in %s", err, ref)
		}
		return "", fmt.Errorf("%w; the files are as they were", err)
	}
	return before, nil
}

// keepInPlaceOf adds to tree what the files names, relative to the repository's root, would replace on the disk and tree lacks. It fails when that is a folder with a repository of its own or with too much that .gitignore excludes.
func keepInPlaceOf(ctx context.Context, cwd, tree string, names []string) (string, error) {
	top, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	top = strings.TrimSpace(top)
	var files strings.Builder
	var folders []string
	seen := map[string]bool{}
	for _, name := range names {
		for end := 0; end < len(name); {
			if next := strings.IndexByte(name[end+1:], '/'); next >= 0 {
				end += 1 + next
			} else {
				end = len(name)
			}
			at := name[:end]
			info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(at)))
			if err != nil {
				break
			}
			if info.IsDir() {
				if at == name {
					folders = append(folders, at)
				}
				continue
			}
			if !seen[at] {
				seen[at] = true
				files.WriteString(at)
				files.WriteByte(0)
			}
			break
		}
	}
	if files.Len() == 0 && len(folders) == 0 {
		return tree, nil
	}
	dir, err := os.MkdirTemp("", "kaji-snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index"), "GIT_LITERAL_PATHSPECS=1"}
	if _, err := runGitEnv(ctx, top, env, "read-tree", tree); err != nil {
		return "", err
	}
	for _, folder := range folders {
		others, err := runGitEnv(ctx, top, env, "ls-files", "--others", "-z", "--", folder)
		if err != nil {
			return "", err
		}
		lost := ""
		count, size := 0, int64(0)
		for name := range strings.SplitSeq(strings.TrimSuffix(others, "\x00"), "\x00") {
			if name == "" {
				continue
			}
			info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(name)))
			if err != nil {
				return "", err
			}
			count, size = count+1, size+info.Size()
			if strings.HasSuffix(name, "/") || count > keptIgnoredFiles || size > keptIgnoredBytes {
				lost = name
				break
			}
			files.WriteString(name)
			files.WriteByte(0)
		}
		if lost == "" {
			staged, err := runGitEnv(ctx, top, env, "ls-files", "--stage", "-z", "--", folder)
			if err != nil {
				return "", err
			}
			for line := range strings.SplitSeq(staged, "\x00") {
				// A repository of its own, of which git keeps only the commit it is at.
				if strings.HasPrefix(line, "160000 ") {
					_, lost, _ = strings.Cut(line, "\t")
					break
				}
			}
		}
		if lost != "" {
			return "", fmt.Errorf("%s was a file then and is a folder now, and Git cannot keep what is in it, such as %s: move it away first", folder, lost)
		}
	}
	if files.Len() > 0 {
		if _, err := runGitInput(ctx, top, env, files.String(), "add", "-f", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", err
		}
	}
	out, err := runGitEnv(ctx, top, env, "write-tree")
	return strings.TrimSpace(out), err
}
