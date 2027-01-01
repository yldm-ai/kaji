//go:build !js && !ios && !android

// Package rollout follows a branch and rolls the daemon of every new commit out to all nodes: it waits until the merges pause, builds the CLI on this computer for the platforms of the nodes, uploads it when a Target is set, brings it to one node after the other and lets the daemon there replace itself (package selfupdate). It needs git and Go, but no CI. The build can become an official release on the way (see RolloutRelease in package protocol), for which it is a canary first.
package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Phases of a Rollout.
const (
	PhaseBuilding  = "building"
	PhaseUploading = "uploading"
	PhaseCanary    = "canary" // the build is out as a canary and is tried on a new cloud host
	PhaseRolling   = "rolling"
	PhaseWaiting   = "waiting" // some nodes are busy or out of reach; they are tried again
	PhaseDone      = "done"
	PhaseFailed    = "failed" // the remaining nodes keep their version until the next commit
)

// Default watch intervals. DefaultQuiet coalesces rapid merges into a single rollout build, and DefaultLimit caps how long continuous merges can defer a rollout.
const (
	DefaultPoll  = 30 * time.Second
	DefaultQuiet = time.Minute
	DefaultLimit = 5 * time.Minute
)

// DefaultMinFree is how many GB the disk needs before a build starts (see Source.MinFree).
const DefaultMinFree = 12

// State is what a watch knows. It is kept in state.json so that a restart goes on where the last one stopped.
type State struct {
	// Head is the newest commit seen on the branch.
	Head string `json:"head,omitempty"`
	// Pending is the commit that waits for the merges to pause.
	Pending *Pending `json:"pending,omitempty"`
	Rollout *Rollout `json:"rollout,omitempty"`
	// Live is the last commit that reached every node. What was merged since is what a rollout brings.
	Live string `json:"live,omitempty"`
	// Newest is the highest release version that was offered to a node. Its number is used up, whether or not the release was published.
	Newest string `json:"newest,omitempty"`
	// Prepared is the commit that was built and passed while the nodes got the last one, and did not go out yet (see preparedFirst). The next watch goes on with it.
	Prepared string `json:"prepared,omitempty"`
	// Watch is the watch that runs. One that was killed stays until the next rollout begins.
	Watch *WatchState `json:"watch,omitempty"`
}

// WatchState says which build of Kaji watches.
type WatchState struct {
	Version   string    `json:"version,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	// Refused names the newer build that the watch did not go on in last, and why.
	Refused string `json:"refused,omitempty"`
}

// Pending is a commit that is not rolled out yet.
type Pending struct {
	Commit string `json:"commit"`
	// Since is when the first commit after the last rollout was seen, and Changed when this one was.
	Since   time.Time `json:"since"`
	Changed time.Time `json:"changed"`
	// WaitReason is the plain reason why building this pending commit is currently paused or backing off.
	WaitReason string `json:"waitReason,omitempty"`
	// RetryAt is when a failed retryable build/check will be tried again.
	RetryAt *time.Time `json:"retryAt,omitempty"`
	// Retries is how many retryable build/check attempts have failed for this commit.
	Retries int `json:"retries,omitempty"`
}

// due reports whether no commit came for quiet, or commits kept coming for limit.
func (p *Pending) due(now time.Time, quiet, limit time.Duration) bool {
	return now.Sub(p.Changed) >= quiet || now.Sub(p.Since) >= limit
}

// retryIn puts the next try off after one that failed with why.
func (p *Pending) retryIn(delay time.Duration, why retryableBuildError) {
	p.RetryAt = new(time.Now().Add(delay))
	p.WaitReason = fmt.Sprintf("retry %d in %s after %s", p.Retries, delay.Round(time.Second), why.summary())
}

// Rollout is the last commit that was built, and how far it got.
type Rollout struct {
	Commit     string      `json:"commit"`
	Version    string      `json:"version,omitempty"`
	Phase      string      `json:"phase"`
	Error      string      `json:"error,omitempty"`
	StartedAt  time.Time   `json:"startedAt"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
	Nodes      []NodeState `json:"nodes,omitempty"`
	// PullRequests and Commits are what was merged since the last commit that reached every node.
	PullRequests []protocol.RolloutPullRequest `json:"pullRequests,omitempty"`
	Commits      int                           `json:"commits,omitempty"`
	// Trial is the node that got the build alone. A state of a version that did not keep it has none, so nothing is proven there.
	Trial *Trial `json:"trial,omitempty"`
	// Told is what was reported last about the rollout as a whole (see tellWaiting).
	Told string `json:"told,omitempty"`
}

