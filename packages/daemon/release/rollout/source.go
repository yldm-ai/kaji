//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/repository"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

// keepBuilds is how many builds stay on disk.
const keepBuilds = 3

// Build is the CLI of one commit for the platforms of the nodes, or for all once it is complete (see Source.complete).
type Build struct {
	Commit   string                               `json:"commit"`
	Version  string                               `json:"version"`
	Binaries map[string]devrelease.PlatformBinary `json:"binaries"`
	// Index is the signed list of the binaries, by which daemons update themselves. Only the build of a signed release has one.
	Index string `json:"index,omitempty"`
	// Rest is the CLI for the platforms that no node has, and SignTool the command that signs the index (see Source.buildRest). They wait here for Source.complete, which has no need of them any more once it is done.
	Rest     map[string]devrelease.PlatformBinary `json:"rest,omitempty"`
	SignTool devrelease.PlatformBinary            `json:"signTool,omitzero"`
}

// name identifies the build for a platform on a node.
func (b Build) name(platform string) string {
	return b.Version + "-" + b.Binaries[platform].SHA256[:12]
}

// missing returns the platforms of a release that b has no binary for.
func (b Build) missing() []string {
	return slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool { _, ok := b.Binaries[p]; return ok })
}

// Source is a branch of a git remote, and the directory where its commits are fetched and built. It never touches a checkout.
type Source struct {
	URL, Branch, Dir string
	// Release makes the builds releases, with the next version number. Without it they are development builds.
	Release bool
	// Key signs the releases, so that daemons update themselves to them. It may be nil.
	Key *backendrelease.SigningKey
	// MacKey is the file with the key that signs the programs for Macs (see devrelease.MacKeyFile); empty means one in Dir.
	MacKey string
	// Platforms returns which of protocol.RolloutPlatforms to build; nil means all. The platform of this computer is always built, to try it out.
	Platforms func(ctx context.Context) []string
	// Log tells how long the stages of a build took, and about a check that only passed when it was repeated. It may be nil, and is called from several goroutines.
	Log func(format string, args ...any)
	// MinFree is how many bytes the disk of Dir has to have free before something is built or checked. Below it the build waits. 0 never waits.
	MinFree int64
	// free returns the free bytes of the disk of a directory; nil asks the system.
	free func(dir string) (int64, error)
	// hostState overrides live host load/memory sampling when non-nil (for tests).
	hostState func(context.Context) resources.HostState
	// memory is what the commands of a build and of its check share; nil means devrelease.SharedBudget.
	memory *devrelease.Budget
	// BuildSlots caps concurrent heavy builds across processes on this machine (for example server rollout and iOS store builds). Nil runs without cross-process coordination.
	BuildSlots *devrelease.BuildSlotPool
}

// dirBuildLocks serializes the builds of Source.Build and Source.complete within the same rollout directory even when Source is copied by value.
var dirBuildLocks sync.Map // clean dir -> chan struct{} (cap 1)

func (s Source) lockBuild(ctx context.Context) (func(), error) {
	if s.Dir == "" {
		return func() {}, nil
	}
	key := filepath.Clean(s.Dir)
	chAny, _ := dirBuildLocks.LoadOrStore(key, make(chan struct{}, 1))
	ch := chAny.(chan struct{})
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s Source) readHostState(ctx context.Context) resources.HostState {
	if s.hostState != nil {
		return s.hostState(ctx)
	}
	if testing.Testing() {
		return resources.HostState{Cores: max(1, runtime.NumCPU())}
	}
	return resources.ReadHostState(ctx, "")
}

// effectiveProcs is how many of maxProcs the work of a rollout uses beside what else keeps the host busy: devrelease.MinBuildProcs at least, so that a build which was let through on a busy host gets done.
func (s Source) effectiveProcs(ctx context.Context, maxProcs int) int {
	if maxProcs <= 1 {
		return 1
	}
	if s.hostState == nil && testing.Testing() {
		return maxProcs
	}
	return max(min(devrelease.MinBuildProcs, maxProcs), resources.BuildParallelism(maxProcs, s.readHostState(ctx), resources.DefaultThresholds()))
}

