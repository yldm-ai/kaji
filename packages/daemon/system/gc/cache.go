//go:build !js && !ios && !android

// Package gc finds and removes files on this computer that can be made again: entries of build caches and temporary files that nothing uses any more. What belongs to a workspace is not its business; package server decides about worktrees.
package gc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// CacheGrace is the longest that the entries which a build may be using are kept for, on a low disk too. Go marks an entry as used at most once an hour, so one that a build has just read can look an hour old, and a long build reads it again much later. With 30 minutes on a low disk a release lost the standard library while it compiled.
const CacheGrace = 2 * time.Hour

// markInterval is how much older than its last use an entry can look (mtimeInterval of cmd/go/internal/cache).
const markInterval = time.Hour

// BuildingFunc says whether a build runs and since when the oldest one does, the zero time when that is unknown.
type BuildingFunc func() (since time.Time, running bool)

// QuietGrace takes the place of CacheGrace on a low disk while no build runs, since nothing can be about to read an older entry then. A cache that is over its limit has no grace at all at such a time.
const QuietGrace = 10 * time.Minute

// buildingRecheck is how old the answer that no build runs may be while entries younger than CacheGrace go.
var buildingRecheck = 250 * time.Millisecond

// ageStep is how finely entries are told apart by age.
const ageStep = 5 * time.Minute

// BuildCaches returns the build and test caches of this user that exist: that of Go, also where it was before GOCACHE moved it, and that of golangci-lint, which has the same layout.
func BuildCaches(ctx context.Context) []string {
	var dirs []string
	add := func(dir string) {
		// Go calls a cache that is switched off "off".
		if !filepath.IsAbs(dir) {
			return
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil && !slices.Contains(dirs, real) {
			dirs = append(dirs, real)
		}
	}
	user, _ := os.UserCacheDir()
	add(goCache(ctx))
	if user != "" {
		add(filepath.Join(user, "go-build"))
	}
	if dir := os.Getenv("GOLANGCI_LINT_CACHE"); dir != "" {
		add(dir)
	} else if user != "" {
		add(filepath.Join(user, "golangci-lint"))
	}
	return dirs
}

// goCache returns where GOCACHE puts the cache, "" when nothing does.
func goCache(ctx context.Context) string {
	if dir := os.Getenv("GOCACHE"); dir != "" {
		return dir
	}
	// It also knows what `go env -w` set.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", "env", "GOCACHE").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return goEnvFile("GOCACHE")
}

// goEnvFile returns what `go env -w` set for name. A daemon started by the system may not find the go command, while the builds it runs do.
func goEnvFile(name string) string {
	path := os.Getenv("GOENV")
	if path == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		path = filepath.Join(config, "go", "env")
	}
	// GOENV=off is no file either.
	data, _ := os.ReadFile(path)
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), name+"="); ok {
			return value
		}
	}
	return ""
}

// CacheResult is what PruneCache removed, or would remove.
type CacheResult struct {
	Files int
	Bytes int64
	// Total is the size of the cache before.
	Total int64
	// Short is how much more was to go, but was used too recently.
	Short int64
}

// PruneCache removes the entries of the Go build cache in dir that were not used for the longest time, until it holds at most limit bytes and at least free bytes went. While a build runs, everything it may have read stays (see graceOf), even if the cache then remains larger or the disk low: a build that loses an entry fails. When building says that none runs, the limit holds whatever the age of the entries, and for free only those used within QuietGrace stay, until a build starts; a nil building counts as one that runs. No more goes than is asked for, so the newest entries are there for the next build. It only touches files that are named like cache entries, so a directory that is no cache loses nothing. An entry that is missing is built again.
func PruneCache(ctx context.Context, dir string, limit, free int64, now time.Time, building BuildingFunc, dryRun bool) (CacheResult, error) {
	return pruneCache(ctx, dir, limit, free, now, building, dryRun, false)
}

// PruneCacheUnderPressure trims a cache to its hard limit while a disk is
// below its reserve. Only cache buckets with an open file are protected. A
// recent mtime is not treated as proof that an entry is in use: Go can leave
// many gigabytes looking recent while a host builds continuously.
func PruneCacheUnderPressure(ctx context.Context, dir string, limit, free int64, now time.Time, building BuildingFunc, dryRun bool) (CacheResult, error) {
	return pruneCache(ctx, dir, limit, free, now, building, dryRun, true)
}

