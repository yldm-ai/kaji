//go:build !js

package git

import (
	"context"
	"errors"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/repo/acceptance"
)

// AcceptancePolicy is what the project of cwd asks for before work is accepted: the strictest of the kaji.yaml in the checkout, in the main checkout, and on the default branch as it was last fetched. A branch can add the rule, but not take it away for itself.
func (s *Service) AcceptancePolicy(ctx context.Context, cwd string) (acceptance.Policy, error) {
	var policy acceptance.Policy
	root, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		// No repository, so there is nothing to merge and no branch to start.
		return policy, nil
	}
	dirs := []string{root}
	if main, ok := s.MainRepoRoot(ctx, cwd); ok && main != root {
		dirs = append(dirs, main)
	}
	var files [][]byte
	for _, dir := range dirs {
		b, err := realpath.ReadInRepository(dir, "kaji.yaml")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return policy, err
		}
		files = append(files, b)
	}
	if out, err := runGit(ctx, root, "show", "refs/remotes/origin/"+s.DefaultBranch(ctx, root)+":kaji.yaml"); err == nil {
		files = append(files, []byte(out))
	}
	for _, b := range files {
		p, err := acceptance.Parse(b)
		if err != nil {
			return policy, err
		}
		policy = policy.Stricter(p)
	}
	return policy, nil
}

// requireEvidence refuses a change request that lacks the acceptance evidence its project asks for. It returns the head commit that was tried, "" in a project that asks for none.
func (s *Service) requireEvidence(ctx context.Context, f Forge, cwd string, number int) (string, error) {
	policy, err := s.AcceptancePolicy(ctx, cwd)
	if err != nil || !policy.Evidence {
		return "", err
	}
	pr, err := f.GetPR(ctx, cwd, number)
	if err != nil {
		return "", err
	}
	return pr.HeadSHA, acceptance.Check(pr.Body, pr.HeadSHA)
}

// refuseAutoMerge keeps auto-merge off in a project that asks for evidence, as the forge would also merge what is pushed after it was tried.
func (s *Service) refuseAutoMerge(ctx context.Context, cwd string) error {
	policy, err := s.AcceptancePolicy(ctx, cwd)
	if err == nil && policy.Evidence {
		err = errors.New("the project merges only what was tried on a real device or host (acceptance.evidence in kaji.yaml), and auto-merge would also merge commits that are pushed later: merge it once its checks have passed")
	}
	return err
}
