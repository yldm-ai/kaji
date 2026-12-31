//go:build !js && !ios && !android

// Package selfupdate lets a standalone daemon become a newer one without interrupting sessions, terminals or scripts.
//
// One process serves a home, and it keeps its PID: it checks that the other build can work with the home, closes the daemon once nothing runs that this would cut short, and then replaces its own program (execve). The listening socket stays open meanwhile, so clients that connect wait instead of being refused. Session turns and terminals run in worker processes that outlive any daemon, and scripts stay children of the process (see scripts.Handed).
//
// A build that took over is on trial. When it does not start, it goes back to the previous build itself. When it crashes, whoever starts the daemon again, normally launchd or systemd, starts the previous build (see Record.Crashed).
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/workspace/scripts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// trialPeriod is how long a new build counts as unproven.
	trialPeriod = 10 * time.Minute
	// rehearseTimeout covers a copy of a large database.
	rehearseTimeout = 90 * time.Second
	// settleWait is how long a daemon holds new work while it looks whether it can close. A busy one goes on at once and is asked again later.
	settleWait = 2 * time.Second
)

// BusyError says what keeps a daemon from being replaced.
type BusyError struct {
	Reasons []string
	// Work counts what the daemon runs, nil when it is not the daemon's work that is in the way.
	Work *protocol.DaemonBusy
}

func (e *BusyError) Error() string { return "busy: " + strings.Join(e.Reasons, ", ") }

// Trial is a build that took over and is not proven yet.
type Trial struct {
	Binary string    `json:"binary"`
	Until  time.Time `json:"until"`
	// Boot is the bootID the build runs in.
	Boot string `json:"boot,omitempty"`
	// Previous is the binary to go back to, and Selection what was selected before.
	Previous  string                     `json:"previous"`
	Selection devrelease.DaemonSelection `json:"selection"`
}

// Record is what a home remembers of the last replacement of its daemon.
type Record struct {
	Rollout *protocol.DaemonRollout `json:"rollout,omitempty"`
	Trial   *Trial                  `json:"trial,omitempty"`
}

func recordPath(home string) string { return filepath.Join(home, "daemon-rollout.json") }

