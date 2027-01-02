//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneClientIOS identifies the iOS companion phone client in rollout events.
const PhoneClientIOS = "ios"

// Phases of a PhoneRollout.
const (
	PhonePhaseAccepting = "accepting" // running recorded acceptance check, iOS simulator acceptance, and client test check
	PhonePhaseBuilding  = "building"  // building signed iOS App Store / TestFlight package
	PhonePhaseUploading = "uploading" // uploading IPA to App Store Connect / TestFlight
	PhonePhaseVerifying = "verifying" // polling App Store Connect until build reaches VALID and IN_BETA_TESTING
	PhonePhaseDryRun    = "dry_run"   // all acceptance gates passed; build and upload skipped because dry run was requested
	PhonePhaseSkipped   = "skipped"   // commit contains no new phone UI changes since the last build
	PhonePhaseDone      = "done"      // build uploaded and verified on TestFlight
	PhonePhaseFailed    = "failed"    // gate refused, simulator failed, build failed, or TestFlight processing failed
)

// Default intervals and timeouts for the automatic iOS phone rollout pipeline.
const (
	DefaultPhonePoll              = 30 * time.Second
	DefaultPhoneQuiet             = 2 * time.Minute
	DefaultPhoneLimit             = 10 * time.Minute
	DefaultPhoneSimulatorTimeout  = 15 * time.Minute
	DefaultPhoneTestFlightTimeout = 45 * time.Minute
	// A store build that waits for an answer nobody gives, such as one of the keychain, would hold the build slot and with it every rollout of the server.
	phoneBuildTimeout            = 90 * time.Minute
	phoneUploadTimeout           = 2 * time.Hour
	phoneScriptTimeout           = 10 * time.Minute
	DefaultPhoneTestFlightPoll   = 30 * time.Second
	DefaultPhoneSimulatorPattern = "^(TestUnpairedPhone|TestDemoPhone)$"
	minScreenshotBytes           = 1000
	// phoneWorkPrefix starts the name of the directory with the clone of a rollout.
	phoneWorkPrefix = ".phone-work-"
)

// PhoneState is persisted in phone-state.json so restarts continue where the last watch stopped.
type PhoneState struct {
	Head               string        `json:"head,omitempty"`
	Pending            *Pending      `json:"pending,omitempty"`
	LastUploadedHash   string        `json:"lastUploadedHash,omitempty"`
	LastUploadedCommit string        `json:"lastUploadedCommit,omitempty"`
	LastBuildNumber    int           `json:"lastBuildNumber,omitempty"`
	LastVersion        string        `json:"lastVersion,omitempty"`
	Rollout            *PhoneRollout `json:"rollout,omitempty"`
}

// PhoneRollout records one automatic phone client build/acceptance/TestFlight run.
type PhoneRollout struct {
	Commit            string                        `json:"commit"`
	UIHash            string                        `json:"uiHash,omitempty"`
	Version           string                        `json:"version,omitempty"`
	BuildNumber       int                           `json:"buildNumber,omitempty"`
	DesktopVersion    string                        `json:"desktopVersion,omitempty"`
	Phase             string                        `json:"phase"`
	DryRun            bool                          `json:"dryRun,omitempty"`
	Error             string                        `json:"error,omitempty"`
	StartedAt         time.Time                     `json:"startedAt"`
	FinishedAt        *time.Time                    `json:"finishedAt,omitempty"`
	PullRequests      []protocol.RolloutPullRequest `json:"pullRequests,omitempty"`
	Commits           int                           `json:"commits,omitempty"`
	PendingChanges    []string                      `json:"pendingChanges,omitempty"`
	AcceptanceSummary string                        `json:"acceptanceSummary,omitempty"`
	Simulator         *PhoneSimulatorResult         `json:"simulator,omitempty"`
	TestFlight        *PhoneTestFlightResult        `json:"testFlight,omitempty"`
}

// PhoneSimulatorResult captures the live iOS simulator run/tap/screenshot acceptance gate output.
type PhoneSimulatorResult struct {
	Command     string   `json:"command,omitempty"`
	Passed      bool     `json:"passed"`
	Screenshots []string `json:"screenshots,omitempty"`
	DurationSec int      `json:"durationSec,omitempty"`
	Detail      string   `json:"detail,omitempty"`
}

// PhoneTestFlightResult captures the verified App Store Connect / TestFlight state for a build.
type PhoneTestFlightResult struct {
	AppID           string `json:"appId,omitempty"`
	BundleID        string `json:"bundleId,omitempty"`
	Version         string `json:"version,omitempty"`
	BuildNumber     int    `json:"buildNumber"`
	ProcessingState string `json:"processingState,omitempty"`
	TestFlightState string `json:"testFlightState,omitempty"`
	ExternalState   string `json:"externalState,omitempty"`
	BetaReviewState string `json:"betaReviewState,omitempty"`
}

// PhoneVersion holds the marketing version, monotonic build number, and paired desktop release version for a commit.
type PhoneVersion struct {
	Version        string
	BuildNumber    int
	DesktopVersion string
}

// PhoneChangeReport describes whether a commit introduces new phone changes relative to last-build and prior uploads.
type PhoneChangeReport struct {
	UIHash         string
	BaselineHash   string
	LastBuildNum   int
	LastBuildSHA   string
	PendingChanges []string
	Changed        bool
}