func pruneCache(ctx context.Context, dir string, limit, free int64, now time.Time, building BuildingFunc, dryRun, pressure bool) (CacheResult, error) {
	var res CacheResult
	// Bytes by age in steps. A cache can have millions of entries, so they are not kept.
	ages := map[int]int64{}
	err := walkCache(ctx, dir, func(_ string, info fs.FileInfo, size int64) error {
		res.Total += size
		ages[ageSteps(info, now)] += size
		return nil
	})
	if err != nil {
		return res, err
	}
	over := res.Total - limit
	goal := max(over, free)
	if goal <= 0 {
		return res, nil
	}
	quiet, grace := false, CacheGrace
	open := map[string]bool(nil)
	if pressure {
		open = openIn(ctx, dir)
	}
	ask := func() {
		since, running := building()
		quiet, grace = !running, graceOf(since, now)
	}
	if building != nil {
		ask()
	}
	asked := time.Now()
	// Everything older than cutoff goes, and of that age as much as rest says.
	cutoff, found, rest := -1, int64(0), int64(0)
	for _, age := range slices.Backward(slices.Sorted(maps.Keys(ages))) {
		target := goal
		switch {
		case pressure:
			// In pressure mode the hard limit is enforced. Open buckets are
			// skipped during the removal pass below.
		case time.Duration(age)*ageStep >= grace:
		case !quiet:
			target = 0
		case age < int(QuietGrace/ageStep):
			target = over
		}
		if found >= target {
			break
		}
		cutoff, rest = age, min(ages[age], target-found)
		found += rest
	}
	res.Short = max(0, goal-found)
	if cutoff < 0 {
		return res, nil
	}
	var errs []error
	err = walkCache(ctx, dir, func(path string, info fs.FileInfo, size int64) error {
		if open[filepath.Base(filepath.Dir(path))] {
			return nil
		}
		age := ageSteps(info, now)
		if age < cutoff || age == cutoff && rest <= 0 {
			return nil
		}
		if quiet && !dryRun && time.Duration(age)*ageStep < CacheGrace && time.Since(asked) > buildingRecheck {
			ask()
			asked = time.Now()
		}
		if !pressure && !quiet && time.Duration(age)*ageStep < grace {
			res.Short += size
			return nil
		}
		if !dryRun {
			// An executable is a directory.
			if err := os.RemoveAll(path); err != nil {
				// What another user put there, such as root with sudo, stays for good and is not worth a report each time.
				if len(errs) < 3 && !errors.Is(err, fs.ErrPermission) {
					errs = append(errs, err)
				}
				return nil
			}
		}
		if age == cutoff {
			rest -= size
		}
		res.Files++
		res.Bytes += size
		return nil
	})
	return res, errors.Join(append(errs, err)...)
}

// graceOf returns how long ago an entry must have been used to be of no use to the builds that run, the oldest of them since then. One that such a build has read looks at most markInterval older than the build, because Go would have marked it otherwise. It is CacheGrace at most, also when since is zero, which says that nobody knows: a "go run" counts as a build for as long as its program runs, which can be days.
func graceOf(since, now time.Time) time.Duration {
	if since.IsZero() {
		return CacheGrace
	}
	return min(CacheGrace, max(0, now.Sub(since))+markInterval)
}

// CacheChangedSince reports whether entries were added to the build cache in dir, or removed from it, after t. It only looks at the 256 directories, so it can be asked often.
func CacheChangedSince(dir string, t time.Time) bool {
	for i := range 256 {
		if info, err := os.Lstat(filepath.Join(dir, fmt.Sprintf("%02x", i))); err == nil && info.ModTime().After(t) {
			return true
		}
	}
	return false
}

func ageSteps(info fs.FileInfo, now time.Time) int {
	return max(0, int(now.Sub(info.ModTime())/ageStep))
}

// walkCache calls fn for every entry: <dir>/<first byte of the hash>/<hash>-a or -d.
func walkCache(ctx context.Context, dir string, fn func(path string, info fs.FileInfo, size int64) error) error {
	for i := range 256 {
		if err := ctx.Err(); err != nil {
			return err
		}
		prefix := fmt.Sprintf("%02x", i)
		sub := filepath.Join(dir, prefix)
		// Not through a link, which could lead out of the cache.
		if info, err := os.Lstat(sub); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(sub)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, prefix) || !isCacheEntry(name) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				// Another process removed it.
				continue
			}
			path := filepath.Join(sub, name)
			size := onDisk(info.Size())
			switch {
			case info.IsDir():
				if size, _, err = usage(ctx, path, nil); err != nil {
					continue
				}
			case !info.Mode().IsRegular():
				continue
			}
			if err := fn(path, info, size); err != nil {
				return err
			}
		}
	}
	return nil
}

func isCacheEntry(name string) bool {
	hash, isAction := strings.CutSuffix(name, "-a")
	if !isAction {
		var isData bool
		if hash, isData = strings.CutSuffix(name, "-d"); !isData {
			return false
		}
	}
	if len(hash) != 64 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

// onDisk rounds a file size up to the blocks it takes. Most cache entries are far smaller than a block.
func onDisk(size int64) int64 {
	const block = 4096
	return (size + block - 1) / block * block
}
