//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sync/semaphore"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	// notUpToDateRe matches the files that keep git from putting a checkout back, because they were edited since.
	notUpToDateRe = regexp.MustCompile(`Entry '(.+)' not uptodate|Entry '(.+)' would be overwritten`)
	// stepOwnFailureRe matches what git itself reports when an operation cannot go on, which no hook caused.
	stepOwnFailureRe = regexp.MustCompile(`(?i)would be overwritten|execution failed:|gpg failed to sign|unable to (?:create|write)|cannot lock ref`)
	// replayProgressRe matches the counter a rebase writes over itself.
	replayProgressRe = regexp.MustCompile(`(?:Rebasing|Executing) \(\d+/\d+\)[^\r\n]*\r`)
)

// Operate goes on with the merge, rebase or cherry-pick that waits in a checkout, or gives it up. One request at a time works on a checkout: git has no lock of its own around a whole rebase.
func (s *Service) Operate(ctx context.Context, req protocol.CheckoutOperationRequest) protocol.CheckoutOperationResponse {
	resp := protocol.CheckoutOperationResponse{Cwd: req.Cwd}
	err := s.operate(ctx, req, &resp)
	resp.Success, resp.Error = err == nil, ToCheckoutError(err)
	return resp
}

func (s *Service) operate(ctx context.Context, req protocol.CheckoutOperationRequest, resp *protocol.CheckoutOperationResponse) error {
	cwd := req.Cwd
	if err := s.requireRepo(ctx, cwd); err != nil {
		return err
	}
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return fmt.Errorf("the git directory of %s cannot be found", cwd)
	}
	v, _ := s.operations.LoadOrStore(layout.gitDir, semaphore.NewWeighted(1))
	sem := v.(*semaphore.Weighted)
	if err := sem.Acquire(ctx, 1); err != nil {
		return err
	}
	defer sem.Release(1)
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()

	op := operationIn(layout.gitDir)
	switch {
	case op == "":
		if other, err := unfinishedOperation(ctx, cwd); err != nil {
			return err
		} else if other != "" {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, fmt.Sprintf("A %s waits in %s, which only git itself can go on with or undo", other, cwd))
		}
		what := "merge, rebase or cherry-pick"
		if req.Operation != "" {
			what = string(req.Operation)
		}
		return NewCheckoutError(protocol.CheckoutErrNoOperation, fmt.Sprintf("No %s waits in %s: it was finished or aborted, or there was none", what, cwd))
	case req.Operation != "" && req.Operation != op:
		return NewCheckoutError(protocol.CheckoutErrNoOperation, fmt.Sprintf("The %s in %s is over, and a %s waits there now", req.Operation, cwd, op))
	}
	resp.Operation = op
	stash := runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", "refs/stash")
	defer func() {
		// git says so only beside its other messages, and ends well all the same.
		resp.StashKept = runGitOut(context.WithoutCancel(ctx), cwd, "rev-parse", "--verify", "--quiet", "refs/stash") != stash
	}()
	switch req.Action {
	case protocol.CheckoutOperationContinue:
		return s.continueOperation(ctx, cwd, layout.gitDir, op, resp)
	case protocol.CheckoutOperationAbort:
		return s.abortOperation(ctx, cwd, op, resp)
	}
	return NewCheckoutError(protocol.CheckoutErrInvalidRequest, fmt.Sprintf("unknown action %q", req.Action))
}

