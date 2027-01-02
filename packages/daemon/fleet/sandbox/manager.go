//go:build !js

// Package sandbox runs commands on this host for workspaces of other hosts. Their agents and the agents' sign-ins stay there: only the files come here, and the output goes back.
//
// Note: see .agents/notes/implemented/architecture/2027-01-01-the-brain-stays-local-and-the-cloud-builds.md.
package sandbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// keepJobs is how long an ended command and its output stay, and keepTrees how long the files of a checkout do after its last command.
	keepJobs  = 3 * 24 * time.Hour
	keepTrees = 7 * 24 * time.Hour
	// coresPerJob is how many cores a command gets on average. Builds use all they find, so more at once only slow each other down.
	coresPerJob = 4
	// pollInterval is how often a reader looks for new output, and adoptedInterval how often a command is looked at that an earlier daemon started.
	pollInterval    = 100 * time.Millisecond
	adoptedInterval = time.Second
)

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9-]{8,64}$`)
	keyPattern    = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

// ErrUnknownJob is that no command has this ID, or had it lately.
var ErrUnknownJob = errors.New("this host knows no such command; it keeps one for 3 days after its end")

// Options are what a Manager needs of its daemon.
type Options struct {
	// Dir holds the jobs, repositories and checkouts.
	Dir string
	// MaxJobs is how many commands run at once; 0 derives it from the cores.
	MaxJobs int
	// Home is the home folder that is searched for sign-ins, by default that of the user.
	Home string
	// Seed returns a checkout of the repository remoteURL on this host, or "".
	Seed func(ctx context.Context, remoteURL string) string
	// Bundle returns where the upload for a job is.
	Bundle func(id string) string
	Log    *slog.Logger
}

// record is a job as it is saved.
type record struct {
	protocol.SandboxJob
	Repo string            `json:"repo"`
	Tree string            `json:"tree"`
	Env  map[string]string `json:"env,omitempty"`
	// PID leads the session of the command, and Born is when that process started, by which another one with its number is told apart.
	PID  int       `json:"pid,omitempty"`
	Born time.Time `json:"born,omitzero"`
	// Ending is the state that the command gets once it is gone, because it was told to go.
	Ending string `json:"ending,omitempty"`
}

// Manager runs the commands. They are processes of their own, which outlive the daemon; the next one finds them by their records.
type Manager struct {
	o   Options
	ctx context.Context
	end context.CancelFunc
	wg  sync.WaitGroup

	// repos holds one lock for each repository, as Git writes to it.
	repos sync.Map

	mu   sync.Mutex
	jobs map[string]*record
	last time.Time
}

// New takes up the commands that an earlier daemon started.
func New(o Options) (*Manager, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.MaxJobs <= 0 {
		o.MaxJobs = max(runtime.NumCPU()/coresPerJob, 1)
	}
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir()
	}
	m := &Manager{o: o, jobs: map[string]*record{}}
	m.ctx, m.end = context.WithCancel(context.Background())
	entries, err := os.ReadDir(filepath.Join(o.Dir, "jobs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(m.jobDir(e.Name()), "job.json"))
		var r record
		if err == nil {
			err = json.Unmarshal(raw, &r)
		}
		if err != nil || r.ID != e.Name() {
			o.Log.Warn("a command of a sandbox has no readable record", "id", e.Name(), "err", err)
			continue
		}
		m.jobs[r.ID] = &r
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.jobs {
		switch r.State {
		case protocol.SandboxPreparing:
			// The files are written again from the start.
			r.State = protocol.SandboxQueued
		case protocol.SandboxRunning:
			m.wg.Go(func() { m.watch(r.ID, nil) })
		}
	}
	m.scheduleLocked()
	return m, nil
}

// Close stops looking after the commands. They go on.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.end()
	m.wg.Wait()
}

func (m *Manager) jobDir(id string) string   { return filepath.Join(m.o.Dir, "jobs", id) }
func (m *Manager) repoDir(key string) string { return filepath.Join(m.o.Dir, "repos", key+".git") }
func (m *Manager) treeDir(key string) string { return filepath.Join(m.o.Dir, "trees", key) }

func (m *Manager) lockRepo(key string) func() {
	v, _ := m.repos.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Active counts the commands that run or wait.
func (m *Manager) Active() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.jobs {
		if !r.Ended() {
			n++
		}
	}
	return n
}

// LastEnd is when the last command ended or was asked for, zero before the first of this daemon.
func (m *Manager) LastEnd() time.Time {
	if m == nil {
		return time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}

// mayRun refuses a host on which an agent is signed in with a subscription: every command could read the sign-in.
func (m *Manager) mayRun() error {
	if !supported {
		return errors.New("this host cannot run commands for others: that needs Linux or macOS")
	}
	if found := SignIns(m.o.Home); len(found) > 0 {
		return fmt.Errorf("this host is signed in to a subscription (%s), which a command could read, so it runs none for others; sign out there, or choose another host", strings.Join(found, ", "))
	}
	return nil
}

// Prepare answers which commits of a repository are here.
func (m *Manager) Prepare(ctx context.Context, req protocol.SandboxPrepareRequest) (protocol.SandboxPrepareResponse, error) {
	var res protocol.SandboxPrepareResponse
	if !keyPattern.MatchString(req.Repo) {
		return res, errors.New("invalid repository key")
	}
	if err := m.mayRun(); err != nil {
		return res, err
	}
	m.mu.Lock()
	m.last = time.Now()
	m.mu.Unlock()
	defer m.lockRepo(req.Repo)()
	seed := ""
	if _, err := os.Stat(m.repoDir(req.Repo)); err != nil && req.RemoteURL != "" && m.o.Seed != nil {
		seed = m.o.Seed(ctx, req.RemoteURL)
	}
	have, err := git.OpenSandboxRepo(ctx, m.repoDir(req.Repo), seed)
	res.Have = have
	return res, err
}

func check(req protocol.SandboxStartRequest) error {
	switch {
	case !idPattern.MatchString(req.ID):
		return errors.New("invalid ID of the command")
	case !keyPattern.MatchString(req.Repo) || !keyPattern.MatchString(req.Tree):
		return errors.New("invalid key of the files")
	case !commitPattern.MatchString(req.Commit) || req.Head != "" && !commitPattern.MatchString(req.Head):
		return errors.New("invalid commit")
	case req.Dir != "" && !filepath.IsLocal(req.Dir):
		return errors.New("the folder of the command is outside of the repository")
	case len(req.Command) == 0 || req.Command[0] == "":
		return errors.New("there is no command")
	case req.TimeoutSeconds < 0:
		return errors.New("the time limit is negative")
	}
	for name := range req.Env {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return fmt.Errorf("invalid variable %q", name)
		}
	}
	return nil
}

// Start takes the command on. It runs once a place is free.
func (m *Manager) Start(req protocol.SandboxStartRequest) (protocol.SandboxJob, error) {
	if err := cmp.Or(check(req), m.mayRun()); err != nil {
		return protocol.SandboxJob{}, err
	}
	m.sweep()
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.jobs[req.ID]; r != nil {
		if r.Commit != req.Commit || r.Tree != req.Tree || !slices.Equal(r.Command, req.Command) {
			return protocol.SandboxJob{}, errors.New("another command has this ID already")
		}
		return r.SandboxJob, nil
	}
	dir := m.jobDir(req.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return protocol.SandboxJob{}, err
	}
	// The upload is staged where a sweep could remove it before its turn comes.
	if err := os.Rename(m.o.Bundle(req.ID), filepath.Join(dir, "bundle")); err != nil {
		_ = os.RemoveAll(dir)
		return protocol.SandboxJob{}, fmt.Errorf("the files of the command did not arrive: %w", err)
	}
	now := time.Now().UTC()
	r := &record{
		SandboxJob: protocol.SandboxJob{ID: req.ID, State: protocol.SandboxQueued, Command: req.Command, Dir: req.Dir, Source: req.Source, Commit: req.Commit, Head: req.Head, TimeoutSeconds: req.TimeoutSeconds, CreatedAt: now},
		Repo:       req.Repo, Tree: req.Tree, Env: req.Env,
	}
	if err := m.saveLocked(r); err != nil {
		_ = os.RemoveAll(dir)
		return protocol.SandboxJob{}, err
	}
	m.jobs[r.ID], m.last = r, now
	m.scheduleLocked()
	return r.SandboxJob, nil
}

func (m *Manager) saveLocked(r *record) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(m.jobDir(r.ID), "job.json"), raw, 0o600)
}

// keepLocked saves a change of a command that goes on whether or not it can be saved.
func (m *Manager) keepLocked(r *record) {
	if err := m.saveLocked(r); err != nil {
		m.o.Log.Error("the state of a command of a sandbox could not be saved", "id", r.ID, "state", r.State, "err", err)
	}
}

// scheduleLocked starts what has a place, the oldest first. Two commands never share the files of a checkout, as the second would change them under the first.
func (m *Manager) scheduleLocked() {
	if m.ctx.Err() != nil {
		return
	}
	busy, active := map[string]bool{}, 0
	var waiting []*record
	for _, r := range m.jobs {
		switch {
		case r.Ended():
		case r.State == protocol.SandboxQueued:
			waiting = append(waiting, r)
		default:
			busy[r.Tree] = true
			active++
		}
	}
	slices.SortFunc(waiting, func(a, b *record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range waiting {
		if active >= m.o.MaxJobs {
			return
		}
		if busy[r.Tree] {
			continue
		}
		busy[r.Tree] = true
		active++
		r.State = protocol.SandboxPreparing
		m.keepLocked(r)
		m.wg.Go(func() { m.run(r.ID) })
	}
}

// finish ends a job in state, unless it was told to end in another one, and gives its place away.
func (m *Manager) finish(id, state string, code *int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.jobs[id]
	now := time.Now().UTC()
	ended := now
	// The command may have ended while no daemon ran.
	if info, statErr := os.Stat(filepath.Join(m.jobDir(id), "exit")); statErr == nil && info.ModTime().Before(now) {
		ended = info.ModTime().UTC()
	}
	r.State, r.ExitCode, r.EndedAt, m.last = cmp.Or(r.Ending, state), code, &ended, now
	if err != nil && r.Ending == "" {
		r.Error = err.Error()
	}
	// It may hold secrets, and nobody needs it any more.
	r.Env = nil
	m.keepLocked(r)
	_ = os.Remove(filepath.Join(m.jobDir(id), "bundle"))
	m.scheduleLocked()
}

// run writes the files of a job, starts its command and waits for the end.
func (m *Manager) run(id string) {
	m.mu.Lock()
	r := *m.jobs[id]
	m.mu.Unlock()
	dir, tree := m.jobDir(id), m.treeDir(r.Tree)
	unlock := m.lockRepo(r.Repo)
	err := os.MkdirAll(filepath.Dir(tree), 0o700)
	if err == nil {
		err = git.WriteSandboxTree(m.ctx, m.repoDir(r.Repo), tree, filepath.Join(dir, "bundle"), id, r.Commit, r.Head)
	}
	unlock()
	if m.ctx.Err() != nil {
		// The next daemon begins again.
		return
	}
	if err != nil {
		m.finish(id, protocol.SandboxFailed, nil, err)
		return
	}
	out, err := os.OpenFile(filepath.Join(dir, "output"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		m.finish(id, protocol.SandboxFailed, nil, err)
		return
	}
	m.mu.Lock()
	live := m.jobs[id]
	if live.Ending != "" {
		m.mu.Unlock()
		_ = out.Close()
		m.finish(id, live.Ending, nil, nil)
		return
	}
	cmd := launch(r.Command, filepath.Join(dir, "exit"))
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = filepath.Join(tree, r.Dir), environment(childenv.Environ(), r.Env), out, out
	err = cmd.Start()
	_ = out.Close()
	if err != nil {
		m.mu.Unlock()
		m.finish(id, protocol.SandboxFailed, nil, err)
		return
	}
	now := time.Now().UTC()
	// The running child already inherited r.Env; drop it from job.json immediately so concurrent jobs or crashes cannot expose secrets on disk.
	live.Env = nil
	live.State, live.StartedAt, live.PID, live.Born = protocol.SandboxRunning, &now, cmd.Process.Pid, born(cmd.Process.Pid)
	m.keepLocked(live)
	m.mu.Unlock()
	gone := make(chan struct{})
	// Not in the group that Close waits for: the command outlives the daemon.
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	m.watch(id, gone)
}

// watch waits until a command that runs is gone, and ends it at its time limit. gone is nil for one of an earlier daemon, which is no child of this one.
func (m *Manager) watch(id string, gone <-chan struct{}) {
	m.mu.Lock()
	r := *m.jobs[id]
	m.mu.Unlock()
	var limit <-chan time.Time
	if r.TimeoutSeconds > 0 {
		t := time.NewTimer(time.Until(r.StartedAt.Add(time.Duration(r.TimeoutSeconds) * time.Second)))
		defer t.Stop()
		limit = t.C
	}
	var tick <-chan time.Time
	if gone == nil {
		t := time.NewTicker(adoptedInterval)
		defer t.Stop()
		tick = t.C
	}
	for ended := gone == nil && !alive(r.PID, r.Born); !ended; {
		select {
		case <-m.ctx.Done():
			return
		case <-gone:
			ended = true
		case <-tick:
			ended = !alive(r.PID, r.Born)
		case <-limit:
			m.mu.Lock()
			if live := m.jobs[id]; live.Ending == "" {
				live.Ending = protocol.SandboxTimedOut
				m.keepLocked(live)
			}
			m.mu.Unlock()
			killSession(r.PID, r.Born)
		}
	}
	// What the command left in the background would hold the files and the cores.
	killSession(r.PID, r.Born)
	raw, err := os.ReadFile(filepath.Join(m.jobDir(id), "exit"))
	if err == nil {
		var code int
		if code, err = strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			m.finish(id, protocol.SandboxDone, &code, nil)
			return
		}
	}
	m.finish(id, protocol.SandboxFailed, nil, errors.New("the command ended without an exit code: something killed it, or its computer restarted"))
}

// environment is what a command gets of the daemon's variables own, and extra on top.
func environment(own []string, extra map[string]string) []string {
	env := map[string]string{}
	for _, kv := range own {
		if name, value, ok := strings.Cut(kv, "="); ok && protocol.SandboxEnvironment(name) {
			env[name] = value
		}
	}
	maps.Copy(env, extra)
	out := make([]string, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		out = append(out, name+"="+env[name])
	}
	return out
}

// Read returns output of a command from an offset on. Without any it waits for some, or for the end.
func (m *Manager) Read(ctx context.Context, req protocol.SandboxReadRequest) (protocol.SandboxReadResponse, error) {
	wait := min(time.Duration(max(req.WaitMs, 0))*time.Millisecond, protocol.MaxSandboxReadWait)
	deadline := time.Now().Add(wait)
	first := ""
	for {
		// The state is read before the output, so that a command that ended has written all of it.
		job, err := m.Job(req.ID)
		if err != nil {
			return protocol.SandboxReadResponse{}, err
		}
		if first == "" {
			first = job.State
		}
		data, err := m.output(req.ID, req.Offset)
		if err != nil {
			return protocol.SandboxReadResponse{}, err
		}
		res := protocol.SandboxReadResponse{Job: job, Data: data, End: job.Ended() && len(data) == 0}
		if len(data) > 0 || res.End || job.State != first || !time.Now().Before(deadline) {
			return res, nil
		}
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-m.ctx.Done():
			return res, errors.New("the daemon is stopping")
		case <-time.After(pollInterval):
		}
	}
}

func (m *Manager) output(id string, offset int64) ([]byte, error) {
	f, err := os.Open(filepath.Join(m.jobDir(id), "output"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, protocol.SandboxReadBytes)
	n, err := f.ReadAt(buf, max(offset, 0))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// Job returns a command.
func (m *Manager) Job(id string) (protocol.SandboxJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.jobs[id]; r != nil {
		return r.SandboxJob, nil
	}
	return protocol.SandboxJob{}, ErrUnknownJob
}

// List returns all commands, the newest first.
func (m *Manager) List() []protocol.SandboxJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.SandboxJob, 0, len(m.jobs))
	for _, r := range m.jobs {
		out = append(out, r.SandboxJob)
	}
	slices.SortFunc(out, func(a, b protocol.SandboxJob) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// Stop ends a command with everything that it started. One that ended already stays as it is.
func (m *Manager) Stop(id string) (protocol.SandboxJob, error) {
	m.mu.Lock()
	r := m.jobs[id]
	if r == nil {
		m.mu.Unlock()
		return protocol.SandboxJob{}, ErrUnknownJob
	}
	if r.Ended() || r.Ending != "" {
		defer m.mu.Unlock()
		return r.SandboxJob, nil
	}
	r.Ending = protocol.SandboxStopped
	m.keepLocked(r)
	state, pid, started := r.State, r.PID, r.Born
	m.mu.Unlock()
	switch state {
	case protocol.SandboxQueued:
		m.finish(id, protocol.SandboxStopped, nil, nil)
	case protocol.SandboxRunning:
		if alive(pid, started) {
			killSession(pid, started)
		}
	}
	return m.Job(id)
}

// sweep removes commands and checkouts that are older than keepJobs and keepTrees.
func (m *Manager) sweep() {
	m.mu.Lock()
	var old []record
	used := map[string]time.Time{}
	for id, r := range m.jobs {
		if r.Ended() && time.Since(*r.EndedAt) > keepJobs {
			old = append(old, *r)
			delete(m.jobs, id)
		} else if r.CreatedAt.After(used[r.Tree]) {
			used[r.Tree] = r.CreatedAt
		}
	}
	m.mu.Unlock()
	for _, r := range old {
		unlock := m.lockRepo(r.Repo)
		err := git.ForgetSandboxJob(m.ctx, m.repoDir(r.Repo), r.ID)
		unlock()
		if err := errors.Join(err, os.RemoveAll(m.jobDir(r.ID))); err != nil {
			m.o.Log.Warn("an old command of a sandbox could not be removed", "id", r.ID, "err", err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(m.o.Dir, "trees"))
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !used[e.Name()].IsZero() || time.Since(info.ModTime()) < keepTrees {
			continue
		}
		if err := os.RemoveAll(m.treeDir(e.Name())); err != nil {
			m.o.Log.Warn("an old checkout of a sandbox could not be removed", "tree", e.Name(), "err", err)
		}
	}
}