// Trial says which node runs a build before all others, and whether it passed the watch there.
type Trial struct {
	Node    string `json:"node"`
	Version string `json:"version"`
	Passed  bool   `json:"passed,omitempty"`
}

// passed reports whether a node proved the build of version.
func (t *Trial) passed(version string) bool { return t != nil && t.Passed && t.Version == version }

// reached reports whether all nodes that take the build of a finished rollout have it. One that keeps a higher version need not have the commit, because a release can be built from an older one.
func (ro *Rollout) reached() bool {
	return !slices.ContainsFunc(ro.Nodes, func(n NodeState) bool { return n.Outcome == Current && n.Version != ro.Version })
}

// unfinished reports whether the build is not ready for the nodes yet.
func (ro *Rollout) unfinished() bool {
	return ro.Phase == PhaseBuilding || ro.Phase == PhaseUploading || ro.Phase == PhaseCanary
}

// NodeState is the last result of a node.
type NodeState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ServerID identifies the daemon to a control center, if it is known.
	ServerID string `json:"serverId,omitempty"`
	// Hostname is set for this computer, which Name calls so.
	Hostname string    `json:"hostname,omitempty"`
	At       time.Time `json:"at"`
	Result
}

// Runner watches a branch. The functions are those of a Source and of Nodes.
type Runner struct {
	Dir   string
	Head  func(ctx context.Context) (string, error)
	Fetch func(ctx context.Context) error
	Build func(ctx context.Context, commit string) (Build, error)
	// Before reports whether the history of one fetched commit has another. It may be nil, for a branch that only grows.
	Before func(ctx context.Context, older, newer string) (bool, error)
	// Room returns why the build of a commit has to wait, and may be nil. A watch goes on with everything else meanwhile.
	Room func(ctx context.Context, commit string) error
	// CanPrepare reports whether the host has enough headroom to speculatively build the next merge while rolling out the current one. Nil defaults to true.
	CanPrepare func(ctx context.Context) bool
	Nodes      func(ctx context.Context) ([]Node, error)
	// Target gets each build before the first node does. A Promoter gets it as a canary, and the nodes get it once Accept passed it and it is a release. It is nil when builds only go to the nodes, over SSH.
	Target Target
	// Accept tries a canary on a new cloud host and tells note how far it is (see the function Accept). Without it no canary becomes a release.
	Accept func(ctx context.Context, b Build, note func(Acceptance)) Acceptance
	Log    func(format string, args ...any)
	// Changes lists what was merged between two commits (see Source.Changes), and Repository names the GitHub repository they are in. Tell reports an event (see package rolloutlog). All may be empty.
	Changes    func(ctx context.Context, from, to string) ([]protocol.RolloutPullRequest, int, error)
	Repository string
	Tell       func(eventType string, r protocol.HookRollout)
	// Version is that of this program, for State.Watch. Renewal lets a watch go on in a newer one, and may be nil.
	Version string
	Renewal *Renewal
	// Poll is how often the branch is looked at. Quiet and Limit are the debounce (see Pending). Retry is how soon waiting nodes and retryable builds are tried again, BuildRetryMax caps exponential backoff for retryable builds (default 10m), and Check is how often all nodes are checked after a rollout.
	Poll, Quiet, Limit, Retry, BuildRetryMax, Check time.Duration

	state State
	// next is when the nodes are looked at again.
	next time.Time
	// uploadAt is when an upload that failed is tried again.
	uploadAt time.Time
	// ahead are the nodes that the pass over all nodes did not get to yet.
	ahead []Node
	// unproven is the version of which was logged that no node has proven it.
	unproven string
	// watching is set in a watch, which builds the next version while the nodes get this one. prepared is how that build went, and seenPending keeps what buildNext saw so the wait cap does not reset when roll finishes.
	watching    bool
	prepared    *preparedBuild
	seenPending *Pending
	// waitsFor is what the pending commit was last logged to wait for (see waitKind), or empty.
	waitsFor string
	// rebuilds counts the tries in a row to build the last rollout again that failed for a reason that may pass (see resume).
	rebuilds int
}

type preparedBuild struct {
	commit string
	build  Build
	err    error
	// earlier says that another watch prepared it, and that build is empty: Build has it when it is still there and fits the target of this watch.
	earlier bool
}

