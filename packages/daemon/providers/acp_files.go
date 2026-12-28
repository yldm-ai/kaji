//go:build !js

package providers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/store"
)

// resolveACPPath is the path an agent names, which must lie in cwd or in one of the further folders of its workspace as it is written. Where its links lead is openACPFile's to say.
func resolveACPPath(cwd, requested string, extra ...string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		return "", errors.New("empty path")
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.IsAbs(requested) {
		target = filepath.Clean(requested)
	} else {
		target = filepath.Clean(filepath.Join(absCwd, requested))
	}
	inside := func(dir string) bool {
		rel, err := filepath.Rel(dir, target)
		return err == nil && filepath.IsLocal(rel)
	}
	if !inside(absCwd) && !slices.ContainsFunc(extra, inside) {
		return "", fmt.Errorf("path %q escapes workspace %q", requested, absCwd)
	}
	if store.OwnFile(target) {
		return "", store.ErrOwnFile
	}
	return target, nil
}

// openACPFile opens the folder of the workspace that holds the file an agent names, once the links on the way are followed, and gives the file's name in it.
//
// Note: see .agents/notes/implemented/bug-fix/2026-12-28-agent-files-stay-in-the-workspace.md.
func openACPFile(cwd, requested string, extra ...string) (*os.Root, string, error) {
	target, err := resolveACPPath(cwd, requested, extra...)
	if err != nil {
		return nil, "", err
	}
	if _, err := os.Stat(cwd); err != nil {
		return nil, "", err
	}
	root, name, err := realpath.OpenIn(target, append([]string{cwd}, extra...)...)
	if link := (*realpath.LinkError)(nil); errors.As(err, &link) {
		return nil, "", fmt.Errorf("path %q escapes the workspace: %w", requested, err)
	}
	return root, name, err
}