var (
	selfupdateJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	selfupdateJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

// LoadRecord returns the record of home, which is empty when nothing was replaced yet.
func LoadRecord(home string) Record {
	var r Record
	if data, err := os.ReadFile(recordPath(home)); err == nil && jsonv2.Unmarshal(data, &r, selfupdateJSONUnmarshalOpts) != nil {
		return Record{}
	}
	return r
}

func (r *Record) save(home string) error { return devrelease.WriteJSON(recordPath(home), r) }

func (r *Record) finish(state, reason string, work *protocol.DaemonBusy) {
	if r.Rollout != nil {
		now := time.Now().UTC()
		r.Rollout.State, r.Rollout.Error, r.Rollout.Busy, r.Rollout.FinishedAt = state, reason, work, &now
	}
}

// goBack ends the trial because of cause and selects the previous build again, whose binary it returns.
func (r *Record) goBack(home string, cause error) (string, error) {
	t := r.Trial
	r.Trial = nil
	r.finish(protocol.RolloutFailed, cause.Error(), nil)
	return t.Previous, errors.Join(devrelease.SaveDaemonSelection(home, t.Selection), r.save(home))
}

// Crashed is asked when a daemon starts anew. When the last one was on trial, it did not end on request, so the build failed: Crashed goes back and returns the binary to start instead, or "". A restart of the computer ends every daemon and says nothing about the build, which stays on trial.
func (r *Record) Crashed(home string) (string, error) {
	if r.Trial == nil || r.Rollout == nil {
		return "", nil
	}
	if time.Now().After(r.Trial.Until) {
		return "", r.Settle(home)
	}
	if boot := bootID(); boot != "" && r.Trial.Boot != "" && boot != r.Trial.Boot {
		r.Trial.Boot = boot
		return "", r.save(home)
	}
	return r.goBack(home, fmt.Errorf("the daemon %s ended unexpectedly", r.Rollout.To))
}

// Settle ends the trial in favor of the build: it is proven, or the daemon is stopped on request.
func (r *Record) Settle(home string) error {
	if r.Trial == nil {
		return nil
	}
	r.Trial = nil
	return r.save(home)
}

// Handover is what stays when the process replaces its program.
type Handover struct {
	// Listener is the public address, and Addr what clients call it.
	Listener *os.File `json:"-"`
	Addr     string   `json:"addr"`
	Scripts  []scripts.Handed
}

// Daemon is the part of server.Daemon that a replacement needs.
type Daemon interface {
	// Drain closes the daemon unless it is busy, and lets its scripts go on.
	Drain(wait time.Duration) protocol.DaemonPrepareRestartResponse
	HandedScripts() []scripts.Handed
}

// Replacer replaces the daemon that runs in this process.
type Replacer struct {
	// Home is what the daemon serves, and Target the build it runs.
	Home   string
	Target devrelease.DaemonTarget
	Daemon Daemon
	// Listener and Addr are as in Handover.
	Listener *os.File
	Addr     string
	// Select stores that to runs instead of from.
	Select func(from, to devrelease.DaemonTarget) error
	// Closed is told that the daemon has closed. After that Replace does not return, except for an error that ends the process.
	Closed func(error)
	// Newer reports whether offered is a later version than running. An update to one that is not is refused.
	Newer func(offered, running string) bool

	change sync.Mutex
	mu     sync.Mutex
	record Record
	// ready is the binary that passed its rehearsal last, so one that waits for a busy daemon does not repeat it every time. Guarded by change.
	ready string
}

// Begin takes over the record of the home and reports the build in this process as rolled out, if it just was. The returned function ends its trial after a while, unless ctx ends first.
func (r *Replacer) Begin(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.record = LoadRecord(r.Home)
	if ro := r.record.Rollout; ro != nil && ro.State == protocol.RolloutRunning {
		r.record.finish(protocol.RolloutDone, "", nil)
	}
	if t := r.record.Trial; t != nil {
		time.AfterFunc(time.Until(t.Until), func() {
			if ctx.Err() == nil {
				_ = r.Settle()
			}
		})
	}
	return r.record.save(r.Home)
}

// Settle is Record.Settle for the running daemon.
func (r *Replacer) Settle() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.record.Settle(r.Home)
}

// Rollout returns the last replacement, or nil.
func (r *Replacer) Rollout() *protocol.DaemonRollout {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.record.Rollout == nil {
		return nil
	}
	ro := *r.record.Rollout
	return &ro
}

// Start is Replace in the background. It returns once the replacement is accepted, and Rollout has the outcome. undo takes back what the choice of target changed when it fails.
func (r *Replacer) Start(action string, target devrelease.DaemonTarget, undo func()) error {
	if !r.change.TryLock() {
		undo()
		return &BusyError{Reasons: []string{"another replacement"}}
	}
	go func() {
		defer r.change.Unlock()
		if r.roll(context.Background(), action, target) != nil {
			undo()
		}
	}()
	return nil
}

// Replace makes this process run target. It returns only when that did not happen: with a *BusyError while the daemon runs work the change would cut short or the computer is too busy to check target, else with what is wrong with target.
func (r *Replacer) Replace(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	if !r.change.TryLock() {
		return &BusyError{Reasons: []string{"another replacement"}}
	}
	defer r.change.Unlock()
	return r.roll(ctx, action, target)
}

