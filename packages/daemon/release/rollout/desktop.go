//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Phases of a DesktopClient.
const (
	DesktopPhaseTesting    = "testing"
	DesktopPhaseBuilding   = "building" // and signing, and waiting for Apple's notary
	DesktopPhasePublishing = "publishing"
	DesktopPhaseDone       = "done"
	DesktopPhaseFailed     = "failed"
)

const (
	// DefaultDesktopPoll is how often a DesktopRunner looks for a new release.
	DefaultDesktopPoll = time.Minute
	// DefaultDesktopRetry is the wait before a client whose build or upload failed is tried again.
	DefaultDesktopRetry = 10 * time.Minute
	// desktopTries is how often a client is built for one release. A test that failed is not repeated: test-clients.sh does that itself.
	desktopTries = 3
	// desktopStepTimeout ends a step that hangs. The tests of a part stop by themselves after 40 minutes for each package.
	desktopStepTimeout = 3 * time.Hour
)

// desktopApp is the directory of the desktop app, whose version is that of the daemon.
const desktopApp = "ade"

// sharedPart is the part of the tests that every client has to pass.
const sharedPart = "shared"

// maxGivenWay is for how many releases in a row the other clients give way to the desktop app of the next one.
const maxGivenWay = 3

// DesktopRelease is the newest release of the daemon.
type DesktopRelease struct {
	Version, Commit string
	// HasApp says that the release has the desktop app of its own version, and not one of an earlier release.
	HasApp bool
}

