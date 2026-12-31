//go:build !js

package git

import (
	"context"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// LastCommit is the last commit of cwd, and why it cannot be amended. base is the branch its work goes back to, or "" for the one that new work starts from.
func (s *Service) LastCommit(ctx context.Context, cwd, base string) (protocol.CheckoutLastCommit, error) {
	last := protocol.CheckoutLastCommit{Cwd: cwd}
	if err := s.requireRepo(ctx, cwd); err != nil {
		return last, err
	}
	last.Hash = strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"))
	if last.Hash != "" {
		message, err := runGit(ctx, cwd, "log", "-1", "--format=%B", last.Hash)
		if err != nil {
			return last, err
		}
		last.Message = strings.TrimSpace(message)
	}
	refused, err := s.refuseAmend(ctx, cwd, last.Hash, base)
	last.Refused = refused
	return last, err
}

// refuseAmend says why the commit head is not to be amended: others may have built on a commit that a remote or the base branch holds.
func (s *Service) refuseAmend(ctx context.Context, cwd, head, base string) (*protocol.CheckoutError, error) {
	op, err := unfinishedOperation(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if op != "" {
		return NewCheckoutError(protocol.CheckoutErrUnfinished, fmt.Sprintf("The last commit cannot be amended while a %s is unfinished", op)), nil
	}
	if head == "" {
		return NewCheckoutError(protocol.CheckoutErrNoCommit, "There is no commit yet that could be amended"), nil
	}
	if base == "" {
		base = s.BaseBranch(ctx, cwd)
	}
	branch := "refs/heads/" + s.CurrentBranch(ctx, cwd)
	refs := []string{strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--symbolic-full-name", "@{upstream}"))}
	if base != "" {
		refs = append(refs, s.branchRef(ctx, cwd, base))
	}
	for _, ref := range refs {
		if ref == "" || ref == branch || !s.resolvesToCommit(ctx, cwd, ref) {
			continue
		}
		if _, err := runGit(ctx, cwd, "merge-base", "--is-ancestor", head, ref); err == nil {
			return sharedCommit(ref), nil
		}
	}
	// A branch pushed without an upstream, or under another name.
	fresh, err := runGit(ctx, cwd, "rev-list", "--max-count=1", head, "--not", "--remotes")
	if err != nil || strings.TrimSpace(fresh) != "" {
		return nil, err
	}
	on, err := runGit(ctx, cwd, "for-each-ref", "--count=1", "--format=%(refname)", "--contains", head, "refs/remotes")
	return sharedCommit(strings.TrimSpace(on)), err
}

func sharedCommit(ref string) *protocol.CheckoutError {
	name := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
	return &protocol.CheckoutError{Code: protocol.CheckoutErrCommitShared, Branch: name, Message: fmt.Sprintf("The last commit is on %s already. Make a new commit instead", name)}
}

// Amend writes the last commit anew with the staged changes. See protocol.CheckoutAmendRequest.
func (s *Service) Amend(ctx context.Context, req protocol.CheckoutAmendRequest, base string) error {
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	last, err := s.LastCommit(ctx, req.Cwd, base)
	if err != nil {
		return err
	}
	if last.Refused != nil {
		return last.Refused
	}
	if req.Hash != "" && req.Hash != last.Hash {
		return NewCheckoutError(protocol.CheckoutErrCommitChanged, "Another commit is the last one meanwhile, so nothing was amended")
	}
	args := []string{"commit", "--amend"}
	if strings.TrimSpace(req.Message) == "" {
		args = append(args, "--no-edit")
	} else {
		args = append(args, "-m", req.Message)
	}
	staged := s.HasStagedChanges(ctx, req.Cwd)
	if !staged {
		// The message of a commit without changes can be written anew too.
		args = append(args, "--allow-empty")
	}
	if _, err := runGit(ctx, req.Cwd, args...); err != nil {
		if staged && strings.Contains(err.Error(), "asked to amend the most recent commit") {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, "The staged changes undo the last commit, so nothing would be left of it")
		}
		return s.commitFailure(ctx, req.Cwd, err)
	}
	return nil
}