func (s Source) pressureActive(ctx context.Context) (resources.PressureAssessment, bool) {
	if s.hostState == nil && testing.Testing() {
		return resources.PressureAssessment{}, false
	}
	p := resources.AssessPressure(s.readHostState(ctx), resources.DefaultThresholds())
	return p, p.Active()
}

// waitForPressureSettle pauses up to maxWait while host CPU/memory pressure is active before retrying a failed test. A newer commit does not end it: the check is nearly over, and without its result nothing would go out while commits keep coming.
func (s Source) waitForPressureSettle(ctx context.Context, commit string, maxWait time.Duration) error {
	p, active := s.pressureActive(ctx)
	if !active || maxWait <= 0 {
		return ctx.Err()
	}
	s.log("%s waits before retrying failed checks: %s", short(commit), p.Reason)
	deadline := time.Now().Add(maxWait)
	poll := min(spacePoll, checkRetryBackoff)
	if poll <= 0 {
		poll = 50 * time.Millisecond
	}
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return ctx.Err()
		}
		wait := min(poll, rem)
		select {
		case <-ctx.Done():
			return noRoomError{reason: p.Reason, cause: ctx.Err()}
		case <-time.After(wait):
		}
		_, active = s.pressureActive(ctx)
		if !active {
			s.log("host pressure settled for %s; retrying failed checks", short(commit))
			return nil
		}
	}
}

// CanPrepare reports whether the host has headroom to speculatively build the next merge while rolling out the current one.
func (s Source) CanPrepare(ctx context.Context) bool {
	if s.diskFull(s.space) != nil || s.hostBusy(ctx) != nil {
		return false
	}
	if s.hostState == nil && testing.Testing() {
		return true
	}
	return !resources.AssessPressure(s.readHostState(ctx), resources.DefaultThresholds()).Active()
}

func (s Source) macKey() string {
	if s.MacKey != "" {
		return s.MacKey
	}
	return filepath.Join(s.Dir, devrelease.MacKeyFile)
}

// OriginOf returns the URL of the remote "origin" when repo is a checkout, and repo itself otherwise.
func OriginOf(ctx context.Context, repo string) (string, error) {
	if strings.HasPrefix(repo, "-") {
		return "", fmt.Errorf("invalid repository %q", repo)
	}
	if info, err := os.Stat(repo); err != nil || !info.IsDir() {
		return repo, nil
	}
	url, err := git(ctx, repo, "remote", "get-url", "origin")
	if err != nil {
		return "", fmt.Errorf("find the remote of %s: %w", repo, err)
	}
	return url, nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	// A stalled transfer or a question nobody can answer must not stop the watch.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=30")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// Head returns the newest commit of the branch without fetching it.
func (s Source) Head(ctx context.Context) (string, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	out, err := git(ctx, s.Dir, "ls-remote", "--exit-code", s.URL, "refs/heads/"+s.Branch)
	if err != nil {
		return "", err
	}
	commit, _, _ := strings.Cut(out, "\t")
	if len(commit) != 40 {
		return "", fmt.Errorf("the remote has no branch %s", s.Branch)
	}
	return commit, nil
}

// Repository returns the GitHub repository of the source as owner/name, or "" for one elsewhere.
func (s Source) Repository() string {
	r, err := repository.Parse(s.URL)
	if err != nil || r.Host != gitHubHost {
		return ""
	}
	return r.Owner + "/" + r.Name
}

func (s Source) repo() string { return filepath.Join(s.Dir, "source.git") }

// Fetch gets the branch and the release tags, which number the builds.
func (s Source) Fetch(ctx context.Context) error {
	if _, err := git(ctx, s.Dir, "init", "--quiet", "--bare", s.repo()); err != nil {
		return err
	}
	_, err := git(ctx, s.repo(), "fetch", "--quiet", "--force", "--no-tags", s.URL, "+refs/heads/"+s.Branch+":refs/heads/"+s.Branch, "+refs/tags/v*:refs/tags/v*")
	return err
}

func (s Source) buildDir(name string) string { return filepath.Join(s.Dir, "builds", name) }

// buildName names the directory of a build. The build of a release has other bytes than the development build of the same commit.
func (s Source) buildName(commit string) string {
	if s.Release {
		return commit + "-release"
	}
	return commit
}

// Load returns the finished build of commit, if it is still on disk.
func (s Source) Load(commit string) (Build, error) {
	var b Build
	data, err := os.ReadFile(filepath.Join(s.buildDir(s.buildName(commit)), "build.json"))
	if err != nil {
		return b, err
	}
	return b, jsonv2.Unmarshal(data, &b, rolloutJSONUnmarshalOpts)
}

// usable reports whether a finished build can still be rolled out. Another commit may have been released under its version since.
func (s Source) usable(ctx context.Context, b Build) bool {
	if !s.Release {
		return true
	}
	tagged, err := git(ctx, s.repo(), "for-each-ref", "--format=%(objectname) %(*objectname)", "refs/tags/v"+b.Version)
	return err == nil && (tagged == "" || strings.Contains(tagged, b.Commit))
}

// newerRelease reports whether version is that of a release and above newest, which is empty when there is none.
func newerRelease(version, newest string) bool {
	return backendrelease.Version("v"+version) != "" && (newest == "" || backendrelease.Newer(version, newest))
}

// releaseVersion returns the version to release commit as, by the rules of the release workflow. That one counts from the tags at GitHub, so a number that was given out here and has no tag there is used up as well.
func (s Source) releaseVersion(ctx context.Context, commit string) (string, error) {
	out, err := script(ctx, s.repo(), commit, "next-version.sh", nil, commit)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", errors.New("a release has this commit already")
	}
	if backendrelease.Version("v"+out) == "" {
		return "", fmt.Errorf("%q is not the version of a release", out)
	}
	st, err := LoadState(s.Dir)
	if err != nil {
		return "", err
	}
	if st.Newest == "" || newerRelease(out, st.Newest) {
		return out, nil
	}
	dot := strings.LastIndexByte(st.Newest, '.')
	number, err := strconv.Atoi(st.Newest[dot+1:])
	if err != nil {
		return "", err
	}
	return st.Newest[:dot+1] + strconv.Itoa(number+1), nil
}