func (r *Replacer) roll(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	r.mu.Lock()
	r.record.Rollout = &protocol.DaemonRollout{Action: action, From: r.Target.Version, To: target.Version, State: protocol.RolloutRunning, StartedAt: time.Now().UTC()}
	r.mu.Unlock()
	err := r.replace(ctx, action, target)
	state := protocol.RolloutFailed
	var work *protocol.DaemonBusy
	var busy *BusyError
	if errors.As(err, &busy) && action != protocol.DaemonRollBack {
		// The updater or the rollout tries again.
		state, work = protocol.RolloutWaiting, busy.Work
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.record.finish(state, err.Error(), work)
	return errors.Join(err, r.record.save(r.Home))
}

func (r *Replacer) replace(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	if action == protocol.DaemonUpdate && r.Newer != nil && !r.Newer(target.Version, r.Target.Version) {
		return fmt.Errorf("%s is not newer than %s, which runs", target.Version, r.Target.Version)
	}
	if r.ready != target.Binary {
		version, err := rehearse(ctx, r.Home, target.Binary)
		if err != nil {
			return fmt.Errorf("the daemon %s is not ready to take over: %w", target.Version, err)
		}
		if version != target.Version {
			return fmt.Errorf("%s is version %s, not %s", target.Binary, version, target.Version)
		}
		r.ready = target.Binary
	}
	selection, err := devrelease.LoadDaemonSelection(r.Home)
	if err != nil {
		return err
	}
	if resp := r.Daemon.Drain(settleWait); !resp.Ready {
		work := resp.Busy
		// The record is kept on the disk, where the titles of sessions have no business.
		work.Work, work.Reasons = nil, nil
		return &BusyError{Reasons: resp.Busy.Reasons, Work: &work}
	}
	// The daemon is closed, so from here on this process either becomes another one or ends.
	r.mu.Lock()
	r.record.Trial = &Trial{Binary: target.Binary, Until: time.Now().Add(trialPeriod), Boot: bootID(), Previous: r.Target.Binary, Selection: selection}
	err = errors.Join(r.Select(r.Target, target), r.record.save(r.Home))
	h := Handover{Listener: r.Listener, Addr: r.Addr, Scripts: r.Daemon.HandedScripts()}
	if err == nil {
		err = Become(target.Binary, h)
	}
	previous, backErr := r.record.goBack(r.Home, err)
	r.mu.Unlock()
	err = errors.Join(err, backErr, Become(previous, h))
	r.Closed(err)
	return err
}

// GoBack makes this process, whose daemon could not start, run the build it replaced. It returns only an error, which is cause when there is nothing to go back to.
func GoBack(home string, h Handover, cause error) error {
	rec := LoadRecord(home)
	if rec.Trial == nil {
		return cause
	}
	previous, err := rec.goBack(home, cause)
	return errors.Join(cause, err, Become(previous, h))
}

// rehearse lets binary check that it can work with the config and the database of home, while this daemon uses them, and returns its version. On a computer with too much to do for that it returns a *BusyError.
func rehearse(ctx context.Context, home, binary string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, rehearseTimeout)
	defer cancel()
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, binary, "daemon", "rehearse", "--home", home)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// A check that was cut off says nothing about the build, so it is made again later.
		return "", &BusyError{Reasons: []string{fmt.Sprintf("the check of the new build was not done after %s", rehearseTimeout)}}
	}
	if err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			err = fmt.Errorf("%w: %s", err, text)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func offerPath(home string) (string, error) {
	st, err := devrelease.DaemonStore(home)
	return filepath.Join(st.Root, "offered.json"), err
}

// Offer names the build that protocol.DaemonDeploy rolls in. Only who can write to the home can choose a program for its daemon, so the request itself does not name one.
func Offer(home string, target devrelease.DaemonTarget) error {
	path, err := offerPath(home)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return devrelease.WriteJSON(path, target)
}

// Offered returns the build of the last Offer, unless its binary changed since.
func Offered(home string) (target devrelease.DaemonTarget, err error) {
	path, err := offerPath(home)
	if err != nil {
		return target, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return target, errors.New("no build was delivered to this computer; `kaji rollout` does that")
	}
	if err == nil {
		err = jsonv2.Unmarshal(data, &target, selfupdateJSONUnmarshalOpts)
	}
	if err != nil {
		return target, err
	}
	sum, err := devrelease.Digest(target.Binary)
	if err == nil && sum != target.SHA256 {
		err = errors.New("the delivered build is damaged")
	}
	return target, err
}
