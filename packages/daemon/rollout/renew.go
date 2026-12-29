//go:build !js && !ios && !android

package rollout

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/selfupdate"
)

const (
	// RehearseFlag has a watch do everything up to its first look at the branch, and end.
	RehearseFlag = "rehearse"
	// renewedEnv is set in a watch that another version of it has just become.
	renewedEnv = "KAJI_ROLLOUT_RENEWED"
	// renewTimeout is how long the new program has to say its version, and to rehearse.
	renewTimeout = 2 * time.Minute
	// renewalTrial is how long a watch that was renewed counts as unproven.
	renewalTrial = time.Minute
)

// RenewalState is what is known of the last time a watch replaced its own program. It is kept in renewal.json.
type RenewalState struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
	// Program is the file that was replaced, and Previous where the old one is kept.
	Program  string `json:"program"`
	Previous string `json:"previous"`
	// Trial is set until To has run for a while.
	Trial bool `json:"trial,omitempty"`
	// Boot is the selfupdate.BootID that To is on trial in.
	Boot string `json:"boot,omitempty"`
	// Error is why To did not take over. That version is not tried again.
	Error string `json:"error,omitempty"`
}

func renewalPath(dir string) string { return filepath.Join(dir, "renewal.json") }

// LoadRenewal reads the last renewal in dir. It is empty before the first one.
func LoadRenewal(dir string) (st RenewalState) {
	if data, err := os.ReadFile(renewalPath(dir)); err == nil && json.Unmarshal(data, &st) != nil {
		return RenewalState{}
	}
	return st
}

// Renewal lets a watch become the version it rolled out. Otherwise it would build and roll out with the version it was started with for as long as it runs, and also after a restart of its service, which starts the same file.
//
// It writes the new program beside its own, asks it for its version and has it rehearse the start, puts it in the place of its own, keeps that one, and then replaces its program (execve). The process keeps its PID and its environment, so launchd and systemd notice nothing. A version that does not run is taken back: by itself when it can tell, and otherwise by the next start of the service.
type Renewal struct {
	// Dir is that of the Runner.
	Dir string
	// Program is the file this process was started from, without symbolic links, and Args are its arguments with the name in front.
	Program string
	Args    []string
	// Version and Commit are what this process is built from. Commit may be empty.
	Version, Commit string
	// Fixed says why Program is not to be replaced, or is empty.
	Fixed string
	// Load returns a finished build. Changed reports whether something that belongs to the program changed between two commits.
	Load    func(commit string) (Build, error)
	Changed func(ctx context.Context, from, to string) (bool, error)
	Log     func(format string, args ...any)
	// Trial replaces renewalTrial when it is set.
	Trial time.Duration

	// renewed is set when another version became this process.
	renewed bool
	// looked is the last version that was not worth a renewal.
	looked string
	// told is set once Fixed was logged.
	told bool

	mu sync.Mutex
	st RenewalState
}

// Open reads what the last renewal left behind, and is called before anything of the watch can fail.
func (r *Renewal) Open() {
	r.st, r.renewed = LoadRenewal(r.Dir), os.Getenv(renewedEnv) != ""
	// It must not reach the processes this one starts.
	_ = os.Unsetenv(renewedEnv)
	if boot := selfupdate.BootID(); r.st.Trial && !r.renewed && r.st.To == r.Version && boot != "" && r.st.Boot != "" && boot != r.st.Boot {
		// A restart of the computer ended it, which says nothing about this version, so its trial begins again.
		r.renewed, r.st.Boot = true, boot
		if err := r.save(); err != nil {
			r.Log("%v", err)
		}
	}
}

func (r *Renewal) save() error { return devrelease.WriteJSON(renewalPath(r.Dir), r.st) }

// Begin is called once this process is the only watch. When the version before it was on trial and this is a new start, that one ended without being asked to, so the previous program comes back.
func (r *Renewal) Begin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.st.Trial {
		return
	}
	if r.st.To != r.Version {
		// Somebody put another program there.
		r.settle()
		return
	}
	if !r.renewed {
		r.Log("%s ended unexpectedly when it took over the watch, so %s comes back", r.Version, r.st.From)
		if err := r.goBack(errors.New("it ended unexpectedly")); err != nil {
			r.Log("%s could not come back: %v", r.st.From, err)
			r.settle()
		}
		return
	}
	r.Log("the watch runs %s now, before that it was %s", r.Version, r.st.From)
	time.AfterFunc(cmp.Or(r.Trial, renewalTrial), func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.settle()
	})
}

// settle ends the trial in favor of this version. The caller holds mu.
func (r *Renewal) settle() {
	if !r.st.Trial {
		return
	}
	r.st.Trial = false
	if err := r.save(); err != nil {
		r.Log("%v", err)
	}
}

// End is called with how the watch ended. A renewed one that fails at the start gives way to the version before it, so End returns only when that is not the case.
func (r *Renewal) End(err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.renewed || !r.st.Trial || r.st.To != r.Version {
		return err
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, config.ErrDaemonRunning) {
		// It was asked to stop, or another one runs. Neither says anything about the version.
		r.settle()
		return err
	}
	return errors.Join(err, r.goBack(err))
}