// script runs a script of the release workflow as it is in commit, in the bare repository repo, and returns its standard output.
func script(ctx context.Context, repo, commit, name string, env []string, args ...string) (string, error) {
	text, err := git(ctx, repo, "show", commit+":.github/scripts/"+name)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "bash", append([]string{"-c", text, name}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()+string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// Build builds a fetched commit for the platforms of the nodes and starts the build for this computer in an empty home, so that nothing reaches a node that does not compile or does not start. The commit of a release also has to pass Check, because its build goes to every user.
func (s Source) Build(ctx context.Context, commit string) (Build, error) {
	if b, err := s.Load(commit); err == nil && s.usable(ctx, b) {
		return b, nil
	}
	unlock, err := s.lockBuild(ctx)
	if err != nil {
		return Build{}, err
	}
	defer unlock()
	if b, err := s.Load(commit); err == nil && s.usable(ctx, b) {
		return b, nil
	}
	if err := s.waitToBuild(ctx, commit); err != nil {
		return Build{}, err
	}
	devrelease.MarkNoIndex(s.Dir)
	unmark, _ := devrelease.MarkRolloutBuild(s.Dir, devrelease.ActiveRollout{Commit: commit, Stage: "build"})
	defer unmark()
	dir := s.buildDir(s.buildName(commit))
	if err := os.RemoveAll(dir); err != nil {
		return Build{}, err
	}
	b, err := s.build(ctx, commit, dir)
	if err == nil {
		err = devrelease.WriteJSON(filepath.Join(dir, "build.json"), b)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return Build{}, err
	}
	s.prune(s.buildName(commit))
	return b, nil
}

func (s Source) build(ctx context.Context, commit, dir string) (Build, error) {
	if s.BuildSlots != nil {
		slot, err := s.BuildSlots.Acquire(ctx, "server-rollout "+short(commit), func(holders string) {
			s.log("%s waits for a build slot (held by %s)", short(commit), holders)
		})
		if err != nil {
			return Build{}, err
		}
		defer slot.Release()
	}
	release := ""
	if s.Release {
		var err error
		if release, err = s.releaseVersion(ctx, commit); err != nil {
			return Build{}, err
		}
	}
	var b Build
	err := s.onceMore(ctx, commit, func(s Source) (err error) {
		b, err = s.buildAndCheck(ctx, commit, dir, release)
		return err
	})
	return b, err
}

// lostEntry matches what the go command says when an entry of its cache went away while it was in use, such as in a cleanup.
var lostEntry = regexp.MustCompile(`[/\\][0-9a-f]{64}-[ad]: (no such file or directory|The system cannot find)`)

// notInStd matches what the go command says of a package of the standard library that it does not find, with the directory where it should be.
var notInStd = regexp.MustCompile(`(?m)package \S+ is not in std \((.+)\)\r?$`)

// lostCache reports whether text, what a go command said, comes from a cache that was cleaned while it was in use. The go command also keeps an index of each package of the standard library there, and calls a package "not in std" when it cannot write that index. Such a package is still on disk, unlike one that a commit imports by a wrong name.
func lostCache(text string) bool {
	if lostEntry.MatchString(text) {
		return true
	}
	for _, m := range notInStd.FindAllStringSubmatch(text, -1) {
		if files, _ := filepath.Glob(filepath.Join(m[1], "*.go")); len(files) > 0 {
			return true
		}
	}
	return false
}

// onceMore runs work, and again when it failed for something that says nothing about the commit, because nobody would try it again before the next merge. That is a command that the system killed, most likely because memory ran out, after which only one command runs at a time, and an entry that the cache of Go lost during the build.
func (s Source) onceMore(ctx context.Context, commit string, work func(Source) error) error {
	err := work(s)
	switch {
	case err == nil || ctx.Err() != nil:
		return err
	case strings.Contains(err.Error(), killed):
		s.log("the system killed a command of %s, most likely for its memory; it starts once more with one command at a time: %v", short(commit), err)
		s.memory = devrelease.SingleLane()
	case lostCache(err.Error()):
		s.log("the Go cache lost an entry that %s needed; it starts once more: %v", short(commit), err)
	default:
		return err
	}
	return work(s)
}

// complete returns b with the platforms no node has and, with a key, the signed index: what a release needs for everybody else. Build built most of that already, beside the checks; signing comes only here, after they passed. b itself and its files stay as they are, because the nodes may still be getting them.
func (s Source) complete(ctx context.Context, b Build) (Build, error) {
	if len(b.missing()) == 0 && (s.Key == nil || b.Index != "") {
		return b, nil
	}
	dir := s.buildDir(s.buildName(b.Commit))
	full := b
	if !s.hasRest(b) {
		var err error
		if full.Rest, full.SignTool, err = s.buildRestLater(ctx, b, dir); err != nil {
			return b, err
		}
	}
	full.Binaries = maps.Clone(b.Binaries)
	for _, platform := range b.missing() {
		full.Binaries[platform] = full.Rest[platform]
	}
	if s.Key != nil {
		info, err := devrelease.ProbeBinary(ctx, full.Binaries[hostPlatform].Path)
		if err != nil {
			return b, err
		}
		// A try that was cut off may have left files here, which sign does not replace.
		signed := filepath.Join(dir, "signed")
		if err := errors.Join(os.RemoveAll(signed), os.MkdirAll(signed, 0o700)); err != nil {
			return b, err
		}
		full.Index = filepath.Join(signed, backendrelease.Index)
		if err := full.sign(ctx, full.SignTool.Path, *s.Key, info.ProtocolVersion); err != nil {
			return b, err
		}
	}
	full.Rest, full.SignTool = nil, devrelease.PlatformBinary{}
	return full, nil
}

// buildRest builds what the release of b needs beyond b, the platforms that no node has and, with a key, the signing tool. It has a folder of its own in dir, that of the build, and few processors, because it works beside tests.
func (s Source) buildRest(ctx context.Context, b Build, dir string) (rest map[string]devrelease.PlatformBinary, tool devrelease.PlatformBinary, err error) {
	dir = filepath.Join(dir, "release")
	if err := os.RemoveAll(dir); err != nil {
		return nil, tool, err
	}
	_, rest, err = devrelease.BuildPlatforms(ctx, s.repo(), b.Commit, dir, devrelease.PlatformBuild{
		Release:   b.Version,
		Platforms: b.missing(),
		Procs:     s.effectiveProcs(ctx, max(1, runtime.GOMAXPROCS(0)/4)),
		Memory:    s.memory,
		SignTool:  s.Key != nil,
		MacKey:    s.macKey(),
		HostState: s.hostState,
	})
	if err != nil {
		return nil, tool, fmt.Errorf("build the rest of the release: %w", err)
	}
	if s.Key != nil {
		tool.Path = devrelease.Binary(dir, devrelease.SignTool)
		if tool.SHA256, err = devrelease.Digest(tool.Path); err != nil {
			return nil, tool, err
		}
	}
	return rest, tool, nil
}

// hasRest reports whether what buildRest built for b is still there as it was built. The computer may have lost power before all of it was on the disk.
func (s Source) hasRest(b Build) bool {
	intact := func(bin devrelease.PlatformBinary) bool {
		sum, err := devrelease.Digest(bin.Path)
		return err == nil && sum == bin.SHA256
	}
	return (s.Key == nil || intact(b.SignTool)) && !slices.ContainsFunc(b.missing(), func(platform string) bool { return !intact(b.Rest[platform]) })
}

// buildRestLater is buildRest for a build that has none, such as that of a release without a key or one made while the disk was short of space. It is a build of its own, and waits for its turn.
func (s Source) buildRestLater(ctx context.Context, b Build, dir string) (rest map[string]devrelease.PlatformBinary, tool devrelease.PlatformBinary, err error) {
	unlock, err := s.lockBuild(ctx)
	if err != nil {
		return nil, tool, err
	}
	defer unlock()
	if err := s.waitForSpace(ctx, b.Commit); err != nil {
		return nil, tool, err
	}
	if s.BuildSlots != nil {
		slot, err := s.BuildSlots.Acquire(ctx, "server-release "+short(b.Commit), func(holders string) {
			s.log("%s waits for a build slot to complete its release (held by %s)", short(b.Commit), holders)
		})
		if err != nil {
			return nil, tool, err
		}
		defer slot.Release()
	}
	unmark, _ := devrelease.MarkRolloutBuild(s.Dir, devrelease.ActiveRollout{Commit: b.Commit, Version: b.Version, Stage: "release"})
	defer unmark()
	return s.buildRest(ctx, b, dir)
}

// spacePoll is how often a build or a check that waits for free space looks again.
var spacePoll = 30 * time.Second

// checkSpaceWait is how long a build or a check that began waits for free space. It holds the rollout up, and what a check wrote is not free before it ends.
var checkSpaceWait = 10 * time.Minute

// errOutdated ends the wait of a check when a newer commit was merged.
var errOutdated = errors.New("a newer commit was merged")

// noRoomError says that the host cannot start or continue a build right now (low disk or severe CPU/memory pressure). cause is set when a wait for it ended.
type noRoomError struct {
	min int64
	// kind stays the same while the numbers in reason change. It is empty when the reason has none.
	kind   string
	reason string
	cause  error
}

func (e noRoomError) Error() string {
	if e.reason != "" {
		return e.reason
	}
	return fmt.Sprintf("the disk has less than %.1f GB free, which a build needs", float64(e.min)/1e9)
}

func (e noRoomError) Unwrap() error { return e.cause }

// noRoom reports whether err only says that the host was temporarily unable to build (disk or pressure), which is no verdict about the commit.
func noRoom(err error) bool { return errors.As(err, new(noRoomError)) }

// defaultCheckFailureRetries is how many runner-level backoff retries a compiled test failure, or one of the rest of a release, gets even when host load did not read as elevated.
const defaultCheckFailureRetries = 3

// retryableBuildError marks a build or check failure that the rollout runner should retry with backoff instead of abandoning the commit until the next merge.
type retryableBuildError struct {
	reason        string
	cause         error
	loadSensitive bool
	maxRetries    int
}

func (e retryableBuildError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.reason
}

func (e retryableBuildError) Unwrap() error { return e.cause }

// allows reports whether another try follows after tries that failed.
func (e retryableBuildError) allows(tries int) bool {
	return e.maxRetries == 0 || tries <= e.maxRetries
}

func (e retryableBuildError) summary() string {
	if e.reason != "" {
		return e.reason
	}
	if e.cause != nil {
		return firstLine(e.cause.Error())
	}
	return "transient check failure"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if len(s) > 220 {
		s = s[:220] + "..."
	}
	return s
}

// isLoadSensitiveFailure reports whether err matches load starvation, test/RPC timeouts, OOM kills, or lost Go cache entries.
func isLoadSensitiveFailure(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, killed) ||
		strings.Contains(text, "test timed out") ||
		strings.Contains(text, "timed out waiting for") ||
		strings.Contains(text, "context deadline exceeded") ||
		lostCache(err.Error())
}

// asRetryableBuild unwraps a retryableBuildError or classifies load-sensitive failures (timeouts, OOM kills, lost cache) as retryable with backoff.
func asRetryableBuild(err error) (retryableBuildError, bool) {
	if err == nil {
		return retryableBuildError{}, false
	}
	var rerr retryableBuildError
	if errors.As(err, &rerr) {
		return rerr, true
	}
	if isLoadSensitiveFailure(err) {
		return retryableBuildError{
			reason:        "load-sensitive build/check failure: " + firstLine(err.Error()),
			cause:         err,
			loadSensitive: true,
		}, true
	}
	return retryableBuildError{}, false
}

// waitKind names what a build waits for. A wait is logged again when that changes, and not whenever the load does.
func waitKind(err error) string {
	if e := (noRoomError{}); errors.As(err, &e) && e.kind != "" {
		return e.kind
	}
	return err.Error()
}

// diskFull returns an error while the disk has too little free space.
func (s Source) diskFull(space func() (int64, bool)) error {
	left, ok := space()
	if ok {
		return nil
	}
	return noRoomError{min: s.MinFree, kind: protocol.PressureDisk, reason: fmt.Sprintf("the disk has %.1f GB free, and a build starts from %.1f GB on", float64(left)/1e9, float64(s.MinFree)/1e9)}
}

// hostBusy returns an error while the CPU or memory pressure of the host is severe. Simulators and Xcode count only by the load they cause: a build uses none of them, and runs beside them.
func (s Source) hostBusy(ctx context.Context) error {
	if s.hostState != nil || !testing.Testing() {
		if p := resources.AssessPressure(s.readHostState(ctx), resources.DefaultThresholds()); p.Severe() {
			return noRoomError{kind: p.Kind, reason: p.Reason}
		}
	}
	return nil
}

// busyWait is how long builds give way to other work on a busy host. Some hosts are never idle: without an end, nothing would be released from them.
const busyWait = 10 * time.Minute

// busyNote is kept in the file busy.json while a build waits for a busy host.
type busyNote struct {
	Since time.Time `json:"since"`
}

func (s Source) busyPath() string { return filepath.Join(s.Dir, "busy.json") }

// waitedForHost returns how long builds have waited for a busy host since the last one started. All commits share that time, because each merge would begin a new wait otherwise, and it outlasts a restart of the watch.
func (s Source) waitedForHost() time.Duration {
	var note busyNote
	if data, err := os.ReadFile(s.busyPath()); err == nil && jsonv2.Unmarshal(data, &note, rolloutJSONUnmarshalOpts) == nil && !note.Since.IsZero() {
		if waited := time.Since(note.Since); waited >= 0 {
			return waited
		}
	}
	if err := devrelease.WriteJSON(s.busyPath(), busyNote{Since: time.Now().UTC()}); err != nil {
		// A wait that cannot be measured would not end.
		s.log("note since when builds wait: %v", err)
		return busyWait
	}
	return 0
}

// giveWay returns an error while a build gives way to other work on a busy host. After busyWait it returns none, and says why the build starts all the same.
func (s Source) giveWay(ctx context.Context) (allTheSame string, err error) {
	busy := s.hostBusy(ctx)
	if busy == nil {
		_ = os.Remove(s.busyPath())
		return "", nil
	}
	if waited := s.waitedForHost(); waited >= busyWait {
		return fmt.Sprintf("builds waited %s for it, and %v", waited.Round(time.Second), busy), nil
	}
	return "", busy
}

// Room returns an error while the host cannot start a build of commit (low disk space or severe host pressure). A build that exists already needs none.
func (s Source) Room(ctx context.Context, commit string) error {
	if s.diskFull(s.space) == nil && s.hostBusy(ctx) == nil {
		_ = os.Remove(s.busyPath())
		return nil
	}
	if b, err := s.Load(commit); err == nil && s.usable(ctx, b) {
		return nil
	}
	if err := s.diskFull(s.space); err != nil {
		return err
	}
	_, err := s.giveWay(ctx)
	return err
}

// space returns the free bytes of the disk, and whether they are enough for a build and its check, which use a few gigabytes for a while. A disk that cannot be asked holds nothing up.
func (s Source) space() (left int64, ok bool) {
	free := s.free
	if free == nil {
		free = func(dir string) (int64, error) {
			free, _, err := resources.DiskUsage(dir)
			return int64(free), err
		}
	}
	left, err := free(s.Dir)
	return left, err != nil || left >= s.MinFree
}

// waitForSpace waits until the disk has room. That it is full says nothing about the commit.
func (s Source) waitForSpace(ctx context.Context, commit string) error {
	return s.waitUntil(ctx, commit, func() error { return s.diskFull(s.space) }, func() bool { return false })
}

// waitToBuild is waitForSpace for a new build, which gives way to other work on a busy host as well. What has begun does not: it would hold everything up for longer, and find the host busy with its own tests. The runner found room just before, so that a wait here is for a disk that filled up since. It ends like that of a check.
func (s Source) waitToBuild(ctx context.Context, commit string) error {
	ctx, cancel := context.WithTimeout(ctx, checkSpaceWait)
	defer cancel()
	var allTheSame string
	err := s.waitUntil(ctx, commit, func() (err error) {
		if err := s.diskFull(s.space); err != nil {
			return err
		}
		allTheSame, err = s.giveWay(ctx)
		return err
	}, func() bool { return false })
	if err != nil {
		return err
	}
	if allTheSame != "" {
		s.log("%s is built although the host is busy: %s", short(commit), allTheSame)
	}
	_ = os.Remove(s.busyPath()) // the next build gives way again
	return nil
}

// checkSpace is space for a check that runs already in dir. Its files and those of the build beside it count as free, because they go when it ends: without them, it would give way to a build that starts at once and gets no further.
func (s Source) checkSpace(commit, dir string) (left int64, ok bool) {
	if left, ok = s.space(); ok {
		return left, true
	}
	var own int64
	for _, root := range []string{dir, s.buildDir(s.buildName(commit))} {
		_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil // it went away meanwhile
			}
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				own += info.Size()
			}
			return nil
		})
	}
	return left, left+own >= s.MinFree
}