// DesktopClient is how far a client for computers is for a release of the daemon.
type DesktopClient struct {
	// Name is its directory below apps.
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	Phase      string     `json:"phase"`
	Error      string     `json:"error,omitempty"`
	Tries      int        `json:"tries,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// DesktopState is what a DesktopRunner did for the newest release. It is kept in desktop-state.json.
type DesktopState struct {
	// Version and Commit are of the release of the daemon.
	Version string           `json:"version,omitempty"`
	Commit  string           `json:"commit,omitempty"`
	Clients []*DesktopClient `json:"clients,omitempty"`
	// Tested has the parts of the clients whose tests ran for Commit, with "" for those that passed and the reason for the others.
	Tested map[string]string `json:"tested,omitempty"`
	// Settled says that nothing is left to do for the release.
	Settled bool `json:"settled,omitempty"`
	// RetryAt is when what failed is tried again.
	RetryAt *time.Time `json:"retryAt,omitempty"`
	// GivenWay is how many releases in a row came out before all clients of the one before were built.
	GivenWay int `json:"givenWay,omitempty"`
	// Error is why no client could be built.
	Error string `json:"error,omitempty"`
	// PhoneUI is the hash over the files of the user interface that was published for phones last (phone-ui-files.sh).
	PhoneUI string `json:"phoneUi,omitempty"`
}

// Failed names what could not be released, or is empty.
func (s DesktopState) Failed() string {
	var out []string
	if s.Error != "" {
		out = append(out, s.Error)
	}
	for _, c := range s.Clients {
		if c.Phase == DesktopPhaseFailed {
			out = append(out, c.Name+": "+firstLine(c.Error))
		}
	}
	return strings.Join(out, "; ")
}

// DesktopRunner builds the clients for computers from the commit of each release of the daemon, on this Mac, and publishes them. Several releases that come meanwhile share the next build. What is built, and how, is in scripts of the commit, which the workflows for the same by hand run too.
type DesktopRunner struct {
	Dir, URL, Branch string
	// Release is where the clients are published, with the key that signs them.
	Release *Release
	// PhoneUI gets the phone's user interface of each release while it is on there. It may be nil.
	PhoneUI *phoneui.Store
	MinFree int64
	// Poll is how often it looks for a new release, and Retry the wait before a client that failed is tried again.
	Poll, Retry time.Duration
	Log         func(format string, args ...any)
	Tell        func(eventType string, r protocol.HookRollout)

	// latest and run stand in for GitHub and for the scripts in tests.
	latest func(ctx context.Context) (DesktopRelease, error)
	run    func(ctx context.Context, tree, script string, env []string, args ...string) (string, error)

	state DesktopState
	// giveWay lets the other clients wait for the desktop app of a newer release.
	giveWay bool
	// lane is held by the tests that run (see runTests).
	lane     chan struct{}
	laneOnce sync.Once
	// packing is held while the desktop app is packed before its release, and while the release takes it.
	packing sync.Mutex
	// fetching keeps two checkouts from writing the same references.
	fetching sync.Mutex

	// mu guards held, which keeps Watch from beginning anything, and busy, which counts what it is at: a release, and tests ahead of one.
	mu   sync.Mutex
	held bool
	busy int
}

// Hold keeps Watch from beginning another release, or tests ahead of one, until it is called with false. It reports whether nothing is under way. What is under way is finished.
func (r *DesktopRunner) Hold(held bool) (rests bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held = held
	return r.busy == 0
}

// begin reports whether Watch may begin something, after which it has to call end.
func (r *DesktopRunner) begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held {
		return false
	}
	r.busy++
	return true
}

func (r *DesktopRunner) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy--
}

func desktopStatePath(dir string) string   { return filepath.Join(dir, "desktop-state.json") }
func desktopRequestPath(dir string) string { return filepath.Join(dir, "desktop-request") }

// LoadDesktopState reads the state in dir. It is empty before the first release.
func LoadDesktopState(dir string) (DesktopState, error) {
	var st DesktopState
	data, err := os.ReadFile(desktopStatePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := jsonv2.Unmarshal(data, &st, rolloutJSONUnmarshalOpts); err != nil {
		return st, fmt.Errorf("%s: %w", desktopStatePath(dir), err)
	}
	return st, nil
}

// RequestDesktop asks the DesktopRunner that watches in dir to try the newest release again.
func RequestDesktop(dir string) error { return os.WriteFile(desktopRequestPath(dir), nil, 0o600) }

// DesktopLock keeps a second DesktopRunner out of dir.
func DesktopLock(dir string) (*config.InstanceLock, error) {
	mgr, err := config.Open(filepath.Join(dir, "desktop-lock"))
	if err != nil {
		return nil, err
	}
	return mgr.AcquireLock()
}

// LatestDesktop returns the newest release of the daemon and whether it has its own app.
func (t *Release) LatestDesktop(ctx context.Context) (DesktopRelease, error) {
	rel, _, err := t.client.Repositories.GetLatestRelease(ctx, t.owner, t.repo)
	if err != nil {
		return DesktopRelease{}, err
	}
	version := strings.TrimPrefix(rel.TagName, "v")
	if backendrelease.Version(rel.TagName) == "" {
		return DesktopRelease{}, fmt.Errorf("the latest release %q is not one of the daemon", rel.TagName)
	}
	commit, _, err := t.client.Repositories.GetCommitSHA1(ctx, t.owner, t.repo, rel.TagName, "")
	if err != nil {
		return DesktopRelease{}, fmt.Errorf("find the commit of %s: %w", rel.TagName, err)
	}
	return DesktopRelease{Version: version, Commit: commit, HasApp: slices.ContainsFunc(rel.Assets, func(a *github.ReleaseAsset) bool {
		return a.GetName() == "kaji-"+version+"-macos-arm64.dmg"
	})}, nil
}

func (r *DesktopRunner) save() error {
	return devrelease.WriteJSON(desktopStatePath(r.Dir), r.state)
}

// Watch builds the clients for each release from now on, and for the newest one if it has none yet, until ctx ends.
func (r *DesktopRunner) Watch(ctx context.Context) error {
	if err := r.load(); err != nil {
		return err
	}
	r.giveWay = true
	var ahead sync.WaitGroup
	defer ahead.Wait()
	ahead.Go(func() { r.watchAhead(ctx) })
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	for {
		if r.begin() {
			err := r.step(ctx, os.Remove(desktopRequestPath(r.Dir)) == nil)
			r.end()
			if err != nil && ctx.Err() == nil {
				r.Log("clients for computers: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Now builds what the newest release lacks, also when it failed before.
func (r *DesktopRunner) Now(ctx context.Context) (DesktopState, error) {
	if err := r.load(); err != nil {
		return DesktopState{}, err
	}
	err := r.step(ctx, true)
	return r.state, err
}

func (r *DesktopRunner) load() (err error) {
	// What a runner that was killed left. The caller holds DesktopLock.
	left, _ := fs.Glob(os.DirFS(r.Dir), ".desktop-*")
	for _, name := range left {
		_ = os.RemoveAll(filepath.Join(r.Dir, name))
	}
	r.state, err = LoadDesktopState(r.Dir)
	return err
}

func (r *DesktopRunner) newest(ctx context.Context) (DesktopRelease, error) {
	if r.latest != nil {
		return r.latest(ctx)
	}
	return r.Release.LatestDesktop(ctx)
}

// step does what the newest release needs. again tries what failed once more.
func (r *DesktopRunner) step(ctx context.Context, again bool) error {
	rel, err := r.newest(ctx)
	if err != nil {
		return fmt.Errorf("look for the newest release: %w", err)
	}
	switch {
	case again || r.state.Version != rel.Version:
		r.state = DesktopState{Version: rel.Version, Commit: rel.Commit, GivenWay: r.state.GivenWay, PhoneUI: r.state.PhoneUI}
	case r.state.Settled, r.state.RetryAt != nil && time.Now().Before(*r.state.RetryAt):
		return nil
	}
	disk := Source{Dir: r.Dir, MinFree: r.MinFree}
	if err := disk.diskFull(disk.space); err != nil {
		return err
	}
	tree, cleanup, err := r.checkout(ctx, rel.Commit)
	if err != nil {
		return fmt.Errorf("check out %s: %w", short(rel.Commit), err)
	}
	defer cleanup()
	if err := r.publishPhoneUI(ctx, rel, tree); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.Log("phones keep the user interface they have, that of %s was not published: %v", rel.Version, err)
	}
	return r.release(ctx, rel, tree)
}

// publishPhoneUI hands the phone's user interface of rel out to phones, when that is on and rel changes it. A phone downloads all of it for each change. One that fails comes with the next release.
func (r *DesktopRunner) publishPhoneUI(ctx context.Context, rel DesktopRelease, tree string) error {
	if r.PhoneUI == nil {
		return nil
	}
	if phones, err := r.PhoneUI.Phones(); err != nil || phones != protocol.PhoneUIOn {
		return err
	}
	now, err := r.PhoneUI.Current()
	if err != nil {
		return err
	}
	files, err := r.script(ctx, tree, "phone-ui-files.sh", nil, "--hash", rel.Commit)
	if err != nil || now.Revision != "" && files == r.state.PhoneUI {
		return err
	}
	r.Log("building the phone's user interface of %s", rel.Version)
	dir, err := r.heavy(ctx, tree, "build-phone-ui.sh", nil, rel.Version)
	if err != nil {
		return err
	}
	ui, err := r.PhoneUI.Publish(dir)
	if err != nil {
		return err
	}
	r.Log("phones get the user interface of %s (%s)", rel.Version, ui.Revision)
	r.state.PhoneUI = files
	return r.save()
}

// checkout fetches the branch and all tags, by which the clients are numbered, and returns a clone at commit.
func (r *DesktopRunner) checkout(ctx context.Context, commit string) (string, func(), error) {
	r.fetching.Lock()
	defer r.fetching.Unlock()
	repo := filepath.Join(r.Dir, "desktop-source.git")
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return "", nil, err
	}
	if _, err := git(ctx, r.Dir, "init", "--quiet", "--bare", repo); err != nil {
		return "", nil, err
	}
	if _, err := git(ctx, repo, "fetch", "--quiet", "--force", "--no-tags", r.URL, "+refs/heads/"+r.Branch+":refs/heads/"+r.Branch, "+refs/tags/*:refs/tags/*"); err != nil {
		return "", nil, err
	}
	work, err := os.MkdirTemp(r.Dir, ".desktop-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(work) }
	tree := filepath.Join(work, "source")
	if _, err = git(ctx, r.Dir, "clone", "--quiet", "--shared", "--no-checkout", repo, tree); err == nil {
		_, err = git(ctx, tree, "checkout", "--quiet", "--detach", commit)
	}
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return tree, cleanup, nil
}

// release builds and publishes each client that rel lacks. One that fails keeps back no other.
func (r *DesktopRunner) release(ctx context.Context, rel DesktopRelease, tree string) error {
	clients, parts, err := r.due(ctx, rel, tree)
	if err != nil {
		return err
	}
	r.state.RetryAt, r.state.Error = nil, ""
	if len(clients) == 0 {
		r.state.Settled, r.state.GivenWay = true, 0
		return r.save()
	}
	// Without a certificate for example the tests would be for nothing.
	if _, err := r.script(ctx, tree, "build-client.sh", r.signing(), "--check"); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.state.Error, r.state.Settled = err.Error(), true
		r.Log("%s gets no clients for computers: %v", rel.Version, err)
		r.tell(protocol.HookRolloutBuildFailed, &DesktopClient{Name: desktopApp, Version: rel.Version, Error: r.state.Error, StartedAt: time.Now()})
		return r.save()
	}
	// It is settled only at the end, so that a runner that was ended goes on with the rest.
	settled := true
	for i, c := range clients {
		// A client that failed for good stays as it is.
		if c.Phase == DesktopPhaseFailed && c.Tries >= desktopTries {
			continue
		}
		again, err := r.client(ctx, c, parts[i], tree)
		if errors.Is(err, errGivesWay) {
			r.state.GivenWay++
			r.Log("%s %s waits for the desktop app of a newer release", c.Name, c.Version)
			return r.save()
		}
		if err != nil {
			return err
		}
		if again {
			at := time.Now().Add(r.Retry)
			r.state.RetryAt, settled = &at, false
		}
	}
	if r.state.Settled = settled; settled {
		r.state.GivenWay = 0
	}
	return r.save()
}

// errGivesWay says that a client is left for the next release, whose desktop app comes first.
var errGivesWay = errors.New("a newer release has no desktop app yet")

// overtaken reports whether the client of name gives way to the desktop app of a newer release. Otherwise the app that people use would wait for clients that the next release brings as well.
func (r *DesktopRunner) overtaken(ctx context.Context, name string) bool {
	if !r.giveWay || name == desktopApp || r.state.GivenWay >= maxGivenWay {
		return false
	}
	rel, err := r.newest(ctx)
	return err == nil && rel.Version != r.state.Version && !rel.HasApp
}

// untilOvertaken returns a context for the tests of the client of name, which ends with errGivesWay when a newer release comes out meanwhile. Only one part of the tests runs at once, so the desktop app of that release would wait for all of these. The caller calls stop when they ended.
func (r *DesktopRunner) untilOvertaken(ctx context.Context, name string) (testing context.Context, stop func()) {
	if !r.giveWay || name == desktopApp {
		return ctx, func() {}
	}
	testing, cancel := context.WithCancelCause(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		tick := time.NewTicker(r.Poll)
		defer tick.Stop()
		for {
			select {
			case <-testing.Done():
				return
			case <-tick.C:
				if r.overtaken(testing, name) {
					cancel(errGivesWay)
				}
			}
		}
	}()
	return testing, func() {
		cancel(nil)
		<-watched
	}
}

// due returns the clients that have no version from the commit of rel, the desktop app first, and for each the parts of the tests it has to pass.
func (r *DesktopRunner) due(ctx context.Context, rel DesktopRelease, tree string) (clients []*DesktopClient, parts [][]string, err error) {
	add := func(name, version, part string) {
		i := slices.IndexFunc(r.state.Clients, func(c *DesktopClient) bool { return c.Name == name })
		if i < 0 {
			i = len(r.state.Clients)
			r.state.Clients = append(r.state.Clients, &DesktopClient{Name: name})
		}
		c := r.state.Clients[i]
		c.Version = version
		clients, parts = append(clients, c), append(parts, []string{part, sharedPart})
	}
	if !rel.HasApp {
		add(desktopApp, rel.Version, desktopApp)
	}
	others, err := r.script(ctx, tree, "standalone-clients.sh", nil, "HEAD")
	if err != nil {
		return nil, nil, err
	}
	for line := range strings.Lines(others) {
		name, part, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		version, err := r.script(ctx, tree, "next-version.sh", nil, "HEAD", name)
		if err != nil {
			return nil, nil, err
		}
		add(name, version, part)
	}
	return clients, parts, nil
}

// client tests, builds and publishes c and reports whether it has to be tried again. The error is errGivesWay when it has to wait for a newer release.
func (r *DesktopRunner) client(ctx context.Context, c *DesktopClient, parts []string, tree string) (again bool, err error) {
	if r.overtaken(ctx, c.Name) {
		return false, errGivesWay
	}
	c.StartedAt, c.FinishedAt, c.Error, c.Tries = time.Now(), nil, "", c.Tries+1
	phase := func(name string) error {
		c.Phase = name
		return r.save()
	}
	// final is set for a failure that another try does not change.
	fail := func(event string, why error, final bool) (bool, error) {
		if ctx.Err() != nil {
			// It was cut off, which is no result.
			c.Phase, c.Tries = "", c.Tries-1
			return false, errors.Join(ctx.Err(), r.save())
		}
		if final {
			c.Tries = desktopTries
		}
		now := time.Now()
		c.FinishedAt, c.Error = &now, why.Error()
		again := c.Tries < desktopTries
		if again {
			r.Log("%s %s failed and is tried again in %s: %v", c.Name, c.Version, r.Retry, why)
		} else {
			r.Log("%s %s failed: %v", c.Name, c.Version, why)
			r.tell(event, c)
		}
		return again, phase(DesktopPhaseFailed)
	}
	if err := phase(DesktopPhaseTesting); err != nil {
		return false, err
	}
	for _, part := range parts {
		testing, stop := r.untilOvertaken(ctx, c.Name)
		err := r.test(testing, part, tree)
		stop()
		gaveWay := ctx.Err() == nil && errors.Is(context.Cause(testing), errGivesWay)
		if err != nil && !gaveWay {
			return fail(protocol.HookRolloutBuildFailed, err, true)
		}
		// A newer release can have come out during the tests.
		if gaveWay || r.overtaken(ctx, c.Name) {
			c.Phase, c.Tries = "", c.Tries-1
			return false, errGivesWay
		}
	}
	if err := phase(DesktopPhaseBuilding); err != nil {
		return false, err
	}
	if c.Tries == 1 {
		r.tell(protocol.HookRolloutBuildStarted, c)
	}
	if !r.takePacked(c.Name, r.state.Commit, c.Version, tree) {
		r.Log("building %s %s from %s", c.Name, c.Version, short(r.state.Commit))
		if _, err := r.heavy(ctx, tree, "build-client.sh", r.signing(), c.Name, c.Version); err != nil {
			return fail(protocol.HookRolloutBuildFailed, err, false)
		}
	}
	if err := phase(DesktopPhasePublishing); err != nil {
		return false, err
	}
	if _, err := r.script(ctx, tree, "publish-client.sh", nil, c.Name, c.Version); err != nil {
		return fail(protocol.HookRolloutFailed, err, false)
	}
	// The packages are gigabytes, and the next client needs the room.
	_ = os.RemoveAll(distPath(tree, c.Name))
	now := time.Now()
	c.FinishedAt = &now
	r.Log("%s %s is published", c.Name, c.Version)
	r.tell(protocol.HookRolloutDone, c)
	return false, phase(DesktopPhaseDone)
}

// test runs the tests of a part once for the commit of the release. One that failed is not repeated for it.
func (r *DesktopRunner) test(ctx context.Context, part, tree string) error {
	if failed, ok := r.state.Tested[part]; ok {
		if failed != "" {
			return errors.New(failed)
		}
		return nil
	}
	result := ""
	if err := r.runTests(ctx, r.state.Commit, part, tree); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result = err.Error()
	}
	if r.state.Tested == nil {
		r.state.Tested = map[string]string{}
	}
	r.state.Tested[part] = result
	if err := r.save(); err != nil {
		return err
	}
	if result != "" {
		return errors.New(result)
	}
	return nil
}

// heavy runs a script that keeps the computer busy with a part of its processors. It takes no build slot: the daemon and a client would each wait for half an hour of the other's tests, and the app of a release would come two hours after the merge.
func (r *DesktopRunner) heavy(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
	jobs := devrelease.HeavyBuildJobs(0)
	return r.script(ctx, tree, script, append(env, fmt.Sprintf("GOMAXPROCS=%d", jobs), fmt.Sprintf("NSGO_BUILD_JOBS=%d", jobs)), args...)
}

// signing returns the variable with the key that signs updates. Only the script that builds a client gets it, and not the tests.
func (r *DesktopRunner) signing() []string {
	if r.Release == nil || r.Release.key == nil {
		return nil
	}
	return r.Release.key.Environ(nil)
}

// script runs a script of the commit in its clone and returns what it prints.
func (r *DesktopRunner) script(ctx context.Context, tree, name string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, desktopStepTimeout)
	defer cancel()
	if r.run != nil {
		return r.run(ctx, tree, name, env, args...)
	}
	cmd := exec.CommandContext(ctx, "bash", append([]string{filepath.Join(tree, ".github", "scripts", name)}, args...)...)
	cmd.Dir = tree
	cmd.Env = append(append(os.Environ(), "GITHUB_REPOSITORY="+r.Release.owner+"/"+r.Release.repo), env...)
	procgroup.KillOnCancel(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		out := stdout.String() + "\n" + stderr.String()
		return "", fmt.Errorf("%s: %w: %s%s", name, err, failedTests(out), tailOutput(out, 3000))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// failedTests names the tests that gotestsum reports as failed in out. A failed test of a client prints its whole page after its name, so the end of the output may hold nothing else.
func failedTests(out string) string {
	var names []string
	for line := range strings.Lines(out) {
		if rest, ok := strings.CutPrefix(line, "=== FAIL: "); ok {
			if name, _, _ := strings.Cut(strings.TrimSpace(rest), " ("); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "failed tests: " + strings.Join(names, ", ") + "\n"
}

func (r *DesktopRunner) tell(eventType string, c *DesktopClient) {
	name := c.Name
	if name == desktopApp {
		name = "desktop"
	}
	started := c.StartedAt.UTC()
	ev := protocol.HookRollout{Client: name, Repository: backendrelease.Repository, Commit: r.state.Commit, Version: c.Version, Error: c.Error, StartedAt: &started}
	if c.FinishedAt != nil {
		finished := c.FinishedAt.UTC()
		ev.FinishedAt = &finished
	}
	r.Tell(eventType, ev)
}
