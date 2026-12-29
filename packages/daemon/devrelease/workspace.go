package devrelease

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

// Below apps are the CLI, tools and the clients. The clients need private modules, which a build of the backend must not ask for, and there is no list of them here: whatever is neither the CLI nor a tool counts as one.
const cliDir = "apps/cli"

// ToolDirs hold modules of their own without private dependencies.
var ToolDirs = []string{"apps/tools", "apps/kaji/tools"}

// VersionFiles are the places of the desktop app's nsgo.yaml, the one of now first. Versions are counted from the one in it. A commit has one of them.
var VersionFiles = []string{"apps/ade/nsgo.yaml", "apps/kaji/nsgo.yaml"}

// desktopPackage is the desktop app in the source tree src, as a package path for the go command there.
func desktopPackage(src string) (string, error) {
	for _, file := range VersionFiles {
		dir := path.Dir(file)
		if _, err := os.Stat(filepath.Join(src, filepath.FromSlash(dir), "main.go")); err == nil {
			return "./" + dir, nil
		}
	}
	return "", errors.New("expected a Kaji repository")
}

// IsClient reports whether a slash-separated path of the repository belongs to a client.
func IsClient(name string) bool {
	if name != "apps" && !strings.HasPrefix(name, "apps/") {
		return false
	}
	for _, dir := range append([]string{cliDir}, ToolDirs...) {
		if name == dir || strings.HasPrefix(name, dir+"/") {
			return false
		}
	}
	return true
}

// DropModules takes the modules out of the go.work in src whose directories, such as "apps/kaji", drop names. The go command fails when one of them is missing or needs a module nobody can get.
func DropModules(src string, drop func(dir string) bool) error {
	path := filepath.Join(src, "go.work")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	work, err := modfile.ParseWork(path, data, nil)
	if err != nil {
		return err
	}
	var dropped []string
	for _, use := range work.Use {
		if drop(filepath.ToSlash(filepath.Clean(use.Path))) {
			dropped = append(dropped, use.Path)
		}
	}
	for _, dir := range dropped {
		if err := work.DropUse(dir); err != nil {
			return err
		}
	}
	work.Cleanup()
	return os.WriteFile(path, modfile.Format(work.Syntax), 0o600)
}

// notBuilt reports whether a directory below apps is left out of a build of the CLI, which needs the tools as little as the clients.
func notBuilt(dir string) bool {
	return dir != cliDir && (dir == "apps" || strings.HasPrefix(dir, "apps/"))
}

// daemonArchiveExcludes names the trees that a build of the CLI does not need from commit rev.
func daemonArchiveExcludes(ctx context.Context, repo, rev string) ([]string, error) {
	excludes := []string{"docs", ".agents", ".claude"}
	apps, err := runIn(ctx, repo, nil, "git", "ls-tree", "--full-tree", "--name-only", rev, "apps/")
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Fields(apps) {
		if notBuilt(name) {
			excludes = append(excludes, name)
		}
	}
	return excludes, nil
}