// waitToCheck is waitForSpace for a check that runs already in dir. As that holds the rollout up, it ends after checkSpaceWait and when something newer was merged. The runner then waits as it does before a build.
func (s Source) waitToCheck(ctx context.Context, commit, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, checkSpaceWait)
	defer cancel()
	return s.waitUntil(ctx, commit, func() error { return s.diskFull(func() (int64, bool) { return s.checkSpace(commit, dir) }) }, func() bool {
		head, err := s.Head(ctx)
		return err == nil && head != commit
	})
}

// waitUntil waits until blocked returns no error, ctx ends or the commit is outdated.
func (s Source) waitUntil(ctx context.Context, commit string, blocked func() error, outdated func() bool) error {
	var last string
	for {
		err := blocked()
		if err == nil {
			switch last {
			case "":
			case protocol.PressureDisk:
				s.log("the disk has room for %s again", short(commit))
			default:
				s.log("%s waits no longer", short(commit))
			}
			return ctx.Err()
		}
		if kind := waitKind(err); kind != last {
			s.log("%s waits: %v", short(commit), err)
			last = kind
		}
		ended := func(cause error) error {
			why := noRoomError{min: s.MinFree}
			errors.As(err, &why)
			if why.kind == protocol.PressureDisk {
				// How much was free at the last look says less than how much it takes.
				why.reason = ""
			}
			why.cause = cause
			return why
		}
		select {
		case <-ctx.Done():
			return ended(ctx.Err())
		case <-time.After(spacePoll):
		}
		if outdated() {
			return ended(errOutdated)
		}
	}
}

