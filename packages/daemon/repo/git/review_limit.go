//go:build !js

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"go.yaml.in/yaml/v3"
)

// ParseReviewLimit reads acceptance.reviewLimit from a kaji.yaml file. 0 means no limit.
func ParseReviewLimit(file []byte) (int, error) {
	// A file that says nothing about acceptance may be broken elsewhere, which is not for this to report.
	if !bytes.Contains(file, []byte("acceptance")) {
		return 0, nil
	}
	var doc struct {
		Acceptance struct {
			ReviewLimit int `yaml:"reviewLimit"`
		} `yaml:"acceptance"`
	}
	if err := yaml.Unmarshal(file, &doc); err != nil {
		return 0, fmt.Errorf("the acceptance section of kaji.yaml cannot be read: %w", err)
	}
	if doc.Acceptance.ReviewLimit < 0 {
		return 0, errors.New("kaji.yaml: acceptance.reviewLimit cannot be negative")
	}
	return doc.Acceptance.ReviewLimit, nil
}

// stricterReviewLimit returns the tighter positive limit of a and b, so that a branch cannot lift or raise the rule it works under.
func stricterReviewLimit(a, b int) int {
	if a == 0 || b != 0 && b < a {
		return b
	}
	return a
}

// ReviewLimit is how many tasks the project of cwd allows In Review before new work pauses: the strictest acceptance.reviewLimit of the kaji.yaml in the checkout, in the main checkout, and on the default branch as it was last fetched. 0 means no limit.
func (s *Service) ReviewLimit(ctx context.Context, cwd string) (int, error) {
	root, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		// No repository, so there is no branch to start under a project limit.
		return 0, nil
	}
	dirs := []string{root}
	if main, ok := s.MainRepoRoot(ctx, cwd); ok && main != root {
		dirs = append(dirs, main)
	}
	var files [][]byte
	for _, dir := range dirs {
		b, err := realpath.ReadInRepository(dir, "kaji.yaml")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		files = append(files, b)
	}
	if out, err := runGit(ctx, root, "show", "refs/remotes/origin/"+s.DefaultBranch(ctx, root)+":kaji.yaml"); err == nil {
		files = append(files, []byte(out))
	}
	limit := 0
	for _, b := range files {
		n, err := ParseReviewLimit(b)
		if err != nil {
			return 0, err
		}
		limit = stricterReviewLimit(limit, n)
	}
	return limit, nil
}
