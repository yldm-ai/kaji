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

// openACPFile opens the folder of the workspace that holds the file an agent names, once the links on the way are followed, and gives the file's name in it. A link may lead from one of the folders into another. The folder is held open and every name below it is opened from there, so a link that takes the place of a folder in the meantime leads nowhere.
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
	folders := append([]string{cwd}, extra...)
	dir, name := folderOf(realpath.Follow(target), folders)
	if dir == "" {
		return nil, "", leadsOut(requested, target, folders)
	}
	root, err := os.OpenRoot(dir)
	return root, name, err
}

// folderOf is the innermost of folders that holds the resolved path real, and the name of real in it. Folders are compared as the system knows them, since their names can differ in case or by a link. It is "" for a path that lies in none of them.
func folderOf(real string, folders []string) (dir, name string) {
	infos := make([]os.FileInfo, 0, len(folders))
	for _, folder := range folders {
		if info, err := os.Stat(folder); err == nil {
			infos = append(infos, info)
		}
	}
	for dir, name = real, "."; dir != ""; {
		if info, err := os.Stat(dir); err == nil && slices.ContainsFunc(infos, func(folder os.FileInfo) bool { return os.SameFile(folder, info) }) {
			return dir, name
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir, name = parent, filepath.Join(filepath.Base(dir), name)
	}
	return "", ""
}

// leadsOut names the first link on the way to target that leaves the folders.
func leadsOut(requested, target string, folders []string) error {
	link := target
	for at := target; ; at = filepath.Dir(at) {
		if dir, _ := folderOf(realpath.Follow(at), folders); dir != "" || at == filepath.Dir(at) {
			break
		}
		link = at
	}
	if realpath.Follow(link) == "" {
		return fmt.Errorf("path %q leads nowhere: the link %q leads in a circle", requested, link)
	}
	return fmt.Errorf("path %q escapes the workspace: the link %q leads out of it", requested, link)
}
