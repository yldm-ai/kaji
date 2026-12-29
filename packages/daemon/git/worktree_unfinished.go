//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// unfinishedWorktree is what a git worktree add under way may have made so far. The zero value stands for nothing.
type unfinishedWorktree struct {
	RepoRoot string `json:"repoRoot,omitempty"`
	// Dir is empty when nothing at the path belongs to the creation.
	Dir string `json:"dir,omitempty"`
	// DirMode is set when Dir was there before, as an empty folder.
	DirMode *fs.FileMode `json:"dirMode,omitempty"`
	Branch  string       `json:"branch,omitempty"`
	// NewBranch says that the creation makes the branch, at Commit.
	NewBranch bool   `json:"newBranch,omitempty"`
	Commit    string `json:"commit,omitempty"`
	// Removing is set once the creation failed and everything in Dir is being deleted.
	Removing bool `json:"removing,omitempty"`
}

// worktreeJournal is a file with the unfinishedWorktree of one creation, for the daemon that follows one that was stopped or killed in between. An empty file says nothing: either git was not asked for a worktree yet, or the worktree is finished and may be in use. A nil journal keeps nothing.
type worktreeJournal struct {
	mu     sync.Mutex
	file   *os.File
	closed bool
}

type worktreeJournalKey struct{}

// WithWorktreeJournal makes the creation of one worktree under ctx keep in file what it has made so far, for DiscardUnfinishedWorktree. Every git that runs under ctx inherits file, so a lock on it is held for as long as one of them, or a hook, is still at work, even when the daemon is gone. A nil file ends this.
func WithWorktreeJournal(ctx context.Context, file *os.File) context.Context {
	if file == nil {
		return context.WithValue(ctx, worktreeJournalKey{}, (*worktreeJournal)(nil))
	}
	return context.WithValue(ctx, worktreeJournalKey{}, &worktreeJournal{file: file})
}

func journalOf(ctx context.Context) *worktreeJournal {
	j, _ := ctx.Value(worktreeJournalKey{}).(*worktreeJournal)
	if j == nil || j.file == nil {
		return nil
	}
	return j
}

func (j *worktreeJournal) write(u unfinishedWorktree) error {
	if j == nil {
		return nil
	}
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return os.ErrClosed
	}
	if err := j.file.Truncate(0); err != nil {
		return err
	}
	_, err = j.file.WriteAt(b, 0)
	return err
}

// clear is called before anybody else gets to work in the finished worktree, so it has to reach the disk.
func (j *worktreeJournal) clear() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return os.ErrClosed
	}
	return errors.Join(j.file.Truncate(0), j.file.Sync())
}

// DiscardUnfinishedWorktree removes what journal says that a daemon which is gone left of a worktree it was creating, and nil means that nothing is left. The caller holds the lock on journal, so nothing of that creation is still at work. started is when this daemon started: a worktree that is newer was not made by the last one. Whenever it is not certain that all of it was made by the creation and holds no work, nothing is touched and the error says why.
func (s *Service) DiscardUnfinishedWorktree(ctx context.Context, journal *os.File, started time.Time) error {
	info, err := journal.Stat()
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.NewSectionReader(journal, 0, info.Size()))
	if err != nil {
		return err
	}
	var u unfinishedWorktree
	if err := json.Unmarshal(raw, &u); err != nil {
		return fmt.Errorf("it is not known what was made: %w", err)
	}
	if u.Dir == "" && !u.NewBranch {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, worktreeRemoveTimeout)
	defer cancel()
	if err := s.checkUnfinishedRecords(ctx, u); err != nil {
		return err
	}
	if err := s.checkUnfinishedFolder(ctx, u, info.ModTime(), started); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	j := &worktreeJournal{file: journal}
	u.Removing = true
	if err := j.write(u); err != nil {
		return err
	}
	if u.Dir != "" {
		if err := s.discardWorktree(ctx, u.RepoRoot, u.Dir, u.DirMode); err != nil {
			return err
		}
	}
	failed := &WorktreeAddError{}
	_ = s.worktreeAddFailed(ctx, u.RepoRoot, u.Branch, u.NewBranch, failed)
	if failed.Left {
		return fmt.Errorf("branch %s could not be deleted", u.Branch)
	}
	return j.write(unfinishedWorktree{})
}

