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

// sandboxGitTimeout bounds one step with a whole repository, such as the first bundle of a large one.
const sandboxGitTimeout = 15 * time.Minute

// sandboxTips is how many commits a host names as those it has.
const sandboxTips = 300

// SandboxSource is the state of a checkout as a sandbox gets it. Commit holds the files as they are now, with the changes that are not committed and new files that Git does not ignore. It is under no branch.
type SandboxSource struct {
	// Dir is the folder that was asked about, below Top.
	Top, Dir     string
	Commit, Head string
	// Remote is the address of origin, and GitDir the folder that Git keeps for this checkout.
	Remote, GitDir string
	ref            string
}

// SandboxSnapshot keeps the state of the checkout at cwd until Forget. id names it.
func SandboxSnapshot(ctx context.Context, cwd, id string) (SandboxSource, error) {
	ctx, cancel := context.WithTimeout(ctx, sandboxGitTimeout)
	defer cancel()
	out, err := runGit(ctx, cwd, "rev-parse", "--absolute-git-dir", "--show-toplevel", "--show-prefix")
	if err != nil {
		return SandboxSource{}, err
	}
	gitDir, rest, _ := strings.Cut(strings.TrimSuffix(out, "\n"), "\n")
	top, dir, _ := strings.Cut(rest, "\n")
	s := SandboxSource{GitDir: gitDir, Top: top, Dir: strings.TrimSuffix(strings.TrimSpace(dir), "/"), ref: "refs/kaji/sandbox/" + id}
	if head, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		s.Head = strings.TrimSpace(head)
	}
	s.Remote, _ = remoteURL(ctx, top)
	tree, err := snapshotTree(ctx, top, false)
	if err != nil {
		return s, err
	}
	// The ID makes each snapshot a commit of its own: a bundle with nothing new in it cannot be made, as for the same files twice within a second.
	args := []string{"commit-tree", tree, "-m", "kaji sandbox " + id}
	if s.Head != "" {
		args = append(args, "-p", s.Head)
	}
	out, err = runGitEnv(ctx, top, snapshotIdentity, args...)
	if err != nil {
		return s, err
	}
	s.Commit = strings.TrimSpace(out)
	return s, PinRef(ctx, top, s.ref, s.Commit)
}

// Forget lets Git remove the snapshot.
func (s SandboxSource) Forget(ctx context.Context) error {
	_, err := runGit(ctx, s.Top, "update-ref", "-d", s.ref)
	return err
}

// Bundle writes the commits of the snapshot into file, without those that a host with the commits have has.
func (s SandboxSource) Bundle(ctx context.Context, file string, have []string) error {
	ctx, cancel := context.WithTimeout(ctx, sandboxGitTimeout)
	defer cancel()
	// A commit that is unknown here would fail the command.
	known, err := runGitInput(ctx, s.Top, nil, strings.Join(have, "\n")+"\n", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return err
	}
	revs := s.ref + "\n"
	for line := range strings.Lines(known) {
		if sha, ok := strings.CutSuffix(strings.TrimSpace(line), " commit"); ok {
			revs += "^" + sha + "\n"
		}
	}
	_, err = runGitInput(ctx, s.Top, nil, revs, "bundle", "create", "--quiet", file, "--stdin")
	return err
}

// OpenSandboxRepo makes the bare repository at repo that the sandboxes of one repository share, unless it is there, and returns the newest commits it has. seed is a checkout of the same repository on this host, or "".
func OpenSandboxRepo(ctx context.Context, repo, seed string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, sandboxGitTimeout)
	defer cancel()
	if _, err := os.Stat(repo); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(repo), 0o700); err != nil {
			return nil, err
		}
		tmp, err := os.MkdirTemp(filepath.Dir(repo), ".new-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		if seed == "" {
			_, err = runGit(ctx, tmp, "init", "--quiet", "--bare", ".")
		} else if _, err = runGit(ctx, tmp, "clone", "--quiet", "--bare", "--local", seed, "."); err == nil {
			// A clone takes the branches of seed alone, and those of its remote are usually newer.
			_, err = runGit(ctx, tmp, "fetch", "--quiet", "--no-tags", seed, "+refs/remotes/*:refs/kaji/seed/*")
		}
		if err != nil {
			return nil, fmt.Errorf("prepare the repository of the sandbox: %w", err)
		}
		if err := os.Rename(tmp, repo); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	out, err := runGit(ctx, repo, "for-each-ref", "--sort=-committerdate", fmt.Sprintf("--count=%d", sandboxTips), "--format=%(objectname)")
	return strings.Fields(out), err
}

// WriteSandboxTree takes the commits of bundle into repo and gives the checkout tree the files of commit, at head. Files that Git ignores stay, so a build goes on from the results of the one before.
func WriteSandboxTree(ctx context.Context, repo, tree, bundle, id, commit, head string) error {
	ctx, cancel := context.WithTimeout(ctx, sandboxGitTimeout)
	defer cancel()
	if _, err := runGit(ctx, repo, "fetch", "--quiet", "--no-tags", bundle, "+refs/kaji/sandbox/"+id+":refs/kaji/jobs/"+id); err != nil {
		return fmt.Errorf("take the files: %w", err)
	}
	got, err := runGit(ctx, repo, "rev-parse", "--verify", "refs/kaji/jobs/"+id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(got) != commit {
		return errors.New("the uploaded files are not those of the command")
	}
	if head != "" {
		if _, err := runGit(ctx, repo, "update-ref", "refs/kaji/heads/"+id, head); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(tree, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := os.RemoveAll(tree); err != nil {
			return err
		}
		// --force: an entry may be left of a tree whose folder was removed.
		_, err = runGit(ctx, repo, "worktree", "add", "--quiet", "--force", "--detach", tree, commit)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := runGit(ctx, tree, "checkout", "--quiet", "--force", "--detach", commit); err != nil {
			return err
		}
		if _, err := runGit(ctx, tree, "clean", "-ffdq"); err != nil {
			return err
		}
	}
	if head == "" {
		return nil
	}
	_, err = runGit(ctx, tree, "reset", "--quiet", "--mixed", head)
	return err
}

// ForgetSandboxJob removes the references that keep the files of a command.
func ForgetSandboxJob(ctx context.Context, repo, id string) error {
	var errs []error
	for _, kind := range []string{"jobs", "heads"} {
		if _, err := runGit(ctx, repo, "update-ref", "-d", "refs/kaji/"+kind+"/"+id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
