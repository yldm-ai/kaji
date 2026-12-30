//go:build !js && !ios && !android

package gc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// tempNames are the temporary files and directories that one operation makes and removes again, so an old one was left by a process that was killed. Names whose files a running session, a worker or a user may still need are left out on purpose: kaji-mcp-, kaji-picture-, kaji-agent-, kaji-cluster-, kaji-demo- and kaji-prompt-. The number is what os.MkdirTemp appends, so a folder that somebody named kaji-check-results stays.
var tempNames = regexp.MustCompile(`^(kaji-(snapshot|photo|check|start|playtest|release-test|swarm)-\d+|kaji-task-\d+\.patch|kaji-stt-\d+\.wav)$`)

// goBuildNames are the work directories of the go command, which removes its own when it ends by itself. One of Kaji's holds about a gigabyte, and every killed build or test leaves one.
var goBuildNames = regexp.MustCompile(`^go-build\d+$`)

// GoBuildAge is how long nothing in a work directory of the go command must have changed until it counts as left behind. A build writes there all the time, and a program or test that it started runs from there, however long it takes.
const GoBuildAge = 3 * time.Hour

// storeTempNames are the leftovers of installing a daemon version, in the directory that holds the versions.
var storeTempNames = regexp.MustCompile(`^\.(trial|package|source|receiving)-.+$`)

// partialNames are downloads of a daemon version that did not finish.
var partialNames = regexp.MustCompile(`^download-.+$`)

// TempPlace is a directory with names in it that may go when nothing in them changed for Age.
type TempPlace struct {
	Dir   string
	Names *regexp.Regexp
	Age   time.Duration
}

// tempDirs lists the temporary directories of this user.
func tempDirs() []string {
	dirs := []string{os.TempDir()}
	if dir := os.Getenv("GOTMPDIR"); filepath.IsAbs(dir) && !slices.Contains(dirs, filepath.Clean(dir)) {
		dirs = append(dirs, filepath.Clean(dir))
	}
	return dirs
}

// GoBuildPlaces lists where builds that were killed leave their work directories, which go after GoBuildAge, or after age when that is shorter.
func GoBuildPlaces(age time.Duration) []TempPlace {
	var places []TempPlace
	for _, dir := range tempDirs() {
		places = append(places, TempPlace{dir, goBuildNames, min(age, GoBuildAge)})
	}
	return places
}

// TempPlaces lists where temporary files are left, which go after age: the temporary directories of this user, with GoBuildPlaces, and builds, the directory with the daemon versions.
func TempPlaces(builds string, age time.Duration) []TempPlace {
	places := GoBuildPlaces(age)
	for _, dir := range tempDirs() {
		places = append(places, TempPlace{dir, tempNames, age})
	}
	places = append(places, TempPlace{builds, storeTempNames, age})
	downloads, _ := filepath.Glob(filepath.Join(builds, "downloads", "*"))
	for _, dir := range downloads {
		places = append(places, TempPlace{dir, partialNames, age})
	}
	return places
}

// TempItem is a temporary file or directory that went, or would go.
type TempItem struct {
	Path  string
	Bytes int64
}

// PruneTemp removes what is in places when nothing in it changed for their age, no program runs from it, and none is known to have a file in it open. inUse returns the executables that run from a directory.
func PruneTemp(ctx context.Context, places []TempPlace, now time.Time, inUse func(dir string) ([]fs.FileInfo, error), dryRun bool) ([]TempItem, error) {
	var items []TempItem
	var errs []error
	for _, place := range places {
		entries, err := os.ReadDir(place.Dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		var running []fs.FileInfo
		var open map[string]bool
		asked, askedOpen := false, false
		for _, e := range entries {
			if !place.Names.MatchString(e.Name()) || !e.IsDir() && !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil || now.Sub(info.ModTime()) < place.Age {
				continue
			}
			if !asked {
				asked = true
				if running, err = inUse(place.Dir); err != nil {
					errs = append(errs, err)
					break
				}
			}
			path := filepath.Join(place.Dir, e.Name())
			size, newest, err := usage(ctx, path, running)
			// What cannot be read completely is another user's, or in use.
			if err != nil || now.Sub(newest) < place.Age {
				continue
			}
			if !askedOpen {
				askedOpen, open = true, openIn(ctx, place.Dir)
			}
			if open[e.Name()] {
				continue
			}
			if !dryRun {
				if err := os.RemoveAll(path); err != nil {
					if !errors.Is(err, fs.ErrPermission) {
						errs = append(errs, err)
					}
					continue
				}
			}
			items = append(items, TempItem{path, size})
		}
	}
	return items, errors.Join(append(errs, ctx.Err())...)
}

var errInUse = errors.New("a program runs from here")

// usage returns the size of path with everything in it and when something there last changed. It fails when one of running is in it.
func usage(ctx context.Context, path string, running []fs.FileInfo) (size int64, newest time.Time, err error) {
	err = filepath.WalkDir(path, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if t := info.ModTime(); t.After(newest) {
			newest = t
		}
		if info.Mode().IsRegular() {
			size += onDisk(info.Size())
			for _, r := range running {
				if os.SameFile(info, r) {
					return errInUse
				}
			}
		}
		return nil
	})
	return size, newest, err
}