// continueOperation has git go on with op without an editor, so each commit gets the message git prepared. A commit that nothing is left of is dropped, as git does in most cases by itself.
func (s *Service) continueOperation(ctx context.Context, cwd, gitDir string, op protocol.GitOperation, resp *protocol.CheckoutOperationResponse) error {
	if files := unmergedFiles(ctx, cwd); len(files) > 0 {
		return &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: fmt.Sprintf("The %s cannot go on while files are in conflict. Resolve and stage them first", op), ConflictFiles: files, Operation: op}
	}
	for {
		staged, err := changedNames(ctx, cwd, "--cached", "HEAD")
		if err != nil {
			return err
		}
		pick := revision(ctx, cwd, "CHERRY_PICK_HEAD")
		if err := s.refuseUnstaged(ctx, cwd, op, staged, pick); err != nil {
			return err
		}
		if op == protocol.GitOperationCherryPick && pick == "" && len(staged) > 0 {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, "The next commit cannot be picked while other changes are staged. Commit or unstage them first: "+someNames(staged))
		}
		args := []string{string(op), "--continue"}
		if len(staged) == 0 && op != protocol.GitOperationMerge {
			at := pick
			if op == protocol.GitOperationRebase {
				at = emptiedStep(ctx, cwd, gitDir)
			}
			// A rebase of the merge backend drops the commit itself.
			if _, err := os.Stat(filepath.Join(gitDir, "rebase-merge")); err != nil && (at != "" || op == protocol.GitOperationRebase) {
				args[1] = "--skip"
			}
			if at != "" {
				resp.Skipped = append(resp.Skipped, describeCommit(ctx, cwd, at))
			}
		}
		_, err = runGitWith(ctx, cwd, []string{"GIT_EDITOR=:", "GIT_SEQUENCE_EDITOR=:"}, args...)
		// What has happened is read also when git ran out of time.
		ctx := context.WithoutCancel(ctx)
		waits := operationIn(gitDir) == op
		if waits {
			resp.At = stoppedAt(ctx, cwd)
		}
		if err == nil {
			resp.Waiting = waits
			return nil
		}
		if files := unmergedFiles(ctx, cwd); len(files) > 0 {
			return &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: fmt.Sprintf("The %s went on and stopped at the next conflict, in %s", op, resp.At), ConflictFiles: files, Operation: op}
		}
		if next := revision(ctx, cwd, "CHERRY_PICK_HEAD"); waits && next != "" && next != pick && !s.HasStagedChanges(ctx, cwd) {
			// It stopped again, at a commit whose changes are all there already.
			continue
		}
		return s.stepFailure(ctx, cwd, err)
	}
}

// emptiedStep is the commit a rebase waits at whose changes are not in the index, or "" when it waits for something else: a step marked for editing, or one that the user has committed by hand.
func emptiedStep(ctx context.Context, cwd, gitDir string) string {
	if _, err := os.Stat(filepath.Join(gitDir, "rebase-merge", "amend")); err == nil {
		return ""
	}
	if strings.HasPrefix(runGitOut(ctx, cwd, "reflog", "show", "-1", "--format=%gs", "HEAD", "--"), "commit") {
		return ""
	}
	return revision(ctx, cwd, "REBASE_HEAD")
}

// refuseUnstaged fails while a file that belongs to the step that waits has changes which are not staged. git leaves them out of a merge or cherry-pick without a word, and refuses to go on with a rebase.
func (s *Service) refuseUnstaged(ctx context.Context, cwd string, op protocol.GitOperation, staged []string, pick string) error {
	unstaged, err := changedNames(ctx, cwd, "--ignore-submodules")
	if err != nil || len(unstaged) == 0 {
		return err
	}
	if op != protocol.GitOperationRebase {
		own := staged
		if op == protocol.GitOperationMerge {
			own = append(own, nulList(runGitOut(ctx, cwd, "diff", "--name-only", "--no-renames", "-z", "HEAD...MERGE_HEAD"))...)
		} else if pick != "" {
			own = append(own, commitNames(ctx, cwd, pick)...)
		}
		unstaged = slices.DeleteFunc(unstaged, func(name string) bool { return !slices.Contains(own, name) })
	}
	if len(unstaged) == 0 {
		return nil
	}
	return NewCheckoutError(protocol.CheckoutErrNotAllowed, fmt.Sprintf("The %s cannot go on while these files have changes that are not staged. Stage or discard them first: %s", op, someNames(unstaged)))
}

// stepFailure classifies why git did not go on, as commitFailure does for a commit.
func (s *Service) stepFailure(ctx context.Context, cwd string, err error) error {
	var ge *gitCmdError
	if !errors.As(err, &ge) || errors.Is(ge.err, context.DeadlineExceeded) {
		return err
	}
	ge.stderr = replayProgressRe.ReplaceAllString(ge.stderr, "")
	output := ge.output()
	if stepOwnFailureRe.MatchString(output) {
		return ge
	}
	if ce := classifyCommitOutput(output, s.hasCommitHook(ctx, cwd)); ce != nil {
		return ce
	}
	return ge
}