// PhoneSource manages git fetching, worktree creation, acceptance gating, building, uploading, and TestFlight verification for the iOS companion app.
type PhoneSource struct {
	URL, Branch, Dir string
	MinFree          int64
	BuildSlots       *devrelease.BuildSlotPool
	BuildJobs        int
	SimulatorPattern string
	// SimulatorDevice is the name or UDID of the simulator to use. Without it the run takes the one that is booted, which may be somebody's.
	SimulatorDevice   string
	SimulatorTimeout  time.Duration
	TestFlightTimeout time.Duration
	TestFlightPoll    time.Duration
	// RequireCI checks .github/scripts/clients-passed.sh before building a store package.
	RequireCI bool
	// Nightly makes the build of the night: this computer tries the app itself, in the simulator and with the tests of the phone's client, in place of the acceptance that a person records and of the tests on GitHub.
	Nightly bool
	// Groups are the TestFlight groups that get the build, by name or ID and separated by commas. Without them only those with access to all builds do.
	Groups string
	Log    func(format string, args ...any)

	// Optional overrides for testing without macOS/Xcode/App Store Connect.
	RunSimulator     func(ctx context.Context, worktree, commit string, jobs int) (PhoneSimulatorResult, error)
	CheckClients     func(ctx context.Context, worktree, commit string) error
	BuildStore       func(ctx context.Context, worktree string, v PhoneVersion, jobs int) (string, error)
	UploadTestFlight func(ctx context.Context, worktree, ipaPath string) error
	VerifyTestFlight func(ctx context.Context, worktree string, expectedBuild int) (PhoneTestFlightResult, error)
	free             func(dir string) (int64, error)
	buildTimeout     time.Duration // 0 is phoneBuildTimeout
}

// PhoneRunner watches a branch for phone changes, coalesces rapid merges, runs the iOS simulator acceptance gate first, and only then builds and uploads to TestFlight.
type PhoneRunner struct {
	Dir    string
	Source *PhoneSource
	// DryRun checks phone changes, version rules, and acceptance gates, then stops before building or uploading a store package.
	DryRun bool
	// Poll is how often the branch is checked. Quiet and Limit coalesce rapid merges.
	Poll, Quiet, Limit time.Duration
	Log                func(format string, args ...any)
	Tell               func(eventType string, r protocol.HookRollout)

	// Optional overrides for unit tests.
	Head  func(ctx context.Context) (string, error)
	Fetch func(ctx context.Context) error
	NowFn func() time.Time

	state PhoneState
	// kept is the state that Watch or Now found.
	kept PhoneState
}

func phoneStatePath(dir string) string   { return filepath.Join(dir, "phone-state.json") }
func phoneRequestPath(dir string) string { return filepath.Join(dir, "phone-request") }

// LoadPhoneState reads phone-state.json in dir, returning an empty state when it does not exist yet.
func LoadPhoneState(dir string) (PhoneState, error) {
	var st PhoneState
	data, err := os.ReadFile(phoneStatePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := jsonv2.Unmarshal(data, &st, rolloutJSONUnmarshalOpts); err != nil {
		return st, fmt.Errorf("%s: %w", phoneStatePath(dir), err)
	}
	return st, nil
}

// RequestPhone asks a running `kaji rollout phone watch` in dir to process the newest commit immediately.
func RequestPhone(dir string) error { return os.WriteFile(phoneRequestPath(dir), nil, 0o600) }

// PhoneLock keeps a second phone rollout out of dir without colliding with the server rollout lock.
func PhoneLock(dir string) (*config.InstanceLock, error) {
	mgr, err := config.Open(filepath.Join(dir, "phone-lock"))
	if err != nil {
		return nil, err
	}
	return mgr.AcquireLock()
}

func (s *PhoneSource) log(format string, args ...any) {
	if s != nil && s.Log != nil {
		s.Log(format, args...)
	}
}

func (s *PhoneSource) repo() string { return filepath.Join(s.Dir, "phone-source.git") }

func (s *PhoneSource) baseSource() Source {
	return Source{URL: s.URL, Branch: s.Branch, Dir: s.Dir, Log: s.Log, MinFree: s.MinFree, free: s.free}
}

// Repository returns the GitHub repository as owner/name, or "" for non-GitHub remotes.
func (s *PhoneSource) Repository() string { return s.baseSource().Repository() }

// Head returns the current tip commit of Branch without fetching it.
func (s *PhoneSource) Head(ctx context.Context) (string, error) {
	return s.baseSource().Head(ctx)
}

// Fetch updates the bare phone mirror with Branch and v* tags.
func (s *PhoneSource) Fetch(ctx context.Context) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if _, err := git(ctx, s.Dir, "init", "--quiet", "--bare", s.repo()); err != nil {
		return err
	}
	_, err := git(ctx, s.repo(), "fetch", "--quiet", "--force", "--no-tags", s.URL, "+refs/heads/"+s.Branch+":refs/heads/"+s.Branch, "+refs/tags/v*:refs/tags/v*")
	return err
}

// Changes lists pull requests merged between from and to in the bare phone mirror.
func (s *PhoneSource) Changes(ctx context.Context, from, to string) ([]protocol.RolloutPullRequest, int, error) {
	args := []string{"log", "--first-parent", "--format=%B%x00", "--max-count=500"}
	if from != "" {
		args = append(args, from+".."+to)
	} else {
		args = append(args, "--max-count=1", to)
	}
	out, err := git(ctx, s.repo(), args...)
	if err != nil {
		return nil, 0, err
	}
	repoName := s.Repository()
	var pulls []protocol.RolloutPullRequest
	commits := 0
	for message := range strings.SplitSeq(out, "\x00") {
		if strings.TrimSpace(message) == "" {
			continue
		}
		commits++
		pr, ok := parseMergedPR(repoName, message)
		if ok && !slices.ContainsFunc(pulls, func(p protocol.RolloutPullRequest) bool { return p.Number == pr.Number }) {
			pulls = append(pulls, pr)
		}
	}
	return pulls, commits, nil
}

var (
	phoneMergeSubject  = regexp.MustCompile(`^Merge pull request #(\d+) from `)
	phoneSquashSubject = regexp.MustCompile(`^(.*\S)\s+\(#(\d+)\)$`)
)

func parseMergedPR(repository, message string) (protocol.RolloutPullRequest, bool) {
	subject, body, _ := strings.Cut(strings.TrimSpace(message), "\n")
	var pr protocol.RolloutPullRequest
	if m := phoneMergeSubject.FindStringSubmatch(subject); m != nil {
		pr.Number, _ = strconv.Atoi(m[1])
		pr.Title, _, _ = strings.Cut(strings.TrimSpace(body), "\n")
	} else if m := phoneSquashSubject.FindStringSubmatch(subject); m != nil {
		pr.Number, _ = strconv.Atoi(m[2])
		pr.Title = m[1]
	}
	if pr.Number == 0 {
		return pr, false
	}
	if repository != "" {
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repository, pr.Number)
	}
	return pr, true
}