// buildAndCheck builds for the nodes and, for a release, checks the commit at the same time. A release that will be signed also gets its rest then, so that publishing it needs no build. The first of them that fails ends the others.
func (s Source) buildAndCheck(ctx context.Context, commit, dir, release string) (b Build, err error) {
	started := time.Now()
	g, ctx := errgroup.WithContext(ctx)
	procs := runtime.GOMAXPROCS(0)
	buildDone := make(chan struct{})
	if release != "" {
		g.Go(func() error {
			if err := s.check(ctx, commit, buildDone); err != nil {
				return fmt.Errorf("check the commit: %w", err)
			}
			s.log("%s passed the checks in %s", short(commit), time.Since(started).Round(time.Second))
			return nil
		})
	}
	g.Go(func() error {
		defer close(buildDone)
		platforms := protocol.RolloutPlatforms
		if s.Platforms != nil {
			platforms = s.Platforms(ctx)
		}
		if slices.Contains(protocol.RolloutPlatforms, hostPlatform) && !slices.Contains(platforms, hostPlatform) {
			platforms = append(slices.Clone(platforms), hostPlatform)
		}
		version, binaries, err := devrelease.BuildPlatforms(ctx, s.repo(), commit, dir, devrelease.PlatformBuild{
			Release:   release,
			Platforms: platforms,
			Procs:     s.effectiveProcs(ctx, procs),
			Memory:    s.memory,
			MacKey:    s.macKey(),
			HostState: s.hostState,
		})
		if err != nil {
			return err
		}
		b = Build{Commit: commit, Version: version, Binaries: binaries}
		if bin, ok := binaries[hostPlatform]; ok {
			info, err := devrelease.ProbeBinary(ctx, bin.Path)
			if err == nil && info.Version != version {
				err = fmt.Errorf("it is version %s, not %s", info.Version, version)
			}
			if err != nil {
				return fmt.Errorf("try out the build: %w", err)
			}
		}
		s.log("%s was built for %s in %s", version, strings.Join(platforms, ", "), time.Since(started).Round(time.Second))
		if release != "" && s.Key != nil {
			// Not with the platforms above: the tests are linked only once those are built.
			g.Go(func() (err error) {
				if err := s.diskFull(s.space); err != nil {
					// The tests need the space that is left, so complete builds it when there is room.
					s.log("the rest of %s is built after the checks: %v", version, err)
					return nil
				}
				began := time.Now()
				if b.Rest, b.SignTool, err = s.buildRest(ctx, b, dir); err != nil {
					if isLoadSensitiveFailure(err) {
						return err // tried again without a limit, see asRetryableBuild
					}
					// It may be the network: the signing tool has modules that nothing before it needed.
					return retryableBuildError{reason: "the rest of the release did not build: " + firstLine(err.Error()), cause: err, maxRetries: defaultCheckFailureRetries}
				}
				s.log("the rest of %s was built in %s", version, time.Since(began).Round(time.Second))
				return nil
			})
		}
		return nil
	})
	err = g.Wait()
	return b, err
}

