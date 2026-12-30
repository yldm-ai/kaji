//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Repo marks the selection of a development build that a rollout installed (see devrelease.DaemonTarget.Repo). It does not update itself to releases.
const Repo = "kaji-rollout"

// repoOf returns the mark for a build of version. A release is marked like one that the daemon downloaded, so the node goes on updating itself.
func repoOf(version string) string {
	if backendrelease.Version("v"+version) != "" {
		return backendrelease.Repository
	}
	return Repo
}

// Outcome says what a rollout did to a node.
type Outcome string

const (
	// Rolled means that the build took over and stayed healthy.
	Rolled Outcome = "rolled"
	// Current means that the node already ran the build, or a newer one.
	Current Outcome = "current"
	// Skipped means that the node cannot take the build, which Detail explains.
	Skipped Outcome = "skipped"
	// Waiting means that the node is busy or out of reach. It is tried again.
	Waiting Outcome = "waiting"
	// Failed means that the build does not work on the node, which runs its previous version again.
	Failed Outcome = "failed"
)

// Result is the outcome for one node.
type Result struct {
	Outcome Outcome `json:"outcome"`
	// From is the version that ran before, and Version the one that runs now, if known.
	From    string `json:"from,omitempty"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ApplyOptions names a build that is on this computer and the home whose daemon it replaces.
type ApplyOptions struct {
	Home, Binary, Version, SHA256, Commit string
	// Soak is how long the new daemon has to stay healthy before the node counts as rolled.
	Soak time.Duration
	// ReplacePinned also replaces a build that was selected by hand with `kaji daemon swap`.
	ReplacePinned bool
	// Retry offers a build again that already failed on this computer.
	Retry bool
	// Watch also watches a daemon that runs the build already, because whoever watched it before did not see the end.
	Watch bool
}

// appManaged is why a daemon that the Kaji app started gets no build: the app brings its own, and replacing it from here would restart the app's daemon under its user.
const appManaged = "the Kaji app on that computer updates this daemon; update the app there"

// Apply offers a build to the daemon of this computer, which replaces itself by it and goes back when it does not come up. Apply then watches its health, and ends it when it stops answering, after which the previous build starts.
func Apply(ctx context.Context, o ApplyOptions) Result {
	home, err := config.ResolveHomeDir(o.Home)
	if err != nil {
		return Result{Outcome: Failed, Detail: err.Error()}
	}
	inst, ok, err := control.Find(home)
	switch {
	case err != nil:
		return Result{Outcome: Waiting, Detail: err.Error()}
	case !ok:
		return Result{Outcome: Skipped, Detail: "no daemon is running"}
	case inst.DesktopManaged:
		return Result{Outcome: Skipped, Version: inst.Version, Detail: appManaged}
	case !inst.Healthy:
		return Result{Outcome: Waiting, Version: inst.Version, Detail: "the daemon does not answer"}
	}
	from := inst.Version
	if sum, err := devrelease.Digest(o.Binary); err != nil || sum != o.SHA256 {
		return Result{Outcome: Failed, Version: from, Detail: errors.Join(errors.New("the delivered build is damaged"), err).Error()}
	}
	if inst.BuildSHA256 == o.SHA256 {
		if !o.Watch {
			return Result{Outcome: Current, Version: from}
		}
		if err := soak(ctx, home, inst, o); err != nil {
			if ctx.Err() == nil {
				err = goBack(ctx, home, inst, o, err)
			}
			return Result{Outcome: Failed, From: from, Version: runningVersion(home), Detail: err.Error()}
		}
		return Result{Outcome: Current, Version: o.Version}
	}
	st, err := versions(ctx, home, inst)
	if err != nil {
		return Result{Outcome: Waiting, Version: from, Detail: err.Error()}
	}
	if st.Managed {
		return Result{Outcome: Skipped, Version: from, Detail: "this daemon cannot replace itself"}
	}
	if why := gaveUp(st.Rollout, o.Version); why != "" && !o.Retry {
		return Result{Outcome: Failed, Version: from, Detail: why}
	}
	if backendrelease.Downgrade(from, o.Version) {
		return Result{Outcome: Current, Version: from, Detail: "a newer version runs"}
	}
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return Result{Outcome: Failed, Version: from, Detail: err.Error()}
	}
	if t := sel.Current; !o.ReplacePinned && t.Binary != "" && t.Version == from && t.Repo != Repo && t.Repo != backendrelease.Repository {
		return Result{Outcome: Skipped, Version: from, Detail: "the daemon is pinned to a build selected by hand (--replace-pinned replaces it)"}
	}

	err = selfupdate.Offer(home, devrelease.DaemonTarget{Binary: o.Binary, SHA256: o.SHA256, Revision: o.Commit, Version: o.Version, Repo: repoOf(o.Version)})
	if err == nil {
		err = deploy(ctx, home, inst)
	}
	if err != nil {
		return Result{Outcome: Waiting, Version: from, Detail: err.Error()}
	}
	r, err := outcome(ctx, home, inst, st.Rollout, o)
	switch {
	case errors.Is(err, errEnded), errors.Is(err, errHangs):
		return Result{Outcome: Failed, From: from, Detail: goBack(ctx, home, inst, o, err).Error(), Version: runningVersion(home)}
	case err != nil:
		return Result{Outcome: Waiting, From: from, Version: runningVersion(home), Detail: err.Error()}
	case r.State == protocol.RolloutWaiting:
		return Result{Outcome: Waiting, Version: from, Detail: r.Error}
	case r.State == protocol.RolloutFailed:
		return Result{Outcome: Failed, From: from, Version: runningVersion(home), Detail: r.Error}
	}
	if err := soak(ctx, home, inst, o); err != nil {
		if ctx.Err() == nil {
			err = goBack(ctx, home, inst, o, err)
		}
		return Result{Outcome: Failed, From: from, Version: runningVersion(home), Detail: err.Error()}
	}
	return Result{Outcome: Rolled, From: from, Version: o.Version}
}

const (
	// takeoverTimeout covers the rehearsal and the start with a large database.
	takeoverTimeout = 5 * time.Minute
	// returnTimeout covers the pause that launchd makes before it starts a service again.
	returnTimeout = 90 * time.Second
)

func versions(ctx context.Context, home string, inst control.Instance) (st protocol.DaemonVersions, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cl, err := devrelease.Connect(ctx, home, inst)
	if err != nil {
		return st, err
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.DaemonVersion {
		return st, fmt.Errorf("the daemon %s still runs behind a load balancer and cannot replace itself; install this build by hand once", inst.Version)
	}
	return cl.DaemonVersions(ctx)
}

func deploy(ctx context.Context, home string, inst control.Instance) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl, err := devrelease.Connect(ctx, home, inst)
	if err != nil {
		return err
	}
	defer cl.Close()
	return cl.DaemonVersionAction(ctx, protocol.DaemonDeploy)
}

// errEnded means that the new daemon ended and that nothing starts one again by itself.
var errEnded = errors.New("the new daemon crashed")

// errHangs means that the new daemon runs and does not answer.
var errHangs = errors.New("the new daemon stopped answering")

// answerTimeout is how long a new daemon has, beyond the time it is watched, to say that it took over.
const answerTimeout = 10 * time.Second

// busyTimeout is how long the last health check of a new daemon waits for its answer.
const busyTimeout = 30 * time.Second

// outcome waits until the replacement of the daemon inst that started after before has ended, across the change of daemons.
func outcome(ctx context.Context, home string, inst control.Instance, before *protocol.DaemonRollout, o ApplyOptions) (protocol.DaemonRollout, error) {
	ctx, cancel := context.WithTimeout(ctx, takeoverTimeout)
	defer cancel()
	var tookOver time.Time
	for {
		now, ok, err := control.Find(home)
		if err == nil && !ok && !inst.ServiceManaged {
			return protocol.DaemonRollout{}, errEnded
		}
		if err == nil && ok && now.Healthy {
			if st, err := versions(ctx, home, now); err == nil && st.Rollout != nil && st.Rollout.To == o.Version && st.Rollout.State != protocol.RolloutRunning && (before == nil || !before.StartedAt.Equal(st.Rollout.StartedAt)) {
				return *st.Rollout, nil
			}
		}
		if err == nil && ok && now.Version == o.Version {
			if tookOver.IsZero() {
				tookOver = time.Now()
			}
			if time.Since(tookOver) > o.Soak+answerTimeout {
				return protocol.DaemonRollout{}, errHangs
			}
		}
		select {
		case <-ctx.Done():
			return protocol.DaemonRollout{}, fmt.Errorf("the daemon did not say what became of %s: %w", o.Version, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// errWentBack is returned by soak when the previous version is already back.
var errWentBack = errors.New("the daemon went back to the previous version")

// gaveUp says why version is known to fail here, or "".
func gaveUp(r *protocol.DaemonRollout, version string) string {
	if r == nil || r.To != version || r.State != protocol.RolloutFailed {
		return ""
	}
	return fmt.Sprintf("%s: %s", errWentBack, r.Error)
}

// soak watches the daemon that replaced before for o.Soak. A daemon that misses a check has until the end to answer again, and then busyTimeout.
func soak(ctx context.Context, home string, before control.Instance, o ApplyOptions) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for end := time.Now().Add(o.Soak); ; {
		inst, ok, err := control.Find(home)
		if err == nil && !ok && !before.ServiceManaged {
			return errEnded
		}
		healthy := err == nil && ok && inst.Healthy
		if healthy && inst.Version != o.Version {
			if why := gaveUp(selfupdate.LoadRecord(home).Rollout, o.Version); why != "" {
				return errors.New(why)
			}
			healthy = false
		}
		if !time.Now().Before(end) {
			// One check gives up after a second, which a healthy daemon can need on a computer that is very busy.
			if healthy || (err == nil && ok && inst.Version == o.Version && inst.Answers(busyTimeout)) {
				return nil
			}
			return fmt.Errorf("%s stopped answering health checks", o.Version)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// goBack ends a daemon that hangs, so that the next start brings the version back that it replaced (see selfupdate.Record.Crashed), and returns cause with what came of it. before is the daemon as it ran before.
func goBack(ctx context.Context, home string, before control.Instance, o ApplyOptions, cause error) error {
	inst, ok, err := control.Find(home)
	if ok && err == nil && inst.Version != o.Version {
		return cause
	}
	if ok && err == nil {
		// Not a stop on request, which would count in favor of the build.
		var p *os.Process
		if p, err = os.FindProcess(inst.PID); err == nil {
			err = p.Kill()
		}
	}
	if err == nil && !before.ServiceManaged {
		web, werr := before.WebUIArgs()
		if werr != nil {
			// The result goes to other computers, so it does not name the folder.
			cause = fmt.Errorf("%w; the web app is off, because its folder holds no web build any more", cause)
		}
		_, err = control.Start(control.StartOptions{Home: home, Binary: before.Executable, Args: append([]string{"--listen", before.ListenAddr}, web...), Timeout: returnTimeout})
	}
	for end := time.Now().Add(returnTimeout); err == nil; {
		if now, ok, ferr := control.Find(home); ferr == nil && ok && now.Healthy && now.Version != o.Version {
			return fmt.Errorf("%w; went back to %s", cause, now.Version)
		}
		if time.Now().After(end) {
			err = errors.New("no daemon answers")
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("%w; going back failed: %w", cause, err)
}

func runningVersion(home string) string {
	if inst, ok, err := control.Find(home); err == nil && ok {
		return inst.Version
	}
	return ""
}

// install copies the build into home, where cleanup finds it later, and returns its path.
func install(home, name string, bin devrelease.PlatformBinary) (string, error) {
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		return "", err
	}
	path := devrelease.Binary(store.Release(name), "kaji-cli")
	if sum, err := devrelease.Digest(path); err == nil && sum == bin.SHA256 {
		// Cleanup leaves recent builds alone.
		now := time.Now()
		return path, errors.Join(os.Chtimes(path, now, now), os.Chtimes(filepath.Dir(path), now, now))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, copyFile(path, bin.Path, store.Root)
}
