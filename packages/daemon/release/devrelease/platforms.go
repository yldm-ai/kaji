//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"golang.org/x/sync/errgroup"
)

// PlatformBinary is the kaji CLI built for one platform.
type PlatformBinary struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// SignTool is the name of the NSGo command that signs a release.
const SignTool = "nsgo"

// PlatformBuild says what BuildPlatforms builds.
type PlatformBuild struct {
	// Release is the version of a release; empty means a development build.
	Release string
	// Platforms are pairs of "os/arch".
	Platforms []string
	// Procs is about how many processors to use, for as many platforms at the same time as the free memory allows.
	Procs int
	// Memory is what the build shares with other commands; nil means SharedBudget.
	Memory *Budget
	// SignTool also builds the command SignTool, from the same commit.
	SignTool bool
	// MacKey is the file with the key that signs the programs for Macs, usually MacKeyFile in the Kaji home. It is made when it is missing.
	MacKey string
	// HostState overrides live host pressure sampling when non-nil (for tests).
	HostState func(context.Context) resources.HostState
}

// MinBuildProcs is how many processors the build of a rollout uses however busy the host is. Whether it starts at all then is decided before.
const MinBuildProcs = 2

// PlatformFile is where BuildPlatforms puts the CLI of a platform in out.
func PlatformFile(out, goos, arch string) string {
	return filepath.Join(out, goos+"-"+arch, "kaji-cli")
}

// Building reports whether BuildPlatforms still works in out, or was cut off there, so that a file may be incomplete.
func Building(out string) bool {
	left, _ := filepath.Glob(filepath.Join(out, tempPrefix+"*"))
	return len(left) > 0
}

// tempPrefix starts the name of the directory that BuildPlatforms has in out while it works.
const tempPrefix = ".temp-"

// BuildPlatforms builds the kaji CLI of commit rev for each platform below out, from a snapshot of the commit. repo may be bare. A development build gets the version that localVersion counts; a release is built as backend-release.yml does it. It returns the version they share, or fails without a usable set when one platform does not build.
func BuildPlatforms(ctx context.Context, repo, rev, out string, o PlatformBuild) (version string, built map[string]PlatformBinary, err error) {
	if version = o.Release; version == "" {
		version = localVersion(ctx, repo, rev)
	}
	if version == "" {
		return "", nil, fmt.Errorf("cannot tell the version of commit %s", rev)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", nil, err
	}
	MarkNoIndex(out)
	src, err := os.MkdirTemp(out, ".source-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(src)
	MarkNoIndex(src)
	excludes, err := daemonArchiveExcludes(ctx, repo, rev)
	if err != nil {
		return "", nil, err
	}
	if err := extractGitArchive(ctx, repo, rev, src, excludes...); err != nil {
		return "", nil, err
	}
	if data, err := os.ReadFile(filepath.Join(src, "apps", "cli", "go.mod")); err != nil || !strings.HasPrefix(string(data), "module github.com/yldm-ai/kaji/apps/cli\n") {
		return "", nil, errors.New("expected a Kaji repository")
	}
	// Go sees the physical directory, also when out is behind a symlink.
	if src, err = filepath.EvalSymlinks(src); err != nil {
		return "", nil, err
	}
	// The go command and the linker write gigabytes of temporary files, and the temporary directory of the system can be in memory.
	temp, err := os.MkdirTemp(out, tempPrefix)
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(temp)
	MarkNoIndex(temp)
	if temp, err = filepath.Abs(temp); err != nil {
		return "", nil, err
	}
	env := append(os.Environ(), "GOWORK="+filepath.Join(src, "go.work"), "CGO_ENABLED=0", "TMPDIR="+temp, "GOTMPDIR="+temp)
	if err := DropModules(src, notBuilt); err != nil {
		return "", nil, err
	}
	ld := "-s -w -X github.com/yldm-ai/kaji/packages/daemon/server.Version=" + version + " -X github.com/yldm-ai/kaji/packages/daemon/server.Commit=" + rev
	memory := o.Memory
	if memory == nil {
		memory = SharedBudget
	}
	procs := o.Procs
	if procs <= 0 {
		procs = runtime.GOMAXPROCS(0)
	}
	asked := procs
	if o.HostState != nil {
		procs = resources.BuildParallelism(procs, o.HostState(ctx), resources.DefaultThresholds())
	} else {
		procs = EffectiveBuildProcs(ctx, procs, out)
	}
	procs = max(min(MinBuildProcs, asked), procs)
	lanes := memory.Lanes(ctx, min(max(1, procs/2), len(o.Platforms)), linkMemory)
	limit := fmt.Sprintf("-p=%d", max(1, procs/lanes))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(lanes)
	build := func(env []string, args ...string) error {
		_, giveBack, err := memory.Take(ctx, 1, linkMemory)
		if err != nil {
			return err
		}
		defer giveBack()
		_, err = runIn(ctx, src, env, "go", append([]string{"build", limit, "-buildvcs=false", "-trimpath"}, args...)...)
		return err
	}
	if o.Release != "" {
		ld += " -X github.com/yldm-ai/kaji/packages/daemon/server.Channel=release"
	} else {
		ld += " -X main.developmentRevision=" + rev
	}
	if o.SignTool {
		g.Go(func() error {
			if err := build(env, "-ldflags", "-s -w", "-o", Binary(out, SignTool), "github.com/nsgo-dev/nsgo/cmd/nsgo"); err != nil {
				return fmt.Errorf("build the signing tool: %w", err)
			}
			return nil
		})
	}
	built = make(map[string]PlatformBinary, len(o.Platforms))
	openSigner := sync.OnceValues(func() (macSigner, error) { return openMacSigner(o.MacKey) })
	var mu sync.Mutex
	for _, platform := range o.Platforms {
		g.Go(func() error {
			goos, arch, ok := strings.Cut(platform, "/")
			if !ok {
				return fmt.Errorf("%q is not a platform such as linux/amd64", platform)
			}
			path := PlatformFile(out, goos, arch)
			if err := build(append(env[:len(env):len(env)], "GOOS="+goos, "GOARCH="+arch), "-ldflags", ld, "-o", path, "./apps/cli"); err != nil {
				return fmt.Errorf("build for %s: %w", platform, err)
			}
			if goos == "darwin" {
				// Before the hash is taken, by which hosts and daemons recognize the build.
				signer, err := openSigner()
				if err != nil {
					return err
				}
				if err := signer.sign(path); err != nil {
					return err
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			sum, err := Digest(path)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			built[platform] = PlatformBinary{Path: path, SHA256: sum, Size: info.Size()}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return "", nil, err
	}
	return version, built, nil
}

// linkMemory is what linking the CLI takes at its peak (2.4 GB in December 2026), with some room.
const linkMemory = 5 << 29