// sign writes the index of the build. The index names the binaries as the files of the release and expects them beside it, so it links them there.
func (b Build) sign(ctx context.Context, tool string, key backendrelease.SigningKey, protocolVersion int) error {
	paths := map[string]string{}
	for platform, bin := range b.Binaries {
		path := filepath.Join(filepath.Dir(b.Index), fileName(platform))
		if err := os.Link(bin.Path, path); err != nil {
			return err
		}
		bin.Path = path
		b.Binaries[platform], paths[platform] = bin, path
	}
	return backendrelease.Sign(ctx, tool, key, b.Version, protocolVersion, paths, b.Index)
}

// prune removes all but the newest builds and those that are still to be published. What is on the nodes does not depend on them.
func (s Source) prune(keep string) {
	// Without an answer nothing goes: an upload would lose its files.
	pub, err := LoadPublication(s.Dir)
	if err != nil {
		s.log("old builds stay: %v", err)
		return
	}
	var uploads []string
	if pub != nil && pub.Released == nil {
		uploads = append(uploads, s.buildName(pub.Build.Commit))
	}
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "builds"))
	type old struct {
		dir string
		at  time.Time
	}
	var olds []old
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && e.Name() != keep && !slices.Contains(uploads, e.Name()) {
			olds = append(olds, old{s.buildDir(e.Name()), info.ModTime()})
		}
	}
	slices.SortFunc(olds, func(a, b old) int { return b.at.Compare(a.at) })
	for i, o := range olds {
		if i >= keepBuilds-1 {
			_ = os.RemoveAll(o.dir)
		}
	}
}

// copyFile copies the program src to dst by way of a temporary file in tmpDir on the same disk.
func copyFile(dst, src, tmpDir string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(tmpDir, ".receiving-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if err = errors.Join(err, tmp.Chmod(0o700), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