func (s *PhoneSource) checkSpace() error {
	if s.MinFree <= 0 {
		return nil
	}
	freeFn := s.free
	if freeFn == nil {
		freeFn = func(dir string) (int64, error) {
			free, _, err := resources.DiskUsage(dir)
			return int64(free), err
		}
	}
	left, err := freeFn(s.Dir)
	if err != nil || left >= s.MinFree {
		return nil
	}
	return noRoomError{min: s.MinFree}
}

func (s *PhoneSource) checkoutWorktree(ctx context.Context, commit string) (string, func(), error) {
	tmp, err := os.MkdirTemp(s.Dir, phoneWorkPrefix)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() {
		for range 20 {
			if os.RemoveAll(tmp) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	worktree := filepath.Join(tmp, "source")
	if _, err := git(ctx, s.Dir, "clone", "--quiet", "--shared", "--no-checkout", s.repo(), worktree); err != nil {
		cleanup()
		return "", nil, err
	}
	if _, err := git(ctx, worktree, "checkout", "--quiet", "--detach", commit); err != nil {
		cleanup()
		return "", nil, err
	}
	return worktree, cleanup, nil
}

// InspectChanges checks whether commit has phone UI changes compared to apps/companion/acceptance/last-build and lastUploadedHash.
func (s *PhoneSource) InspectChanges(ctx context.Context, worktree, commit, lastUploadedHash string) (PhoneChangeReport, error) {
	var rep PhoneChangeReport
	uiHash, err := runRepoScript(ctx, worktree, ".github/scripts/phone-ui-files.sh", "--hash", commit)
	if err != nil {
		return rep, fmt.Errorf("hash phone UI files: %w", err)
	}
	rep.UIHash = strings.TrimSpace(uiHash)

	lastBuildRaw, err := git(ctx, worktree, "show", commit+":apps/companion/acceptance/last-build")
	if err != nil {
		return rep, fmt.Errorf("read apps/companion/acceptance/last-build: %w", err)
	}
	fields := strings.Fields(lastBuildRaw)
	if len(fields) < 2 {
		return rep, fmt.Errorf("apps/companion/acceptance/last-build: expected '<build> <commit>', got %q", strings.TrimSpace(lastBuildRaw))
	}
	rep.LastBuildNum, err = strconv.Atoi(fields[0])
	if err != nil {
		return rep, fmt.Errorf("apps/companion/acceptance/last-build: invalid build number %q: %w", fields[0], err)
	}
	rep.LastBuildSHA = fields[1]

	baseHash, err := runRepoScript(ctx, worktree, ".github/scripts/phone-ui-files.sh", "--hash", rep.LastBuildSHA)
	if err == nil {
		rep.BaselineHash = strings.TrimSpace(baseHash)
	}

	pendingOut, err := runRepoScript(ctx, worktree, ".github/scripts/phone-accepted.sh", "--pending", commit)
	if err != nil {
		return rep, fmt.Errorf("list pending phone changes: %w", err)
	}
	rep.PendingChanges = parsePendingChanges(pendingOut)

	if rep.UIHash == "" {
		return rep, errors.New("phone UI hash is empty")
	}
	if lastUploadedHash != "" && rep.UIHash == lastUploadedHash {
		rep.Changed = false
		return rep, nil
	}
	if rep.BaselineHash != "" && rep.UIHash == rep.BaselineHash && len(rep.PendingChanges) == 0 {
		rep.Changed = false
		return rep, nil
	}
	rep.Changed = len(rep.PendingChanges) > 0 || (rep.BaselineHash != "" && rep.UIHash != rep.BaselineHash)
	return rep, nil
}

func parsePendingChanges(output string) []string {
	var out []string
	for line := range strings.Lines(output) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "Since build ") || strings.HasPrefix(trimmed, "ui:") {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

var semverThree = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// ComputeVersion runs .github/scripts/phone-version.sh and enforces the minor-only build increment rule.
func (s *PhoneSource) ComputeVersion(ctx context.Context, worktree, commit string, lastUploadedBuild int, lastVersion string) (PhoneVersion, error) {
	out, err := runRepoScript(ctx, worktree, ".github/scripts/phone-version.sh", commit)
	if err != nil {
		return PhoneVersion{}, fmt.Errorf("phone version: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) != 3 {
		return PhoneVersion{}, fmt.Errorf("phone-version.sh returned %q, expected '<version> <build> <desktop>'", strings.TrimSpace(out))
	}
	if !semverThree.MatchString(fields[0]) {
		return PhoneVersion{}, fmt.Errorf("invalid phone marketing version %q (expected X.Y.Z)", fields[0])
	}
	buildNum, err := strconv.Atoi(fields[1])
	if err != nil || buildNum <= 0 {
		return PhoneVersion{}, fmt.Errorf("invalid phone build number %q", fields[1])
	}
	if lastUploadedBuild > 0 && buildNum <= lastUploadedBuild {
		return PhoneVersion{}, fmt.Errorf("build number %d is not above the last uploaded TestFlight build %d", buildNum, lastUploadedBuild)
	}
	if lastVersion != "" && compareThreePartVersion(fields[0], lastVersion) < 0 {
		return PhoneVersion{}, fmt.Errorf("phone marketing version %s is lower than the last uploaded version %s", fields[0], lastVersion)
	}
	return PhoneVersion{
		Version:        fields[0],
		BuildNumber:    buildNum,
		DesktopVersion: fields[2],
	}, nil
}

func compareThreePartVersion(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(pa), len(pb)) {
		va, _ := strconv.Atoi(pa[i])
		vb, _ := strconv.Atoi(pb[i])
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

// CheckAccepted runs .github/scripts/phone-accepted.sh on commit. Fails closed on unaccepted UI.
func (s *PhoneSource) CheckAccepted(ctx context.Context, worktree, commit string) (string, error) {
	out, err := runRepoScript(ctx, worktree, ".github/scripts/phone-accepted.sh", commit)
	if err != nil {
		return "", fmt.Errorf("acceptance gate refused commit: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// runSimulatorGate takes no build slot: it may run for SimulatorTimeout, and server rollouts would wait for it all that time.
func (s *PhoneSource) runSimulatorGate(ctx context.Context, worktree, commit string) (PhoneSimulatorResult, error) {
	jobs := devrelease.HeavyBuildJobs(s.BuildJobs)
	if s.RunSimulator != nil {
		return s.RunSimulator(ctx, worktree, commit, jobs)
	}
	return s.defaultRunSimulator(ctx, worktree, commit, jobs)
}

func (s *PhoneSource) defaultRunSimulator(ctx context.Context, worktree, _ string, jobs int) (PhoneSimulatorResult, error) {
	if runtime.GOOS != "darwin" {
		return PhoneSimulatorResult{}, fmt.Errorf("iOS simulator acceptance gate requires macOS with Xcode (current OS: %s)", runtime.GOOS)
	}
	pattern := s.SimulatorPattern
	if strings.TrimSpace(pattern) == "" {
		pattern = DefaultPhoneSimulatorPattern
	}
	timeout := s.SimulatorTimeout
	if timeout <= 0 {
		timeout = DefaultPhoneSimulatorTimeout
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	relShots := filepath.Join(".nsgo", "test", "screenshots", "ios_simulator")
	// nsgo counts the folder from where it runs, not from the app.
	absShots := filepath.Join(worktree, relShots)
	_ = os.RemoveAll(absShots)

	args := []string{
		"tool", "nsgo", "test",
		"-target", "ios_simulator",
		"-screenshots", relShots,
		"-run", pattern,
		"-v",
	}
	if s.SimulatorDevice != "" {
		args = append(args, "-device", s.SimulatorDevice)
	}
	args = append(args, "apps/companion")
	started := time.Now()
	cmd := exec.CommandContext(sctx, "go", args...)
	cmd.Dir = worktree
	cmd.Env = withBuildJobsEnv(os.Environ(), jobs)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := runPhoneTool(cmd)
	dur := int(time.Since(started).Round(time.Second).Seconds())
	res := PhoneSimulatorResult{
		Command:     "go " + strings.Join(args, " "),
		DurationSec: dur,
	}
	if err != nil {
		res.Detail = tailOutput(out.String(), 1500)
		return res, fmt.Errorf("iOS simulator acceptance failed: %w: %s", err, res.Detail)
	}
	shots, err := collectScreenshots(absShots)
	if err != nil {
		return res, fmt.Errorf("inspect simulator screenshots: %w", err)
	}
	if len(shots) == 0 {
		res.Detail = "simulator test passed but produced no screenshots >= 1000 bytes"
		return res, errors.New(res.Detail)
	}
	res.Passed = true
	res.Screenshots = shots
	res.Detail = fmt.Sprintf("simulator passed in %ds with %d screenshots", dur, len(shots))
	return res, nil
}

func collectScreenshots(dir string) ([]string, error) {
	var shots []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".png" && ext != ".webp" && ext != ".jpg" && ext != ".jpeg" {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() < minScreenshotBytes {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			rel = filepath.Base(path)
		}
		shots = append(shots, filepath.ToSlash(rel))
		return nil
	})
	slices.Sort(shots)
	return shots, err
}

func (s *PhoneSource) checkClients(ctx context.Context, worktree, commit string) error {
	if !s.RequireCI && !s.Nightly {
		return nil
	}
	if s.CheckClients != nil {
		return s.CheckClients(ctx, worktree, commit)
	}
	if s.Nightly {
		return s.testClient(ctx, worktree)
	}
	_, err := runRepoScript(ctx, worktree, ".github/scripts/clients-passed.sh", commit, "others", "shared")
	if err != nil {
		return fmt.Errorf("client test gate failed: %w", err)
	}
	return nil
}

// testClient runs the tests of the phone's client here, and once more when they fail: on a busy computer one of hundreds may run out of time, which fails only twice when the app is broken.
func (s *PhoneSource) testClient(ctx context.Context, worktree string) error {
	var err error
	for range 2 {
		var out bytes.Buffer
		cmd := exec.CommandContext(ctx, "go", "tool", "nsgo", "test", "-timeout", "30m", "apps/companion")
		cmd.Dir = worktree
		cmd.Env = withBuildJobsEnv(os.Environ(), devrelease.HeavyBuildJobs(s.BuildJobs))
		cmd.Stdout, cmd.Stderr = &out, &out
		if err = runPhoneTool(cmd); err == nil || ctx.Err() != nil {
			return err
		}
		err = fmt.Errorf("the tests of the phone's client failed: %w: %s", err, tailOutput(out.String(), 1500))
		s.log("%v", err)
	}
	return err
}

func (s *PhoneSource) buildStorePackage(ctx context.Context, worktree string, v PhoneVersion, commit string) (string, error) {
	jobs := devrelease.HeavyBuildJobs(s.BuildJobs)
	if s.BuildSlots != nil {
		slot, err := s.BuildSlots.Acquire(ctx, "ios-phone-build "+short(commit), func(holders string) {
			s.log("%s waits for a build slot before store build (held by %s)", short(commit), holders)
		})
		if err != nil {
			return "", err
		}
		defer slot.Release()
	}
	build := s.BuildStore
	if build == nil {
		build = s.defaultBuildStore
	}
	timeout := cmp.Or(s.buildTimeout, phoneBuildTimeout)
	bctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ipa, err := build(bctx, worktree, v, jobs)
	if err != nil && bctx.Err() != nil && ctx.Err() == nil {
		return "", fmt.Errorf("the store build did not end within %s: %w", timeout, err)
	}
	return ipa, err
}

// runPhoneTool runs cmd and stops it with everything it started when its context ends. What went on without it, such as a simulator, may keep its output open, which does not hold up the rollout.
func runPhoneTool(cmd *exec.Cmd) error {
	procgroup.KillOnCancel(cmd)
	cmd.WaitDelay = time.Minute
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

func (s *PhoneSource) defaultBuildStore(ctx context.Context, worktree string, v PhoneVersion, jobs int) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("iOS store IPA build requires macOS with Xcode (current OS: %s)", runtime.GOOS)
	}
	ldflags := fmt.Sprintf(
		"-X github.com/yldm-ai/kaji/apps/internal/system/localdaemon.backendVersion=%s -X github.com/yldm-ai/kaji/packages/daemon/server.Version=%s",
		v.DesktopVersion, v.DesktopVersion,
	)
	cmd := exec.CommandContext(ctx, "go", "tool", "nsgo", "build",
		"-channel", "store",
		"-target", "ios",
		"-version", v.Version,
		"-build-number", strconv.Itoa(v.BuildNumber),
		"-ldflags", ldflags,
		"apps/companion",
	)
	cmd.Dir = worktree
	cmd.Env = withBuildJobsEnv(os.Environ(), jobs)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := runPhoneTool(cmd); err != nil {
		return "", fmt.Errorf("nsgo store build failed: %w: %s", err, tailOutput(out.String(), 1500))
	}
	ipa, err := findBuiltIPA(filepath.Join(worktree, "apps", "companion"))
	if err != nil {
		return "", err
	}
	return ipa, nil
}

func findBuiltIPA(appDir string) (string, error) {
	var best string
	var bestTime time.Time
	err := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".ipa") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if best == "" || info.ModTime().After(bestTime) {
			best, bestTime = path, info.ModTime()
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if best == "" {
		return "", fmt.Errorf("store build succeeded but no .ipa was found under %s", appDir)
	}
	return best, nil
}

// whatToTest is the longest text that TestFlight shows for a build.
const whatToTest = 4000

// writeWhatToTest tells testers what ro brings, in every language of the store's listing, since TestFlight shows only that of the device.
func writeWhatToTest(worktree string, ro *PhoneRollout) error {
	text := fmt.Sprintf("Commit %s, with %d changes that nobody tried by hand yet.\n", short(ro.Commit), len(ro.PendingChanges))
	for _, change := range slices.Backward(ro.PendingChanges) {
		_, subject, _ := strings.Cut(change, "  ")
		line := "\n- " + cmp.Or(strings.TrimSpace(strings.ReplaceAll(subject, "[skip ci]", "")), change)
		if utf8.RuneCountInString(text)+utf8.RuneCountInString(line) > whatToTest {
			break
		}
		text += line
	}
	listings, err := filepath.Glob(filepath.Join(worktree, "apps", "companion", "store", "*", "listing.yaml"))
	if err != nil {
		return err
	}
	for _, listing := range listings {
		if err := os.WriteFile(filepath.Join(filepath.Dir(listing), "what_to_test.md"), []byte(text+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *PhoneSource) uploadToTestFlight(ctx context.Context, worktree, ipaPath string) error {
	if s.UploadTestFlight != nil {
		return s.UploadTestFlight(ctx, worktree, ipaPath)
	}
	ctx, cancel := context.WithTimeout(ctx, phoneUploadTimeout)
	defer cancel()
	args := []string{"tool", "nsgo", "publish", "ios", "-listings", "apps/companion/store", "-uses-non-exempt-encryption=false", "-json"}
	if s.Groups != "" {
		args = append(args, "-group", s.Groups)
	}
	env, err := publishEnv(ctx)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "go", append(args, ipaPath)...)
	cmd.Dir, cmd.Env = worktree, env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := runPhoneTool(cmd); err != nil {
		return fmt.Errorf("TestFlight upload failed: %w: %s", err, tailOutput(out.String(), 1500))
	}
	return nil
}

func (s *PhoneSource) verifyTestFlightBuild(ctx context.Context, worktree string, expectedBuild int) (PhoneTestFlightResult, error) {
	if s.VerifyTestFlight != nil {
		return s.VerifyTestFlight(ctx, worktree, expectedBuild)
	}
	timeout := s.TestFlightTimeout
	if timeout <= 0 {
		timeout = DefaultPhoneTestFlightTimeout
	}
	poll := s.TestFlightPoll
	if poll <= 0 {
		poll = DefaultPhoneTestFlightPoll
	}
	env, err := publishEnv(ctx)
	if err != nil {
		return PhoneTestFlightResult{BuildNumber: expectedBuild}, err
	}
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return PhoneTestFlightResult{BuildNumber: expectedBuild}, fmt.Errorf("timed out waiting for TestFlight build %d to reach VALID and IN_BETA_TESTING", expectedBuild)
		}
		pctx, cancel := context.WithTimeout(ctx, remaining)
		cmd := exec.CommandContext(pctx, "go", "tool", "nsgo", "publish", "status",
			"-store", "appstore",
			"-platform", "ios",
			"-watch",
			"-until", "testflight-ready",
			"-interval", poll.String(),
			"-timeout", remaining.Round(time.Second).String(),
			"-json",
			"apps/companion",
		)
		cmd.Dir, cmd.Env = worktree, env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		runErr := runPhoneTool(cmd)
		cancel()

		res, ready, fatalErr := ParseTestFlightStatus(stdout.Bytes(), expectedBuild)
		if fatalErr != nil {
			return res, fatalErr
		}
		if ready {
			return res, nil
		}
		if runErr != nil && ctx.Err() != nil {
			return res, ctx.Err()
		}
		// App Store Connect can take 30-120s after altool completes before the new build number appears in latestBuild.
		if runErr != nil && len(bytes.TrimSpace(stdout.Bytes())) == 0 {
			return res, fmt.Errorf("query TestFlight status: %w: %s", runErr, tailOutput(stderr.String(), 1000))
		}
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-time.After(min(poll, max(time.Second, time.Until(deadline)))):
		}
	}
}

type nsgoPublishStatusReport struct {
	AppStore *struct {
		App struct {
			ID       string `json:"id"`
			BundleID string `json:"bundleId"`
		} `json:"app"`
		LatestBuild *nsgoASCBuild  `json:"latestBuild"`
		Builds      []nsgoASCBuild `json:"builds"`
		TestFlight  *struct {
			InternalBuildState string `json:"internalBuildState"`
			ExternalBuildState string `json:"externalBuildState"`
			BetaReviewState    string `json:"betaReviewState"`
		} `json:"testFlight"`
	} `json:"appStore"`
}

type nsgoASCBuild struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	BuildNumber     string `json:"buildNumber"`
	ProcessingState string `json:"processingState"`
	// InternalBuildState and ExternalBuildState are the TestFlight states of this build. The testFlight object of the report has those of the newest one.
	InternalBuildState string `json:"internalBuildState"`
	ExternalBuildState string `json:"externalBuildState"`
}

// ParseTestFlightStatus parses `nsgo publish status -json` output for expectedBuild.
// It returns (result, ready, fatalErr):
//   - fatalErr != nil when the build failed processing or hit a blocked TestFlight state.
//   - ready == true when expectedBuild reached processingState VALID and TestFlight state IN_BETA_TESTING or READY_FOR_BETA_TESTING.
//   - ready == false, fatalErr == nil when App Store Connect has not finished processing expectedBuild yet.
func ParseTestFlightStatus(data []byte, expectedBuild int) (PhoneTestFlightResult, bool, error) {
	res := PhoneTestFlightResult{BuildNumber: expectedBuild}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return res, false, nil
	}
	var report nsgoPublishStatusReport
	if err := jsonv2.Unmarshal(trimmed, &report, rolloutJSONUnmarshalOpts); err != nil {
		return res, false, fmt.Errorf("parse nsgo publish status JSON: %w", err)
	}
	if report.AppStore == nil {
		return res, false, nil
	}
	res.AppID = report.AppStore.App.ID
	res.BundleID = report.AppStore.App.BundleID

	want := strconv.Itoa(expectedBuild)
	var matched *nsgoASCBuild
	if b := report.AppStore.LatestBuild; b != nil && strings.TrimSpace(b.BuildNumber) == want {
		matched = b
	} else {
		for i := range report.AppStore.Builds {
			if strings.TrimSpace(report.AppStore.Builds[i].BuildNumber) == want {
				matched = &report.AppStore.Builds[i]
				break
			}
		}
	}
	if matched == nil {
		return res, false, nil
	}

	res.Version = matched.Version
	res.ProcessingState = strings.ToUpper(strings.TrimSpace(matched.ProcessingState))
	res.TestFlightState = strings.ToUpper(strings.TrimSpace(matched.InternalBuildState))
	res.ExternalState = strings.ToUpper(strings.TrimSpace(matched.ExternalBuildState))
	if report.AppStore.TestFlight != nil && matched == report.AppStore.LatestBuild {
		res.TestFlightState = strings.ToUpper(strings.TrimSpace(report.AppStore.TestFlight.InternalBuildState))
		res.ExternalState = strings.ToUpper(strings.TrimSpace(report.AppStore.TestFlight.ExternalBuildState))
		res.BetaReviewState = strings.ToUpper(strings.TrimSpace(report.AppStore.TestFlight.BetaReviewState))
	}

	switch res.ProcessingState {
	case "FAILED", "INVALID":
		return res, false, fmt.Errorf("TestFlight build %d processing failed with state %s", expectedBuild, res.ProcessingState)
	}
	switch res.TestFlightState {
	case "PROCESSING_EXCEPTION", "MISSING_EXPORT_COMPLIANCE", "EXPIRED":
		return res, false, fmt.Errorf("TestFlight build %d blocked with state %s", expectedBuild, res.TestFlightState)
	}

	tfReady := res.TestFlightState == "IN_BETA_TESTING" || res.TestFlightState == "READY_FOR_BETA_TESTING"
	if res.ProcessingState == "VALID" && tfReady {
		return res, true, nil
	}
	return res, false, nil
}

func runRepoScript(ctx context.Context, worktree, relScript string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, phoneScriptTimeout)
	defer cancel()
	scriptPath := filepath.Join(worktree, filepath.FromSlash(relScript))
	cmd := exec.CommandContext(ctx, "bash", append([]string{scriptPath}, args...)...)
	cmd.Dir = worktree
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runPhoneTool(cmd); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(relScript), err, msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func withBuildJobsEnv(env []string, jobs int) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		return strings.HasPrefix(v, "GOMAXPROCS=") || strings.HasPrefix(v, "NSGO_BUILD_JOBS=")
	})
	return append(out,
		fmt.Sprintf("GOMAXPROCS=%d", jobs),
		fmt.Sprintf("NSGO_BUILD_JOBS=%d", jobs),
	)
}

func tailOutput(s string, maxBytes int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxBytes {
		return trimmed
	}
	return "..." + trimmed[len(trimmed)-maxBytes:]
}

func (r *PhoneRunner) log(format string, args ...any) {
	if r.Log != nil {
		r.Log(format, args...)
	}
}

func (r *PhoneRunner) now() time.Time {
	if r.NowFn != nil {
		return r.NowFn()
	}
	return time.Now()
}

func (r *PhoneRunner) head(ctx context.Context) (string, error) {
	if r.Head != nil {
		return r.Head(ctx)
	}
	return r.Source.Head(ctx)
}

func (r *PhoneRunner) fetch(ctx context.Context) error {
	if r.Fetch != nil {
		return r.Fetch(ctx)
	}
	return r.Source.Fetch(ctx)
}

func (r *PhoneRunner) load() (err error) {
	// The clones, with their builds, of a runner that was killed. The caller holds PhoneLock.
	left, _ := fs.Glob(os.DirFS(r.Dir), phoneWorkPrefix+"*")
	for _, name := range left {
		_ = os.RemoveAll(filepath.Join(r.Dir, name))
	}
	r.state, err = LoadPhoneState(r.Dir)
	r.kept = r.state
	return err
}

// save writes the state. A dry run uploads nothing, so it leaves what the next watch has to do as it was.
func (r *PhoneRunner) save() error {
	st := r.state
	if r.DryRun {
		st.Head, st.Pending = r.kept.Head, r.kept.Pending
	}
	return devrelease.WriteJSON(phoneStatePath(r.Dir), st)
}

func (r *PhoneRunner) tell(eventType string, ro *PhoneRollout) {
	if r.Tell == nil {
		return
	}
	started := ro.StartedAt.UTC()
	ev := protocol.HookRollout{
		Client:       PhoneClientIOS,
		Repository:   r.Source.Repository(),
		Commit:       ro.Commit,
		Version:      ro.Version,
		BuildNumber:  ro.BuildNumber,
		PullRequests: ro.PullRequests,
		Commits:      ro.Commits,
		Error:        ro.Error,
		DryRun:       ro.DryRun,
		StartedAt:    &started,
	}
	if ro.FinishedAt != nil {
		finished := ro.FinishedAt.UTC()
		ev.FinishedAt = &finished
	}
	if ro.TestFlight != nil {
		ev.ProcessingState = ro.TestFlight.ProcessingState
		ev.TestFlightState = ro.TestFlight.TestFlightState
	}
	r.Tell(eventType, ev)
}

// Watch follows the branch, coalesces rapid merges, runs the iOS simulator acceptance gate first, and uploads accepted phone builds to TestFlight.
func (r *PhoneRunner) Watch(ctx context.Context) error {
	if err := r.load(); err != nil {
		return err
	}
	poll := r.Poll
	if poll <= 0 {
		poll = DefaultPhonePoll
	}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if err := r.step(ctx); err != nil && ctx.Err() == nil {
			r.log("phone rollout: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Now processes the newest commit on the branch immediately without waiting for the quiet period.
func (r *PhoneRunner) Now(ctx context.Context) (PhoneRollout, error) {
	if err := r.load(); err != nil {
		return PhoneRollout{}, err
	}
	head, err := r.head(ctx)
	if err != nil {
		return PhoneRollout{}, err
	}
	now := r.now()
	r.state.Head = head
	r.state.Pending = &Pending{Commit: head, Since: now, Changed: now}
	if err := r.save(); err != nil {
		return PhoneRollout{}, err
	}
	if err := r.process(ctx, head); err != nil {
		return PhoneRollout{}, err
	}
	if r.state.Rollout == nil {
		return PhoneRollout{}, errors.New("phone rollout produced no result")
	}
	return *r.state.Rollout, nil
}

func (r *PhoneRunner) step(ctx context.Context) error {
	head, err := r.head(ctx)
	if err != nil {
		return fmt.Errorf("check branch head: %w", err)
	}
	if err := r.observe(head); err != nil {
		return err
	}
	p := r.state.Pending
	if p == nil || !p.due(r.now(), r.Quiet, r.Limit) {
		return nil
	}
	return r.process(ctx, p.Commit)
}

func (r *PhoneRunner) observe(head string) error {
	now := r.now()
	requested := os.Remove(phoneRequestPath(r.Dir)) == nil
	switch {
	case requested:
		since := now
		if r.Limit > 0 {
			since = now.Add(-r.Limit)
		}
		r.state.Pending = &Pending{Commit: head, Since: since, Changed: now}
		r.log("phone rollout requested for %s", short(head))
	case r.state.Head == head:
		return nil
	case r.state.Head == "":
		r.log("watching phone changes from %s on", short(head))
	case r.state.Rollout != nil && r.state.Rollout.Commit == head && !r.state.Rollout.DryRun:
		r.state.Pending = nil
	case r.state.Pending == nil:
		p := &Pending{Commit: head, Since: now, Changed: now}
		r.state.Pending = p
		if p.due(now, r.Quiet, r.Limit) {
			r.log("%s merged; checking for phone changes", short(head))
		} else {
			r.log("%s merged; coalescing merges before phone rollout", short(head))
		}
	default:
		r.state.Pending.Commit = head
		r.state.Pending.Changed = now
		if r.state.Pending.due(now, r.Quiet, r.Limit) {
			r.log("%s merged too; coalesce window reached", short(head))
		} else {
			r.log("%s merged too; coalescing merges", short(head))
		}
	}
	r.state.Head = head
	return r.save()
}

func (r *PhoneRunner) clearPending(commit string) {
	if r.state.Pending != nil && r.state.Pending.Commit == commit {
		r.state.Pending = nil
	}
}

// fail records what ended ro. A rollout that was stopped did not fail: its commit stays pending, and the next watch goes on with it.
func (r *PhoneRunner) fail(ctx context.Context, ro *PhoneRollout, eventType, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := r.now()
	ro.Phase = PhonePhaseFailed
	ro.Error = reason
	ro.FinishedAt = &now
	r.clearPending(ro.Commit)
	r.log("iOS phone rollout of %s failed: %s", short(ro.Commit), reason)
	r.tell(eventType, ro)
	return r.save()
}

func (r *PhoneRunner) process(ctx context.Context, commit string) error {
	if err := r.fetch(ctx); err != nil {
		return fmt.Errorf("fetch %s: %w", short(commit), err)
	}
	if err := r.Source.checkSpace(); err != nil {
		return fmt.Errorf("%s waits: %w", short(commit), err)
	}

	worktree, cleanup, err := r.Source.checkoutWorktree(ctx, commit)
	if err != nil {
		return fmt.Errorf("checkout %s: %w", short(commit), err)
	}
	defer cleanup()

	if ro := r.state.Rollout; ro != nil && ro.Commit == commit && ro.Phase == PhonePhaseVerifying && !r.DryRun {
		return r.verify(ctx, worktree, ro)
	}

	changes, err := r.Source.InspectChanges(ctx, worktree, commit, r.state.LastUploadedHash)
	if err != nil {
		ro := &PhoneRollout{Commit: commit, DryRun: r.DryRun, StartedAt: r.now()}
		r.state.Rollout = ro
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
	}

	now := r.now()
	ro := &PhoneRollout{
		Commit:         commit,
		UIHash:         changes.UIHash,
		DryRun:         r.DryRun,
		StartedAt:      now,
		PendingChanges: changes.PendingChanges,
	}
	from := r.state.LastUploadedCommit
	if from == "" {
		from = changes.LastBuildSHA
	}
	if pulls, count, err := r.Source.Changes(ctx, from, commit); err == nil {
		ro.PullRequests, ro.Commits = pulls, count
	}

	if !changes.Changed {
		finished := r.now()
		ro.Phase = PhonePhaseSkipped
		ro.FinishedAt = &finished
		r.state.Rollout = ro
		r.clearPending(commit)
		r.log("%s has no new phone UI changes (ui %s); skipping TestFlight build", short(commit), short(changes.UIHash))
		return r.save()
	}

	// Enforce version rule first so every log and event reports the exact version and monotonic build number.
	ver, err := r.Source.ComputeVersion(ctx, worktree, commit, r.state.LastBuildNumber, r.state.LastVersion)
	if err != nil {
		r.state.Rollout = ro
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
	}
	ro.Version = ver.Version
	ro.BuildNumber = ver.BuildNumber
	ro.DesktopVersion = ver.DesktopVersion
	ro.Phase = PhonePhaseAccepting
	r.state.Rollout = ro
	if err := r.save(); err != nil {
		return err
	}
	r.log("starting iOS phone rollout for %s %s (%d), ui %s (%d pending changes)", short(commit), ver.Version, ver.BuildNumber, short(changes.UIHash), len(changes.PendingChanges))
	r.tell(protocol.HookRolloutBuildStarted, ro)

	if r.Source.Nightly {
		// The changes stay pending for the acceptance of the next build that is no nightly one.
		ro.AcceptanceSummary = fmt.Sprintf("nightly build, tried by this computer alone; %d changes wait for an acceptance", len(changes.PendingChanges))
	} else {
		// Gate 1: recorded simulator acceptance in apps/companion/acceptance/acceptance.json (merged is not accepted).
		summary, err := r.Source.CheckAccepted(ctx, worktree, commit)
		if err != nil {
			return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
		}
		ro.AcceptanceSummary = summary
		r.log("recorded acceptance check passed: %s", summary)
	}

	if !r.DryRun && r.Source.UploadTestFlight == nil {
		// Known now, and not after the simulator and the store build, which take a quarter of an hour.
		if _, err := publishEnv(ctx); err != nil {
			return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
		}
	}

	// Gate 2: live iOS simulator acceptance gate (run/tap/screenshot), beside server rollouts.
	simRes, err := r.Source.runSimulatorGate(ctx, worktree, commit)
	ro.Simulator = &simRes
	if err != nil {
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
	}
	if !simRes.Passed || len(simRes.Screenshots) == 0 {
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, "iOS simulator acceptance gate did not record PASS with screenshots")
	}
	r.log("iOS simulator acceptance gate passed (%d screenshots: %s)", len(simRes.Screenshots), strings.Join(simRes.Screenshots, ", "))

	// Gate 3: client tests gate.
	if err := r.Source.checkClients(ctx, worktree, commit); err != nil {
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
	}

	// Dry run stops strictly before building or uploading a store package.
	if r.DryRun {
		finished := r.now()
		ro.Phase = PhonePhaseDryRun
		ro.FinishedAt = &finished
		r.clearPending(commit)
		r.log("dry run passed for iOS phone client %s (%d); store build and TestFlight upload skipped", ver.Version, ver.BuildNumber)
		r.tell(protocol.HookRolloutDone, ro)
		return r.save()
	}

	// Build store IPA (holding the Studio build slot only for the local compile/archive).
	ro.Phase = PhonePhaseBuilding
	if err := r.save(); err != nil {
		return err
	}
	r.log("building iOS store package %s (%d)", ver.Version, ver.BuildNumber)
	ipaPath, err := r.Source.buildStorePackage(ctx, worktree, ver, commit)
	if err != nil {
		return r.fail(ctx, ro, protocol.HookRolloutBuildFailed, err.Error())
	}

	// Upload IPA to TestFlight (network only; Studio build slot already released).
	ro.Phase = PhonePhaseUploading
	if err := r.save(); err != nil {
		return err
	}
	r.log("uploading iOS phone build %s (%d) to TestFlight", ver.Version, ver.BuildNumber)
	if r.Source.Nightly {
		if err := writeWhatToTest(worktree, ro); err != nil {
			return err
		}
	}
	if err := r.Source.uploadToTestFlight(ctx, worktree, ipaPath); err != nil {
		return r.fail(ctx, ro, protocol.HookRolloutFailed, err.Error())
	}

	// Apple has the build now, whatever becomes of the wait for it: the same app is not uploaded again, and its number is taken.
	r.state.LastUploadedHash = changes.UIHash
	r.state.LastUploadedCommit = commit
	r.state.LastBuildNumber = ver.BuildNumber
	r.state.LastVersion = ver.Version
	ro.Phase = PhonePhaseVerifying
	if err := r.save(); err != nil {
		return err
	}
	return r.verify(ctx, worktree, ro)
}

// verify polls App Store Connect until the uploaded build of ro reaches VALID and IN_BETA_TESTING / READY_FOR_BETA_TESTING.
func (r *PhoneRunner) verify(ctx context.Context, worktree string, ro *PhoneRollout) error {
	r.log("waiting for TestFlight build %d to reach VALID and IN_BETA_TESTING", ro.BuildNumber)
	tfRes, err := r.Source.verifyTestFlightBuild(ctx, worktree, ro.BuildNumber)
	ro.TestFlight = &tfRes
	if err != nil {
		if tfRes.ProcessingState == "FAILED" || tfRes.ProcessingState == "INVALID" {
			// Nobody gets this build, so the next commit brings the same app again.
			r.state.LastUploadedHash, r.state.LastUploadedCommit = "", ""
		}
		return r.fail(ctx, ro, protocol.HookRolloutFailed, err.Error())
	}

	finished := r.now()
	ro.Phase = PhonePhaseDone
	ro.FinishedAt = &finished
	r.clearPending(ro.Commit)
	r.log("iOS phone client %s (%d) is on TestFlight (%s, %s)", ro.Version, ro.BuildNumber, tfRes.ProcessingState, tfRes.TestFlightState)
	r.tell(protocol.HookRolloutDone, ro)
	return r.save()
}