// abortOperation puts the checkout back to before op. What belongs to the operation is lost, apart from what resetMerge keeps, and edits in other files stay or are kept under a ref.
func (s *Service) abortOperation(ctx context.Context, cwd string, op protocol.GitOperation, resp *protocol.CheckoutOperationResponse) error {
	unmerged := unmergedFiles(ctx, cwd)
	abort := []string{string(op), "--abort"}
	var err error
	if op == protocol.GitOperationRebase {
		// A rebase starts with clean files, or sets the changes aside, but its abort resets every file, also one that was edited for something else meanwhile.
		if resp.KeptFiles, err = editedBesideRebase(ctx, cwd, unmerged); err != nil {
			return err
		}
		if len(resp.KeptFiles) > 0 {
			resp.KeptRef = mergeUndoRef()
			if _, err := PinSnapshot(ctx, cwd, resp.KeptRef); err != nil {
				return err
			}
		}
		_, err = runGit(ctx, cwd, abort...)
	} else {
		var kept undone
		kept, err = s.resetMerge(ctx, cwd, operationSides(ctx, cwd, op), abort, unmerged, false, false)
		resp.KeptFiles, resp.KeptRef = kept.files, kept.ref
	}
	var ge *gitCmdError
	if errors.As(err, &ge) {
		if m := notUpToDateRe.FindStringSubmatch(ge.stderr); m != nil {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, fmt.Sprintf("The %s was not aborted, because that would overwrite your changes in %s. Commit or discard them first", op, m[1]+m[2]))
		}
	}
	return err
}

// editedBesideRebase are the files with changes that neither the commit being replayed nor its conflicts explain.
func editedBesideRebase(ctx context.Context, cwd string, unmerged []string) ([]string, error) {
	changed, err := changedNames(ctx, cwd, "HEAD")
	if err != nil {
		return nil, err
	}
	own := unmerged
	if head := revision(ctx, cwd, "REBASE_HEAD"); head != "" {
		own = append(slices.Clone(unmerged), commitNames(ctx, cwd, head)...)
	}
	return slices.DeleteFunc(changed, func(name string) bool { return slices.Contains(own, name) }), nil
}

// operationSides are the arguments with which git merge-tree makes what op made in cwd, for resetMerge. They are nil for the pick of a merge or of the first commit, and a git before 2.40 knows none for a pick.
func operationSides(ctx context.Context, cwd string, op protocol.GitOperation) []string {
	if op == protocol.GitOperationMerge {
		return []string{"HEAD", "MERGE_HEAD"}
	}
	pick := revision(ctx, cwd, "CHERRY_PICK_HEAD")
	if pick == "" {
		// Between two picks the files are those of HEAD.
		return []string{"HEAD", "HEAD"}
	}
	if parents := strings.Fields(runGitOut(ctx, cwd, "rev-parse", pick+"^@")); len(parents) == 1 {
		return []string{"--merge-base=" + parents[0], "HEAD", pick}
	}
	return nil
}

// revision is the commit name points at, or "".
func revision(ctx context.Context, cwd, name string) string {
	return strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", name))
}

// commitNames are the files that commit changed against any of its parents.
func commitNames(ctx context.Context, cwd, commit string) []string {
	return nulList(runGitOut(ctx, cwd, "diff-tree", "--no-commit-id", "--name-only", "--no-renames", "--root", "-m", "-r", "-z", commit))
}

// describeCommit names commit by its short hash and subject.
func describeCommit(ctx context.Context, cwd, commit string) string {
	return strings.TrimSpace(runGitOut(ctx, cwd, "show", "--no-patch", "--format=%h %s", commit))
}

// stoppedAt describes the commit that a rebase or cherry-pick waits at, "" when it waits between two.
func stoppedAt(ctx context.Context, cwd string) string {
	for _, head := range []string{"CHERRY_PICK_HEAD", "REBASE_HEAD"} {
		if commit := revision(ctx, cwd, head); commit != "" {
			return describeCommit(ctx, cwd, commit)
		}
	}
	return ""
}

// someNames lists the first of names and how many more there are.
func someNames(names []string) string {
	const most = 5
	text := strings.Join(names[:min(len(names), most)], ", ")
	if more := len(names) - most; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}