// checkUnfinishedRecords returns an error unless what git knows about the folder and the branch of u is what the creation told it.
func (s *Service) checkUnfinishedRecords(ctx context.Context, u unfinishedWorktree) error {
	entries, err := s.ListWorktrees(ctx, u.RepoRoot)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if samePath(e.Path, u.Dir) {
			// git writes zeros for the commit before it knows the branch.
			ours := (e.Branch == "" || e.Branch == u.Branch) && (e.Head == u.Commit || strings.Trim(e.Head, "0") == "")
			if e.Main || !ours {
				return fmt.Errorf("%s is another worktree now, or has new commits", u.Dir)
			}
		} else if u.NewBranch && e.Branch == u.Branch {
			return fmt.Errorf("branch %s is checked out in %s", u.Branch, e.Path)
		}
	}
	if !u.NewBranch || branchMissing(ctx, u.RepoRoot, u.Branch) {
		return nil
	}
	tip, err := revParse(ctx, u.RepoRoot, "refs/heads/"+u.Branch)
	if err == nil && tip != u.Commit {
		err = fmt.Errorf("branch %s has moved since", u.Branch)
	}
	return err
}

// checkUnfinishedFolder returns an error unless everything in the folder of u comes from the creation. written is when u was.
func (s *Service) checkUnfinishedFolder(ctx context.Context, u unfinishedWorktree, written, started time.Time) error {
	if u.Dir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Dir(u.Dir)); err != nil {
		// It may be on a disk that is not connected.
		return err
	}
	info, err := os.Lstat(u.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	link, linkErr := os.Lstat(filepath.Join(u.Dir, ".git"))
	if !info.IsDir() || linkErr == nil && (link.IsDir() || link.ModTime().After(started)) {
		return fmt.Errorf("%s is something else now", u.Dir)
	}
	if u.Removing {
		// Files are missing, .gitignore perhaps as well, so git cannot tell what is new. All that was there when the removal began was to go.
		return filepath.WalkDir(u.Dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			info, err := e.Info()
			if err == nil && info.ModTime().After(written) {
				err = fmt.Errorf("%s was written since", path)
			}
			return err
		})
	}
	if err := checkoutUntouched(ctx, u); err != nil {
		return err
	}
	if linkErr == nil {
		if risk := s.AtRiskLocalFiles(ctx, u.Dir, u.RepoRoot); risk.Unknown || risk.Total > 0 {
			return fmt.Errorf("%s may hold ignored files that are nowhere else", u.Dir)
		}
	}
	return nil
}

// checkoutUntouched returns an error when a file in the folder of u is neither one of its commit nor ignored. Files that are missing were not checked out yet. It compares with an index of its own, because the worktree may not have one yet, nor its .git file any more.
func checkoutUntouched(ctx context.Context, u unfinishedWorktree) error {
	gitDir, err := runGit(ctx, u.RepoRoot, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "kaji-unfinished-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	env := []string{"GIT_DIR=" + strings.TrimRight(gitDir, "\r\n"), "GIT_WORK_TREE=" + u.Dir, "GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	for _, args := range [][]string{
		{"read-tree", u.Commit},
		{"diff", "--name-only", "--no-ext-diff", "--diff-filter=d"},
		{"ls-files", "--others", "--exclude-standard"},
	} {
		// The main checkout may leave files out, or have a process that watches it.
		out, err := runGitEnv(ctx, u.Dir, env, append([]string{"-c", "core.sparseCheckout=false", "-c", "core.fsmonitor=false"}, args...)...)
		if err != nil {
			return err
		}
		if name := firstLine(out); name != "" {
			return fmt.Errorf("%s holds %s, which the commit does not", u.Dir, name)
		}
	}
	return nil
}
