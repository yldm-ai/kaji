//go:build !js && !ios && !android

package localdaemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// bundledCommands are the programs beside the app's executable that go on after the app quits, or are started by one that does. Only Kaji Studio brings the second one.
var bundledCommands = []string{"kaji-cli", "kaji-stage"}

// inAppImage reports whether dir lies in the mount of the AppImage the app runs from. What an app starts inherits the variables, so they alone do not tell.
func inAppImage(dir string) bool {
	mount := os.Getenv("APPDIR")
	if os.Getenv("APPIMAGE") == "" || !filepath.IsAbs(mount) {
		return false
	}
	if real, err := filepath.EvalSymlinks(mount); err == nil {
		mount = real
	}
	return dir == mount || strings.HasPrefix(dir, mount+string(filepath.Separator))
}

// commandsRoot is where the commands of an AppImage are kept, away from caches, which may be emptied while a daemon runs from it.
func commandsRoot() (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(data, core.App().ID, "commands"), nil
}

// keepCommands copies the commands in dir to root and returns the folder that always holds the newest ones. An AppImage is mounted only while the app runs, but the daemon and the sessions it runs go on when the app quits. Each version has a folder of its own beside the link "current", so that a daemon that still runs keeps its file. Services and ~/.local/bin/kaji name the link.
func keepCommands(root, dir, version string) (string, error) {
	info, err := os.Stat(filepath.Join(dir, bundledCommands[0]))
	if err != nil {
		return "", err
	}
	// Two builds may have one version, such as a build of one's own and a release.
	name := fmt.Sprintf("%s-%d-%d", version, info.ModTime().Unix(), info.Size())
	kept, current := filepath.Join(root, name), filepath.Join(root, "current")
	if _, err := os.Stat(kept); err != nil {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", err
		}
		part, err := os.MkdirTemp(root, ".part-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(part)
		for i, command := range bundledCommands {
			err := copyCommand(filepath.Join(part, command), filepath.Join(dir, command))
			if i > 0 && errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
		}
		// Another start of the app may have been faster.
		if err := os.Rename(part, kept); err != nil {
			if _, statErr := os.Stat(kept); statErr != nil {
				return "", err
			}
		}
	}
	if link, err := os.Readlink(current); err != nil || link != name {
		next := filepath.Join(root, ".current-"+name)
		_ = os.Remove(next)
		if err := os.Symlink(name, next); err != nil {
			return "", err
		}
		if err := os.Rename(next, current); err != nil {
			return "", err
		}
	}
	dropCommands(root, name)
	return current, nil
}

func copyCommand(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// dropCommands removes the versions in root that no process runs from, except keep.
func dropCommands(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return
	}
	used := map[string]bool{keep: true}
	running, _ := filepath.Glob("/proc/[0-9]*/exe")
	for _, link := range running {
		if exe, err := os.Readlink(link); err == nil && filepath.Dir(filepath.Dir(exe)) == real {
			used[filepath.Base(filepath.Dir(exe))] = true
		}
	}
	for _, e := range entries {
		// The hidden ones belong to a start that is under way.
		if e.IsDir() && !used[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
