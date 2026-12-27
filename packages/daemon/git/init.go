//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Init makes a git repository of dir and commits nothing. A folder inside another repository is refused, and so are the home folder and the folders around it, whose repository would take in everything the user has. dir may be the top of a repository already, which it stays.
func (s *Service) Init(ctx context.Context, dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("a repository needs the full path of its folder")
	}
	if layout, ok := s.repoLayout(ctx, dir); ok {
		if layout.dirInRepo == "" {
			return nil
		}
		return fmt.Errorf("%s is already inside the git repository %s", dir, layout.topLevel)
	}
	if holdsHome(dir) {
		return fmt.Errorf("%s holds your home folder, which is no place for a repository", dir)
	}
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	args := []string{"init", "--quiet"}
	// Without a setting of the user's, git names the first branch master and says at length that this will change.
	if name, _ := runGit(ctx, dir, "config", "--get", "init.defaultBranch"); strings.TrimSpace(name) == "" {
		args = append([]string{"-c", "init.defaultBranch=main"}, args...)
	}
	_, err := runGit(ctx, dir, args...)
	return err
}
