//go:build !js && !ios && !android

package rollout

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// DirIn returns where the rollouts of home are kept unless `kaji rollout --dir` names another place.
func DirIn(home string) string { return filepath.Join(home, "rollouts") }

// ForHost returns the source of the CLI of version for hosts that are set up over SSH: the build that a rollout made on this computer, and else the official release. The daemon that sets up a host may run a development build, which nobody can download, and what is here already needs no download. It is nil when version is no release and was not built here.
func ForHost(home, version string) func(context.Context, sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	exe, _ := os.Executable()
	return forHost(home, version, exe)
}

// forHost is ForHost for a daemon whose program is exe.
func forHost(home, version, exe string) func(context.Context, sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
	release := backendrelease.ForHost(home, version)
	home, err := config.ResolveHomeDir(home)
	if err != nil {
		return release
	}
	dir := DirIn(home)
	if release == nil && len(buildsOf(dir, version)) == 0 && ownBuild(dir, exe) == "" {
		return nil
	}
	return func(ctx context.Context, p sshtunnel.Platform) (*sshtunnel.LocalBinary, error) {
		for _, b := range buildsOf(dir, version) {
			bin, ok := b.Binaries[p.String()]
			if !ok {
				continue
			}
			// The files of an old build may be gone or half removed by now.
			if sum, err := devrelease.Digest(bin.Path); err == nil && sum == bin.SHA256 {
				return &sshtunnel.LocalBinary{Path: bin.Path, Platform: p, Version: version, SHA256: sum, Size: bin.Size}, nil
			}
		}
		if own := ownBuild(dir, exe); own != "" {
			path := devrelease.PlatformFile(own, p.OS, p.Arch)
			if info, err := os.Stat(path); err == nil {
				sum, err := devrelease.Digest(path)
				if err != nil {
					return nil, err
				}
				return &sshtunnel.LocalBinary{Path: path, Platform: p, Version: version, SHA256: sum, Size: info.Size()}, nil
			}
		}
		if release == nil {
			return nil, &sshtunnel.BootstrapError{Code: sshtunnel.ErrNoBinaryForPlatform, Detail: p.String()}
		}
		return release(ctx, p)
	}
}

// ownBuild returns the directory of the build that exe comes from, or "". A build gets its build.json only once its tests passed, but somebody may have installed it on this computer before. The same bytes for this platform show that the files beside them belong to the program that runs.
func ownBuild(dir, exe string) string {
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	paths, _ := filepath.Glob(devrelease.PlatformFile(filepath.Join(dir, "builds", "*"), runtime.GOOS, runtime.GOARCH))
	for _, path := range paths {
		// The size spares reading every build.
		if built, err := os.Stat(path); err != nil || built.Size() != info.Size() {
			continue
		}
		want, err := devrelease.Digest(exe)
		if err != nil {
			return ""
		}
		if sum, err := devrelease.Digest(path); err == nil && sum == want {
			if own := filepath.Dir(filepath.Dir(path)); !devrelease.Building(own) {
				return own
			}
		}
	}
	return ""
}

// buildsOf returns the finished builds of version in dir, the newest first: a build that a later merge overtook before any node got it leaves its number to the next one. The publication comes last and has the platforms that no node had.
func buildsOf(dir, version string) []Build {
	type found struct {
		Build
		at time.Time
	}
	var all []found
	paths, _ := filepath.Glob(filepath.Join(dir, "builds", "*", "build.json"))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		var b Build
		if err == nil && jsonv2.Unmarshal(data, &b, rolloutJSONUnmarshalOpts) == nil && b.Version == version {
			all = append(all, found{b, info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b found) int { return b.at.Compare(a.at) })
	builds := make([]Build, 0, len(all)+1)
	for _, f := range all {
		builds = append(builds, f.Build)
	}
	if pub, err := LoadPublication(dir); err == nil && pub != nil && pub.Build.Version == version {
		builds = append(builds, pub.Build)
	}
	return builds
}

// WithCloud adds the platforms of new cloud nodes to platforms, in the order of protocol.RolloutPlatforms. The pool creates its first node when no host has its platform yet, and that node needs the build of the daemon that creates it.
func WithCloud(platforms []string) []string {
	return slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool {
		return !strings.HasPrefix(p, "linux/") && !slices.Contains(platforms, p)
	})
}
