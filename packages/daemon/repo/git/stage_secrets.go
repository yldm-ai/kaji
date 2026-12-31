//go:build !js

package git

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/secretfile"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StageAsking stages paths, or every change of the checkout when there are none, and does with untracked files among them that look like secrets what how says.
func (s *Service) StageAsking(ctx context.Context, cwd string, paths []string, how protocol.SecretFiles) error {
	if how == "" || how == protocol.SecretFilesInclude {
		return s.Stage(ctx, cwd, paths)
	}
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	root, err := s.RepoRoot(mctx, cwd)
	if err != nil {
		return err
	}
	specs := []string{":/"}
	if len(paths) > 0 {
		specs = literalPaths(paths)
	}
	list := func(which ...string) ([]string, error) {
		out, err := runGit(mctx, cwd, slices.Concat([]string{"ls-files", "--full-name", "-z"}, which, []string{"--"}, specs)...)
		return nulList(out), err
	}
	untracked, err := list("--others", "--exclude-standard")
	if err != nil {
		return err
	}
	var secrets, rest []string
	for _, name := range untracked {
		if secretfile.Holds(root, name) {
			secrets = append(secrets, name)
		} else {
			rest = append(rest, name)
		}
	}
	switch {
	case len(secrets) == 0:
		return s.Stage(ctx, cwd, paths)
	case how != protocol.SecretFilesLeaveOut:
		slices.Sort(secrets)
		looks := "look like secrets and are"
		if len(secrets) == 1 {
			looks = "looks like a secret and is"
		}
		return &protocol.CheckoutError{Code: protocol.CheckoutErrSecretFiles, SecretFiles: secrets, Message: fmt.Sprintf("Nothing was staged: %s %s not in git yet. Leave them out, or say that they belong into the commit", strings.Join(secrets, ", "), looks)}
	}
	// Each file by its name, because git add with several paths and an exclusion skips the other files of a new folder without a word.
	modified, err := list("--modified")
	if err != nil {
		return err
	}
	rest = append(rest, slices.Compact(modified)...)
	if len(rest) == 0 {
		return nil
	}
	_, err = runGitStdin(mctx, root, strings.Join(literalPaths(rest), "\x00"), "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul")
	return err
}