// goBack puts the previous program back and becomes it. It returns only an error. The caller holds mu.
func (r *Renewal) goBack(cause error) error {
	if err := os.Rename(r.st.Previous, r.st.Program); err != nil {
		return err
	}
	r.st.Trial, r.st.Error = false, cause.Error()
	return errors.Join(r.save(), becomeWatch(r.st.Program, r.Args))
}

// wants reports whether b, which runs on this computer, is to take the place of this program.
func (r *Renewal) wants(ctx context.Context, b Build) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !selfupdate.Supported || b.Version == r.Version || b.Version == r.looked || r.st.Trial || r.st.Error != "" && r.st.To == b.Version:
		return false
	case backendrelease.Downgrade(r.Version, b.Version):
		return false
	}
	if r.Commit != "" && r.Changed != nil {
		// Without an answer the new version is taken: it is one that works.
		if changed, err := r.Changed(ctx, r.Commit, b.Commit); err == nil && !changed {
			r.looked = b.Version
			return false
		}
	}
	if r.Fixed != "" {
		if !r.told {
			r.told = true
			r.Log("the watch still runs %s: %s", r.Version, r.Fixed)
		}
		return false
	}
	return true
}

// become replaces this program by b. It returns only why that did not happen, after which this one goes on and b is not tried again.
func (r *Renewal) become(ctx context.Context, commit, version string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	last := r.st
	r.st = RenewalState{From: r.Version, To: version, At: time.Now(), Program: r.Program, Previous: r.Program + ".previous"}
	err := r.replace(ctx, commit)
	if ctx.Err() != nil {
		r.st = last
		return ctx.Err()
	}
	r.st.Trial, r.st.Error = false, err.Error()
	return errors.Join(err, r.save())
}

func (r *Renewal) replace(ctx context.Context, commit string) error {
	b, err := r.Load(commit)
	if err != nil {
		return err
	}
	bin := b.Binaries[hostPlatform]
	if sum, err := devrelease.Digest(bin.Path); err != nil || sum != bin.SHA256 || b.Version != r.st.To {
		return errors.Join(errors.New("its file is damaged"), err)
	}
	old, err := os.Stat(r.Program)
	if err != nil {
		return err
	}
	// A new file and never the old one with other content: macOS ends a process whose signed file changes.
	next := r.Program + ".new"
	defer os.Remove(next)
	if err := errors.Join(copyFile(next, bin.Path, filepath.Dir(next)), os.Chmod(next, old.Mode().Perm()), syncFile(next)); err != nil {
		return err
	}
	out, err := r.ask(ctx, next, "--version")
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Fields(out), r.st.To) {
		return fmt.Errorf("it calls itself %q", strings.TrimSpace(out))
	}
	if _, err := r.ask(ctx, next, append(slices.Clone(r.Args[1:]), "--"+RehearseFlag)...); err != nil {
		return fmt.Errorf("it is not ready to take over: %w", err)
	}
	if err := os.Remove(r.st.Previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if os.Link(r.Program, r.st.Previous) != nil {
		if err := copyFile(r.st.Previous, r.Program, filepath.Dir(next)); err != nil {
			return err
		}
	}
	r.st.Trial, r.st.Boot = true, selfupdate.BootID()
	if err := r.save(); err != nil {
		return err
	}
	if err := os.Rename(next, r.Program); err != nil {
		return err
	}
	err = becomeWatch(r.Program, r.Args)
	return errors.Join(err, os.Rename(r.st.Previous, r.Program))
}

// ask runs program and returns what it prints.
func (r *Renewal) ask(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, renewTimeout)
	defer cancel()
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", errors.Join(err, errors.New(strings.TrimSpace(stderr.String())))
	}
	return string(out), nil
}

// syncFile has the content of a file on the disk before its name counts.
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// renew becomes the version of the last rollout when that went well on this computer. It is called between two steps, when nothing is built, checked or rolled out, and does nothing while a release is uploaded. What the next steps need is on the disk by then: the state with the pending commit and the prepared build, the build itself, and the publication.
func (r *Runner) renew(ctx context.Context) {
	ro := r.state.Rollout
	if r.Renewal == nil || ro == nil || ctx.Err() != nil || ro.Phase != PhaseDone && ro.Phase != PhaseWaiting {
		return
	}
	if !slices.ContainsFunc(ro.Nodes, func(n NodeState) bool {
		return n.Hostname != "" && n.Version == ro.Version && (n.Outcome == Rolled || n.Outcome == Current)
	}) {
		return
	}
	if r.publisher != nil {
		goOn, ok := r.publisher.rest(r.offered)
		if !ok {
			return
		}
		defer goOn()
	}
	if !r.Renewal.wants(ctx, Build{Commit: ro.Commit, Version: ro.Version}) {
		return
	}
	err := r.save()
	if err == nil {
		err = r.Renewal.become(ctx, ro.Commit, ro.Version)
	}
	if ctx.Err() == nil {
		r.Log("the watch still runs %s, because %s did not take over: %v", r.Renewal.Version, ro.Version, err)
	}
}