type preparedNext struct {
	build   *preparedBuild
	pending *Pending
}

func statePath(dir string) string   { return filepath.Join(dir, "state.json") }
func requestPath(dir string) string { return filepath.Join(dir, "request") }

// LoadState reads the state in dir, which is empty before the first watch.
func LoadState(dir string) (State, error) {
	var st State
	data, err := os.ReadFile(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := jsonv2.Unmarshal(data, &st, rolloutJSONUnmarshalOpts); err != nil {
		return st, fmt.Errorf("%s: %w", statePath(dir), err)
	}
	return st, nil
}

// Request asks the watch that runs in dir to roll out the newest commit without waiting, also when it failed before.
func Request(dir string) error { return os.WriteFile(requestPath(dir), nil, 0o600) }

// Lock keeps a second rollout out of dir. It fails with config.ErrDaemonRunning while one runs.
func Lock(dir string) (*config.InstanceLock, error) {
	mgr, err := config.Open(filepath.Join(dir, "lock"))
	if err != nil {
		return nil, err
	}
	return mgr.AcquireLock()
}

func (r *Runner) save() error {
	// One that failed is left out, so the next watch builds it again.
	r.state.Prepared = ""
	if p := r.prepared; p != nil && p.err == nil {
		r.state.Prepared = p.commit
	}
	return devrelease.WriteJSON(statePath(r.Dir), r.state)
}

// keep saves what a watch goes on without when that fails.
func (r *Runner) keep() {
	if err := r.save(); err != nil {
		r.Log("%v", err)
	}
}

// Watch rolls out what is merged from now on, until ctx ends. Merges since the last watch count too. Between two steps, where nothing is built, published, tried or rolled out, it can go on in a newer build of this program (see Renewal).
func (r *Runner) Watch(ctx context.Context) error {
	var err error
	if r.state, err = LoadState(r.Dir); err != nil {
		return err
	}
	r.watching = true
	if commit := r.state.Prepared; commit != "" {
		r.prepared = &preparedBuild{commit: commit, earlier: true}
	}
	r.state.Watch = &WatchState{Version: r.Version, StartedAt: time.Now()}
	r.keep()
	defer func() {
		r.state.Watch = nil
		r.keep()
	}()
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := r.step(ctx); err != nil && ctx.Err() == nil {
			r.Log("%v", err)
		}
		if err := r.Renewal.look(ctx, r.state.Watch.StartedAt); err != nil {
			r.Log("%v", err)
			r.state.Watch.Refused = err.Error()
			r.keep()
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return nil
}

// Now rolls out the newest commit once and returns how it went.
func (r *Runner) Now(ctx context.Context) (Rollout, error) {
	var err error
	if r.state, err = LoadState(r.Dir); err != nil {
		return Rollout{}, err
	}
	r.state.Watch = nil
	if r.state.Head, err = r.Head(ctx); err != nil {
		return Rollout{}, err
	}
	now := time.Now()
	r.state.Pending = &Pending{Commit: r.state.Head, Since: now, Changed: now}
	if err := r.start(ctx, r.state.Pending.Commit); err != nil {
		return Rollout{}, err
	}
	return *r.state.Rollout, nil
}

// step looks at the branch once and does what is due.
func (r *Runner) step(ctx context.Context) error {
	head, err := r.Head(ctx)
	if err == nil {
		err = r.observe(head)
	}
	if err != nil {
		// The nodes do not depend on the remote.
		err = fmt.Errorf("look at the branch: %w", err)
	}
	if p := r.state.Pending; p != nil {
		if time.Now().Before(r.uploadAt) {
			return err
		}
		if p.RetryAt != nil && time.Now().Before(*p.RetryAt) {
			// Waiting on retry backoff for this pending commit; still let a previously built rollout finish reaching waiting nodes.
			if ro := r.state.Rollout; ro == nil || ro.unfinished() || (ro.Phase == PhaseWaiting && ro.Version == "" && ro.Commit == p.Commit) {
				return err
			}
		} else {
			next := p.Commit
			if r.preparedFirst(ctx, next) {
				next = r.prepared.commit
			} else if !p.due(time.Now(), r.Quiet, r.Limit) {
				return err
			}
			if r.hasRoom(ctx, next) {
				// Nodes that still wait for the last build skip it.
				return errors.Join(err, r.start(ctx, next))
			}
			// That can take long, so the nodes get the last build meanwhile. One that was not finished is not for them.
			if ro := r.state.Rollout; ro == nil || ro.unfinished() || (ro.Phase == PhaseWaiting && ro.Version == "" && ro.Commit == p.Commit) {
				return err
			}
		}
	}
	ro := r.state.Rollout
	if ro == nil || ro.Phase == PhaseFailed || (ro.Phase == PhaseWaiting && ro.Version == "" && r.state.Pending != nil && r.state.Pending.Commit == ro.Commit) || time.Now().Before(r.next) {
		return err
	}
	// Its build can be gone. With a pending commit, that one is what the log tells about.
	if r.state.Pending == nil && !r.hasRoom(ctx, ro.Commit) || r.state.Pending != nil && r.room(ctx, ro.Commit) != nil {
		return err
	}
	return errors.Join(err, r.resume(ctx))
}

// hasRoom reports whether commit, the pending or the prepared one, can be built now, and says once that it waits (and again if the reason changes) and once that it goes on.
func (r *Runner) hasRoom(ctx context.Context, commit string) bool {
	var err error
	if r.prepared == nil || r.prepared.commit != commit || r.prepared.earlier {
		err = r.room(ctx, commit)
	}
	if err != nil {
		p := r.state.Pending
		changed := waitKind(err) != r.waitsFor
		if changed {
			r.Log("%s waits: %v", short(commit), err)
		}
		if changed || p != nil && p.Commit == commit && p.WaitReason == "" {
			r.keepWaiting(commit, err)
		}
		return false
	}
	if r.waitsFor != "" {
		r.Log("%s waits no longer", short(commit))
		r.waitsFor = ""
	}
	if p := r.state.Pending; p != nil && p.Commit == commit && p.WaitReason != "" {
		p.WaitReason = ""
		_ = r.save()
	}
	return true
}

// keepWaiting notes why the build of commit has to wait.
func (r *Runner) keepWaiting(commit string, why error) {
	r.waitsFor = waitKind(why)
	if p := r.state.Pending; p != nil && p.Commit == commit && p.WaitReason != why.Error() {
		p.WaitReason = why.Error()
		_ = r.save()
	}
}

func (r *Runner) room(ctx context.Context, commit string) error {
	if r.Room == nil {
		return nil
	}
	return r.Room(ctx, commit)
}

// observe notes the newest commit of the branch and a request to roll it out now.
func (r *Runner) observe(head string) error {
	now := time.Now()
	requested := os.Remove(requestPath(r.Dir)) == nil
	seen := r.seenPending
	r.seenPending = nil
	switch {
	case requested:
		since := now
		if r.Limit > 0 {
			since = now.Add(-r.Limit)
		}
		r.state.Pending = &Pending{Commit: head, Since: since, Changed: now}
		r.uploadAt = time.Time{}
	case r.state.Head == head:
		return nil
	case r.state.Head == "":
		r.Log("watching from %s on", short(head))
	case r.state.Rollout != nil && r.state.Rollout.Commit == head:
		// The branch was set back to what runs already.
		r.state.Pending = nil
	case r.state.Pending == nil:
		p := &Pending{Commit: head, Since: now, Changed: now}
		if r.prepared != nil && r.prepared.commit == head {
			// Already debounced and built during the last rollout; do not wait a second time.
			if r.Limit > 0 {
				p.Since = now.Add(-r.Limit)
			}
		} else if seen != nil {
			p.Since = seen.Since
			if seen.Commit == head {
				p.Changed = seen.Changed
			}
		}
		r.state.Pending = p
		if p.due(now, r.Quiet, r.Limit) {
			r.Log("%s was merged", short(head))
		} else {
			r.Log("%s was merged; waiting for more", short(head))
		}
	default:
		r.state.Pending.Commit, r.state.Pending.Changed = head, now
		r.state.Pending.WaitReason, r.state.Pending.RetryAt, r.state.Pending.Retries = "", nil, 0
		if seen != nil && seen.Commit == head {
			r.state.Pending.Changed = seen.Changed
		}
		if r.state.Pending.due(now, r.Quiet, r.Limit) {
			r.Log("%s was merged too", short(head))
		} else {
			r.Log("%s was merged too; waiting for more", short(head))
		}
	}
	r.state.Head = head
	// What failed for the last commit does not hold up the next one.
	r.uploadAt = time.Time{}
	return r.save()
}

// preparedFirst reports whether the build that was prepared during the last rollout goes out before pending, which was merged after it. Otherwise merges that keep coming would throw away one build after the other, each with minutes of checks. pending stays, and is built while the nodes get the prepared one.
func (r *Runner) preparedFirst(ctx context.Context, pending string) bool {
	next, last := r.prepared, r.state.Rollout
	if next == nil || next.err != nil || next.commit == pending || last == nil {
		return false
	}
	if r.Before == nil {
		return true
	}
	// The branch can have been set back, so that it no longer has the commit.
	if err := r.Fetch(ctx); err != nil {
		return false
	}
	for _, pair := range [][2]string{{last.Commit, next.commit}, {next.commit, pending}} {
		ok, err := r.Before(ctx, pair[0], pair[1])
		if err != nil {
			return false
		}
		if !ok {
			r.prepared = nil
			return false
		}
	}
	return true
}

// built notes that commit needs no build any more. A newer one stays pending.
func (r *Runner) built(commit string) {
	if p := r.state.Pending; p != nil && p.Commit == commit {
		r.state.Pending = nil
	}
}

// start builds commit and rolls it out. It is the pending one or was prepared before that (see preparedFirst). The commit stays pending until it is built and uploaded, so that a restart does not lose it.
func (r *Runner) start(ctx context.Context, commit string) error {
	if err := r.Fetch(ctx); err != nil {
		return fmt.Errorf("fetch %s: %w", short(commit), err)
	}
	ro := &Rollout{Commit: commit, Phase: PhaseBuilding, StartedAt: time.Now()}
	last := r.state.Rollout
	if last != nil && last.Phase == PhaseDone && last.reached() {
		// The state may be from a version that did not keep it.
		r.state.Live = last.Commit
	}
	// An upload or transient check retry, or a watch stopped while building, goes on with what was reported.
	again := last != nil && last.Commit == commit && (last.unfinished() || (last.Phase == PhaseWaiting && last.Version == ""))
	if again {
		ro.StartedAt, ro.Told = last.StartedAt, last.Told
	}
	if p := r.state.Pending; p != nil && p.Commit == commit {
		p.RetryAt = nil
		p.WaitReason = ""
	}
	r.brings(ctx, ro)
	r.state.Rollout, r.rebuilds = ro, 0
	if err := r.save(); err != nil {
		return err
	}
	if !again {
		r.tell(protocol.HookRolloutBuildStarted, ro, nil)
	}
	var build Build
	var err error
	if p := r.prepared; p != nil && p.commit == commit && !p.earlier {
		if next := r.state.Pending; next.Commit != commit {
			r.Log("%s was built during the last rollout and goes out before %s", short(commit), short(next.Commit))
		} else {
			r.Log("%s was built during the last rollout", short(commit))
		}
		build, err = p.build, p.err
	} else {
		r.Log("building %s", short(commit))
		build, err = r.Build(ctx, commit)
		// Only a watch comes back to the commit.
		for !r.watching && noRoom(err) && ctx.Err() == nil {
			build, err = r.Build(ctx, commit)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.prepared = nil
	if noRoom(err) {
		// The commit stays pending, or gives way to a newer one.
		r.keepWaiting(commit, err)
		return nil
	}
	if err != nil {
		if rerr, ok := asRetryableBuild(err); ok && r.watching {
			p := r.state.Pending
			if p == nil {
				now := time.Now()
				p = &Pending{Commit: commit, Since: now, Changed: now}
				r.state.Pending = p
			} else if p.Commit != commit {
				ro.Phase, ro.Error = PhaseWaiting, "build: "+err.Error()
				r.Log("the rollout build of %s failed transiently and yields to newer %s: %s", short(commit), short(p.Commit), rerr.summary())
				return r.save()
			}
			p.Retries++
			if rerr.allows(p.Retries) {
				delay := r.buildRetryDelay(p.Retries)
				p.retryIn(delay, rerr)
				ro.Phase, ro.Error = PhaseWaiting, "build: "+err.Error()
				r.Log("the rollout build of %s failed transiently and will retry in %s (attempt %d): %s", short(commit), delay.Round(time.Second), p.Retries, rerr.summary())
				// The other tries differ only in their number and in the load that the host had.
				if p.Retries == 1 || !again {
					r.tellWaiting(ro, p.WaitReason)
				}
				return r.save()
			}
		}
		r.built(commit)
		return r.fail(ro, protocol.HookRolloutBuildFailed, "build: "+err.Error(), nil)
	}
	ro.Version = build.Version
	if _, last := r.Target.(Promoter); r.Target != nil && !last {
		if err := r.upload(ctx, build); err != nil {
			return err
		}
	}
	if ok, err := r.release(ctx, build); !ok {
		if err == nil {
			r.built(commit)
			err = r.save()
		}
		return err
	}
	r.built(commit)
	ro.Phase = PhaseRolling
	r.Log("rolling out %s (%s)", build.Version, short(commit))
	return r.roll(ctx, build)
}

// upload brings the build to the target. A failure says nothing about the build, so it is tried again.
func (r *Runner) upload(ctx context.Context, build Build) error {
	ro := r.state.Rollout
	ro.Phase = PhaseUploading
	if err := r.save(); err != nil {
		return err
	}
	r.Log("uploading %s to %s", build.Version, r.Target)
	uctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	if err := r.Target.Upload(uctx, build); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.uploadAt = time.Now().Add(r.Retry)
		ro.Error = fmt.Sprintf("upload to %s: %v", r.Target, err)
		r.tellWaiting(ro, fmt.Sprintf("the upload to %s failed and is tried again", r.Target))
		return errors.Join(errors.New(ro.Error), r.save())
	}
	if err := r.Target.Prune(uctx, build); err != nil && ctx.Err() == nil {
		r.Log("old builds could not be removed from %s: %v", r.Target, err)
	}
	return nil
}

// resume goes on with the last rollout: nodes that were busy or out of reach get it, and nodes that lost it, for example by a restart of the computer, get it again.
func (r *Runner) resume(ctx context.Context) error {
	build, err := r.Build(ctx, r.state.Rollout.Commit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if noRoom(err) {
		r.waitsFor = waitKind(err)
		return nil
	}
	if err != nil {
		ro := r.state.Rollout
		// The nodes that still wait for the build would not get it any more.
		if rerr, ok := asRetryableBuild(err); ok {
			if r.rebuilds++; rerr.allows(r.rebuilds) {
				delay := r.buildRetryDelay(r.rebuilds)
				r.next, ro.Error = time.Now().Add(delay), "build: "+err.Error()
				r.Log("building %s again failed transiently and will retry in %s (attempt %d): %s", short(ro.Commit), delay.Round(time.Second), r.rebuilds, rerr.summary())
				return r.save()
			}
		}
		return r.fail(ro, protocol.HookRolloutBuildFailed, "build: "+err.Error(), nil)
	}
	r.rebuilds = 0
	r.state.Rollout.Version = build.Version
	if ok, err := r.release(ctx, build); !ok {
		return err
	}
	return r.roll(ctx, build)
}

// fail ends the rollout and reports it as event. node is the one that failed, or nil when no node had a part in it.
func (r *Runner) fail(ro *Rollout, event, why string, node *NodeState) error {
	now := time.Now()
	ro.Phase, ro.Error, ro.FinishedAt = PhaseFailed, why, &now
	r.Log("the rollout of %s failed and is not tried again before the next merge or `kaji rollout now`: %s", short(ro.Commit), why)
	r.tell(event, ro, func(ev *protocol.HookRollout) {
		ev.Error = strings.TrimPrefix(why, "build: ")
		if node != nil {
			h := node.host(ro.Version)
			ev.Host, ev.Error = &h, node.Detail
		}
	})
	return r.save()
}

// roll offers the build to the nodes (see offer) and notes how it went. A node that it fails on ends the rollout.
func (r *Runner) roll(ctx context.Context, build Build) error {
	ro := r.state.Rollout
	if err := r.save(); err != nil {
		return err
	}
	nodes, err := r.Nodes(ctx)
	if err != nil {
		r.next = time.Now().Add(r.Retry)
		ro.Phase, ro.Error = PhaseWaiting, "list the nodes: "+err.Error()
		r.tellWaiting(ro, "the hosts could not be listed")
		return errors.Join(errors.New(ro.Error), r.save())
	}
	before := make(map[string]NodeState, len(ro.Nodes))
	for _, n := range ro.Nodes {
		before[n.ID] = n
	}
	ro.Error, ro.Nodes = "", nil
	if len(nodes) > 0 && newerRelease(build.Version, r.state.Newest) {
		r.state.Newest = build.Version
		if err := r.save(); err != nil {
			return err
		}
	}
	if r.watching {
		// The version of this build is saved as used by now, and the next one is numbered after it.
		defer r.prepareNext(ctx, build.Commit)()
	}
	waiting := false
	defer func() { r.ahead = nil }()
	results, tried, err := r.offer(ctx, build, nodes, before)
	if err = errors.Join(err, ctx.Err()); err != nil {
		for _, n := range nodes {
			if old, ok := before[n.ID()]; ok {
				ro.Nodes = append(ro.Nodes, old)
			}
		}
		return errors.Join(err, r.save())
	}
	var failed *NodeState
	for j, n := range nodes {
		if !tried[j] {
			continue
		}
		// What is told about n names the nodes that come after it as well.
		r.ahead = nodes[j+1:]
		old := before[n.ID()]
		res := results[j]
		now := NodeState{ID: n.ID(), Name: n.Name(), ServerID: serverIDOf(n), Hostname: hostnameOf(n), At: time.Now(), Result: res}
		if res.Outcome == Current && old.Outcome == Rolled {
			now.Result, now.At = old.Result, old.At
		}
		if now.Result != old.Result {
			r.Log("%s: %s", now.Name, Describe(now.Result))
		}
		ro.Nodes = append(ro.Nodes, now)
		if res.Outcome == Rolled || old.Outcome == Waiting && res.Outcome == Current && res.Version == build.Version {
			r.tellNode(ro, now)
		}
		if res.Outcome == Failed && failed == nil {
			failed = &now
		}
		waiting = waiting || res.Outcome == Waiting
	}
	if failed != nil {
		return r.fail(ro, protocol.HookRolloutFailed, failed.Name+": "+failed.Detail, failed)
	}
	if err := r.save(); err != nil {
		return err
	}
	if len(nodes) > 0 && !ro.Trial.passed(build.Version) && r.unproven != build.Version {
		r.unproven = build.Version
		r.Log("no computer has run %s and passed its watch yet, so it goes to one at a time", build.Version)
	}
	if waiting {
		r.next = time.Now().Add(r.Retry)
		ro.Phase = PhaseWaiting
		r.tellWaiting(ro, "")
		return r.save()
	}
	r.next = time.Now().Add(r.Check)
	if ro.Phase != PhaseDone {
		now := time.Now()
		ro.Phase, ro.FinishedAt = PhaseDone, &now
		r.Log("the rollout of %s is done", build.Version)
	}
	if ro.reached() {
		r.state.Live = ro.Commit
	}
	if ro.Told != toldDone {
		ro.Told = toldDone
		r.tell(protocol.HookRolloutDone, ro, nil)
	}
	return r.save()
}

// offer brings the build to one node after the other until it ran on one that was watched and stayed healthy, and then to all others at once. A node that is busy, out of reach, or takes no builds says nothing about the build, so the next one takes its place. A failure before that ends it, so a build that is bad everywhere reaches one node only. tried says which nodes were asked.
//
// The node that is watched is kept in the state, so that a service that starts again goes on with it instead of taking the running build for a proven one.
func (r *Runner) offer(ctx context.Context, build Build, nodes []Node, before map[string]NodeState) (results []Result, tried []bool, err error) {
	ro := r.state.Rollout
	results, tried = make([]Result, len(nodes)), make([]bool, len(nodes))
	ask := func(i int, watch bool) {
		_, asked := before[nodes[i].ID()]
		results[i], tried[i] = nodes[i].Roll(ctx, build, !asked, watch), true
	}
	order := make([]int, 0, len(nodes))
	for i, n := range nodes {
		if ro.Trial != nil && ro.Trial.Version == build.Version && ro.Trial.Node == n.ID() {
			order = slices.Insert(order, 0, i)
		} else {
			order = append(order, i)
		}
	}
	for _, i := range order {
		if ro.Trial.passed(build.Version) {
			break
		}
		ro.Trial = &Trial{Node: nodes[i].ID(), Version: build.Version}
		if err := r.save(); err != nil {
			return results, tried, err
		}
		ask(i, true)
		if res := results[i]; res.Outcome == Failed || ctx.Err() != nil {
			return results, tried, nil
		} else if res.Outcome == Rolled || res.Outcome == Current && res.Version == build.Version {
			ro.Trial.Passed = true
			if err := r.save(); err != nil {
				return results, tried, err
			}
		} else {
			ro.Trial = nil
		}
	}
	var workers sync.WaitGroup
	for i := range nodes {
		if !tried[i] {
			workers.Go(func() { ask(i, false) })
		}
	}
	workers.Wait()
	return results, tried, nil
}

// prepareNext builds what is merged while the nodes get current, once due. The caller calls the function it returns when the nodes have their build: that waits for a build that is under way, as the next rollout needs it in the same directory, and keeps how it went in r.prepared alongside any pending merge timing seen while rolling.
func (r *Runner) prepareNext(ctx context.Context, current string) func() {
	watch, stop := context.WithCancel(ctx)
	done := make(chan preparedNext, 1)
	// What was merged before this rollout began does not wait anew.
	var next *Pending
	if p := r.state.Pending; p != nil {
		next = new(*p)
	}
	go func() { done <- r.buildNext(ctx, watch, current, next) }()
	return func() {
		stop()
		res := <-done
		if res.build != nil {
			r.prepared = res.build
			r.keep()
		}
		r.seenPending = res.pending
		if p := res.pending; p != nil && p.Retries > 0 {
			// Its tries count and the wait after them goes on, also in the watch that takes over from this one.
			r.state.Head, r.state.Pending = p.Commit, p
			r.keep()
		}
	}
}

// buildNext waits until merges are due and builds the newest commit. next is the one that is pending already, or nil. That one, or what takes its place, is late already: it needs only what a build needs that starts by itself, as a slow node would hold it up otherwise. What is merged later is built ahead of its time, for which the host needs headroom as well (see CanPrepare). It runs beside a rollout and leaves the state of r alone, returning any finished build and any pending commit timing it observed before watch ended.
func (r *Runner) buildNext(ctx, watch context.Context, current string, next *Pending) preparedNext {
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	late := next != nil
	for {
		if watch.Err() != nil {
			return preparedNext{pending: next}
		}
		if head, err := r.Head(watch); err == nil && head != current {
			now := time.Now()
			switch {
			case next == nil:
				next = &Pending{Commit: head, Since: now, Changed: now}
			case next.Commit != head:
				next.Commit, next.Changed = head, now
				next.WaitReason, next.RetryAt, next.Retries = "", nil, 0
			}
			backsOff := next.RetryAt != nil && now.Before(*next.RetryAt)
			if next.due(now, r.Quiet, r.Limit) && !backsOff && (late || r.canPrepare(watch)) && r.room(watch, head) == nil {
				if err := r.Fetch(watch); err == nil {
					build, err := r.Build(ctx, head)
					if ctx.Err() != nil {
						return preparedNext{}
					}
					if !noRoom(err) {
						rerr, retryable := asRetryableBuild(err)
						if retryable {
							next.Retries++
						}
						if !retryable || !rerr.allows(next.Retries) {
							next.RetryAt = nil
							return preparedNext{build: &preparedBuild{commit: head, build: build, err: err}, pending: next}
						}
						delay := r.buildRetryDelay(next.Retries)
						next.retryIn(delay, rerr)
						r.Log("building %s beside the rollout failed transiently and will retry in %s (attempt %d): %s", short(head), delay.Round(time.Second), next.Retries, rerr.summary())
						// Most likely the load made it fail, so the next try waits for headroom.
						late = false
					}
				}
			}
		}
		select {
		case <-watch.Done():
			return preparedNext{pending: next}
		case <-tick.C:
		}
	}
}

// Describe says in a few words what happened to a node.
func Describe(r Result) string {
	text := string(r.Outcome)
	switch {
	case r.Outcome == Rolled:
		text += " from " + r.From + " to " + r.Version
	case r.Version != "":
		text += ", runs " + r.Version
	}
	if r.Detail != "" {
		text += " (" + r.Detail + ")"
	}
	return text
}

func (r *Runner) buildRetryDelay(attempt int) time.Duration {
	base := r.Retry
	if base <= 0 {
		base = time.Minute
	}
	capDelay := r.BuildRetryMax
	if capDelay <= 0 {
		capDelay = 10 * time.Minute
	}
	if base > capDelay {
		return base
	}
	shift := max(0, min(attempt-1, 4))
	d := base << shift
	if d > capDelay || d <= 0 {
		return capDelay
	}
	return d
}

func (r *Runner) canPrepare(ctx context.Context) bool {
	if r.CanPrepare == nil {
		return true
	}
	return r.CanPrepare(ctx)
}

func short(commit string) string { return commit[:min(len(commit), 8)] }
