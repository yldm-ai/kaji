//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/automation/brain"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// brainCheckEvery is how often the brain looks whether its time has come or its setting changed.
	brainCheckEvery = 5 * time.Second
	// brainLookTimeout bounds how long the hosts may take to say how they are.
	brainLookTimeout = time.Minute
	// brainAsksMost bounds how many sessions are written to in one look, so that the first one does not start all of them at the same moment. The others have their turn at the next.
	brainAsksMost = 8
	// brainAsksAtOnce is how many verdicts are asked for side by side.
	brainAsksAtOnce      = 4
	brainVerdictTimeout  = 3 * time.Minute
	brainDeliveryTimeout = 30 * time.Second
	// brainPlaceAgain is the time until a host is asked again for a session that none took, or that was not heard, and brainGiveUp that until one which is not heard is taken for gone.
	brainPlaceAgain    = 15 * time.Minute
	brainGiveUp        = 24 * time.Hour
	brainMergeTimeout  = 2 * time.Minute
	brainCreateTimeout = 2 * time.Minute
)

// fleetBrain carries out what automation/brain plans, on the control computer and nowhere else. What a step does is fixed here: a model only words what a session is told.
type fleetBrain struct {
	c    *controlCenter
	soon chan struct{}
	// judge asks a model; tests replace it.
	judge func(ctx context.Context, prompt string, validate func(*brain.Verdict) []string) (brain.Verdict, error)
	// now is the clock; tests replace it.
	now func() time.Time
	// merge merges a pull request of the project at cwd if its head still is the given commit; tests replace it.
	merge func(ctx context.Context, cwd string, number int, head string) error
	// placing waits for the sessions that are being started.
	placing sync.WaitGroup

	// mu guards what follows, and is taken before c.mu.
	mu     sync.Mutex
	m      *brain.Memory
	lastAt time.Time
	err    string
}

func newFleetBrain(c *controlCenter) *fleetBrain {
	b := &fleetBrain{c: c, soon: make(chan struct{}, 1), m: brain.NewMemory(), now: time.Now}
	b.judge = b.ask
	b.merge = func(ctx context.Context, cwd string, number int, head string) error {
		methods, err := c.d.git.MergeMethods(ctx, cwd)
		if err != nil {
			return err
		}
		return c.d.git.MergeChangeRequest(ctx, cwd, number, methods[0], head)
	}
	return b
}

func (b *fleetBrain) file() string { return filepath.Join(b.c.d.cfgMgr.HomeDir(), "brain.json") }

func (b *fleetBrain) config() protocol.BrainConfig { return b.c.config().Brain }

func (b *fleetBrain) on() bool { return b.config().Enabled && b.c.on() }

// run looks around at each interval until ctx ends.
func (b *fleetBrain) run(ctx context.Context) {
	defer b.placing.Wait()
	b.load()
	t := time.NewTicker(brainCheckEvery)
	defer t.Stop()
	// The sessions of a starting daemon and the links to its hosts need a moment.
	next := time.Now().Add(controlWatchTimeout)
	for {
		forced := false
		select {
		case <-ctx.Done():
			return
		case <-b.soon:
			forced = true
		case <-t.C:
		}
		if !b.on() || !forced && time.Now().Before(next) {
			continue
		}
		if !b.config().DryRun {
			b.resume(ctx)
		}
		b.look(ctx)
		every, _ := b.config().Every()
		next = time.Now().Add(every)
	}
}

func (b *fleetBrain) load() {
	raw, err := os.ReadFile(b.file())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	m := &brain.Memory{}
	if err == nil {
		err = json.Unmarshal(raw, m)
	}
	if err != nil {
		b.c.d.logger().Warn("brain: read the memory", "error", err)
		return
	}
	m.Ready()
	b.mu.Lock()
	b.m = m
	b.mu.Unlock()
}

func (b *fleetBrain) saveLocked() {
	raw, err := json.Marshal(b.m)
	if err == nil {
		err = config.WriteFileAtomic(b.file(), raw, 0o600)
	}
	if err != nil {
		b.c.d.logger().Warn("brain: save the memory", "error", err)
	}
}

// persons is what the brain leaves to a person, nothing while it is off or only says what it would do.
func (b *fleetBrain) persons() []protocol.BrainCase {
	if cfg := b.config(); !cfg.Enabled || cfg.DryRun {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m.Status().Persons
}

func (b *fleetBrain) status(req protocol.ControlBrainRequest) (protocol.ControlBrainStatus, error) {
	cfg := b.config()
	if req.Look || req.Retry != "" {
		if !cfg.Enabled {
			return protocol.ControlBrainStatus{}, errors.New("the brain is off; turn it on with kaji daemon config set control_center.brain.enabled true")
		}
		if req.Retry != "" {
			b.mu.Lock()
			known := b.m.Retry(req.Retry)
			b.saveLocked()
			b.mu.Unlock()
			if !known {
				return protocol.ControlBrainStatus{}, fmt.Errorf("the brain follows no case %q; kaji control brain lists them", req.Retry)
			}
		}
		select {
		case b.soon <- struct{}{}:
		default:
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.m.Status()
	st.Enabled, st.DryRun, st.Error = cfg.Enabled, cfg.DryRun, b.err
	if !b.lastAt.IsZero() {
		st.LastAt = new(b.lastAt.UTC())
	}
	return st, nil
}

// look sees how the fleet is and does what follows from it.
func (b *fleetBrain) look(ctx context.Context) {
	cfg := b.config()
	v, task, err := b.view(ctx, cfg)
	if ctx.Err() != nil {
		return
	}
	b.mu.Lock()
	b.lastAt, b.err = b.now(), ""
	if err != nil {
		b.err = err.Error()
		b.mu.Unlock()
		return
	}
	if b.m.Dry != cfg.DryRun {
		// Nothing of a dry run was really tried.
		b.m = b.m.Real(cfg.DryRun)
	}
	steps := brain.Plan(v, b.m, cfg)
	b.mu.Unlock()

	var asks errgroup.Group
	asks.SetLimit(brainAsksAtOnce)
	written := 0
	for _, s := range steps {
		if b.stale(ctx, cfg) {
			break
		}
		if s.Kind == brain.Ask || s.Kind == brain.Tell {
			if written++; written > brainAsksMost {
				continue
			}
		}
		if s.Kind == brain.Ask {
			asks.Go(func() error {
				b.decide(ctx, cfg, s, task[s.Session.SessionID])
				return nil
			})
			continue
		}
		b.do(ctx, cfg, s)
	}
	_ = asks.Wait()
	b.mu.Lock()
	b.saveLocked()
	b.mu.Unlock()
}

// stale reports whether what was planned under cfg must not be done any more: the daemon ends, or the brain was turned off or set otherwise.
func (b *fleetBrain) stale(ctx context.Context, cfg protocol.BrainConfig) bool {
	return ctx.Err() != nil || !b.on() || !reflect.DeepEqual(b.config(), cfg)
}

// follow finds the sessions of the brain again that were moved to another host, by the balancing or by hand. What is left behind looks as if it were done. It returns the IDs of all sessions of the brain.
func (b *fleetBrain) follow(ctx context.Context, reports []protocol.ControlSessionReport) map[string]bool {
	rests := map[string]bool{}
	for _, r := range reports {
		rests[r.SessionID] = r.State == protocol.HookStateWaitingInput || r.State == protocol.HookStateFailed || protocol.SessionStateFinished(r.State)
	}
	workers := map[string]brain.Worker{}
	b.mu.Lock()
	for key, w := range b.m.Workers {
		if w.SessionID != "" {
			workers[key] = *w
		}
	}
	b.mu.Unlock()
	own := map[string]bool{}
	for key, w := range workers {
		serverID, sessionID, host := w.ServerID, w.SessionID, w.HostName
		// A session can have moved more than once. One that is not in the reports was archived, or its host is gone.
		for n := 0; n < 8; n++ {
			if over, known := rests[sessionID]; known && !over {
				break
			}
			snap, found, err := b.c.fetchSession(ctx, serverID, sessionID)
			if err != nil || !found {
				break
			}
			nextServer, nextSession, nextHost, moved := protocol.SessionMovedTo(snap)
			if !moved {
				break
			}
			serverID, sessionID, host = nextServer, nextSession, nextHost
		}
		own[sessionID] = true
		if sessionID != w.SessionID {
			b.mu.Lock()
			at := b.m.Workers[key]
			at.ServerID, at.SessionID, at.HostName, at.Lost = serverID, sessionID, host, time.Time{}
			b.saveLocked()
			b.mu.Unlock()
		}
	}
	return own
}

// view collects what the brain goes by, and what each session was asked to do.
func (b *fleetBrain) view(ctx context.Context, cfg protocol.BrainConfig) (brain.View, map[string]string, error) {
	c, d := b.c, b.c.d
	ctx, cancel := context.WithTimeout(ctx, brainLookTimeout)
	defer cancel()
	reports := c.sessions(ctx, nil, protocol.ControlSessionsRequest{}, "").Sessions
	own := b.follow(ctx, reports)
	placement := c.placements(ctx)
	records, _, err := d.tasks.all()
	if err != nil {
		return brain.View{}, nil, fmt.Errorf("read the task board: %w", err)
	}
	v := brain.View{Now: b.now(), Rollout: c.rollouts.current(), NoProject: map[string]bool{}, Pool: d.cloudPool().Enabled}
	for _, repo := range cfg.Repos {
		if p, err := d.findMoveProject(ctx, "https://github.com/"+repo); err == nil && p == nil {
			v.NoProject[strings.ToLower(repo)] = true
		}
	}
	task, ours, of := map[string]string{}, map[string]bool{}, map[string]protocol.TaskRecord{}
	for _, r := range records {
		for _, q := range r.PullRequests {
			ours[q.URL] = true
		}
		if r.SessionID != "" {
			task[r.SessionID], of[r.SessionID] = r.Prompt, r
		}
		// A host with an older version makes cards for the sessions of the brain.
		if r.OnBoard() && r.DispatchedBy.Kind != protocol.TaskByBrain {
			v.Tasks = append(v.Tasks, r)
		}
	}
	if d.pulls.watcher != nil {
		for _, k := range d.pulls.watcher.Pulls() {
			if k.State != "open" {
				continue
			}
			// An owner can also be a session that only has the branch checked out.
			opened := k.Owner != nil && slices.Contains(k.Owner.Session.PullRequests, k.URL)
			if !opened && !ours[k.URL] {
				continue
			}
			p := brain.Pull{ChangeRequestRef: k.ChangeRequestRef, Title: k.Title, HeadSHA: k.HeadSHA, Draft: k.Draft, Conflict: k.Mergeable != nil && !*k.Mergeable}
			if k.Owner != nil {
				p.ServerID, p.SessionID = k.Owner.ServerID, k.Owner.Session.ID
			}
			v.Pulls = append(v.Pulls, p)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range reports {
		s := brain.Session{ControlSessionReport: r}
		if t, ok := of[r.SessionID]; ok {
			s.Prompt, s.TaskID, s.StartedAt = t.Prompt, t.ID, t.CreatedAt
			s.Alike = t.DispatchedBy.Kind == string(protocol.ProvenanceArena) || t.DispatchedBy.Kind == string(protocol.ProvenanceSchedule) || t.DispatchedBy.Kind == protocol.TaskBySession || t.DispatchedBy.Kind == protocol.TaskByBrain
		}
		if h := c.hostOfLocked(r.ServerID); h != nil {
			known := h.sessions[r.SessionID]
			s.Dispatched, s.Cut = known.Dispatched || r.TaskKey != "" || own[r.SessionID], known.Cut != nil
		}
		v.Sessions = append(v.Sessions, s)
	}
	for _, h := range c.hostsLocked() {
		host := brain.Host{Name: h.name, Online: h.online}
		if h.load != nil {
			host.Pressure = h.load.Level
		}
		if p := placement(h); p != nil && p.Reason == "" && p.Load != nil {
			// A daemon from before slots says nothing of them.
			host.Slots = 1
			if p.Load.Slots != nil {
				host.Slots = *p.Load.Slots
			}
		}
		v.Hosts = append(v.Hosts, host)
	}
	return v, task, nil
}

// wrote notes what came of s.
func (b *fleetBrain) wrote(s brain.Step, did, why, text string, dry bool) {
	why, text, s.Subject = eventError(why), redactDiagnostic(text), redactDiagnostic(s.Subject)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m.Write(protocol.BrainEntry{At: b.now().UTC(), Did: did, Case: s.Case, Subject: s.Subject, Why: why, Text: text, DryRun: dry})
	b.saveLocked()
	b.c.d.logger().Info("brain", "did", did, "case", s.Case, "why", why, "dryRun", dry)
}

// tried counts the try before it is made, so that a crash in the middle does not repeat it.
func (b *fleetBrain) tried(s brain.Step) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m.Tried(s, b.now())
	b.saveLocked()
}

// failed counts a step that could not be done, which is no try, and writes it down.
func (b *fleetBrain) failed(s brain.Step, err error, text string) {
	b.mu.Lock()
	b.m.Fail(s, err.Error())
	b.mu.Unlock()
	b.wrote(s, protocol.BrainFailed, err.Error(), text, false)
}

// leave leaves the case to a person, and says so once.
func (b *fleetBrain) leave(s brain.Step, why string, dry bool) {
	// It goes to receivers outside of this computer.
	why, s.Subject = eventError(why), redactDiagnostic(s.Subject)
	b.mu.Lock()
	b.m.Leave(s, why, b.now())
	b.mu.Unlock()
	b.wrote(s, protocol.BrainPerson, why, "", dry)
	if !dry {
		b.c.emit(protocol.HookEvent{Type: protocol.HookBrainPerson, HostName: b.c.d.ownName(), Brain: &protocol.BrainCase{Case: s.Case, Subject: s.Subject, Why: why, Since: b.now().UTC()}})
	}
}

// do carries out every step but Ask.
func (b *fleetBrain) do(ctx context.Context, cfg protocol.BrainConfig, s brain.Step) {
	if s.Kind == brain.Leave {
		b.leave(s, s.Why, cfg.DryRun)
		return
	}
	b.tried(s)
	did := map[string]string{brain.Tell: protocol.BrainTold, brain.Repair: protocol.BrainRepair, brain.Check: protocol.BrainCheck, brain.Archive: protocol.BrainArchived, brain.PutAway: protocol.BrainArchived, brain.Grow: protocol.BrainGrew, brain.Settle: protocol.BrainSettled, brain.Succeed: protocol.BrainRepair}[s.Kind]
	if cfg.DryRun {
		b.wrote(s, did, s.Why, s.Text, true)
		return
	}
	text := ""
	var err error
	switch s.Kind {
	case brain.Tell:
		text = s.Text
		err = b.tell(ctx, s, text, false)
	case brain.Repair:
		err = b.start(ctx, cfg, s, brain.WorkPrompt(s.Text, cfg.Rules), brain.Worker{})
	case brain.Check:
		said, answered, repaired := map[string]string{}, map[string]string{}, map[string]brain.Repaired{}
		for _, t := range s.Tasks {
			if t.SessionID == "" {
				continue
			}
			at := brain.Session{ControlSessionReport: protocol.ControlSessionReport{ServerID: cmp.Or(t.ContinuedOn, t.ServerID), SessionID: t.SessionID}}
			if reply := b.lastReply(ctx, &at, 2000); reply != "" {
				said[t.ID] = reply
			}
			b.mu.Lock()
			if r, ok := b.m.Repaired[t.ID]; ok {
				repaired[t.ID] = r
				if r.Said != "" {
					said[t.ID] = r.Said
				}
			}
			if text := b.m.Answers(t.SessionID); text != "" {
				answered[t.ID] = text
			}
			b.mu.Unlock()
		}
		err = b.start(ctx, cfg, s, brain.WorkPrompt(s.Text, cfg.Rules)+brain.Claims(said, answered, repaired), brain.Worker{})
	case brain.Archive:
		if err = b.archive(ctx, s.Session); err == nil {
			b.release(s.Session.SessionID)
		}
	case brain.Succeed:
		err = b.succeed(ctx, cfg, s, "")
	case brain.Settle:
		if err = b.settle(ctx, cfg, s); err == nil {
			return
		}
	case brain.PutAway:
		_, err = b.c.d.tasks.archive(ctx, protocol.TaskArchiveRequest{ID: s.Tasks[0].ID})
	case brain.Grow:
		if coming, why := b.grow(ctx, cfg, s.Repo); !coming {
			if why == "" {
				why = "the cloud pool has no node for it"
			}
			err = errors.New(why)
		}
	}
	switch {
	case err == nil:
		b.mu.Lock()
		b.m.Worked(s)
		b.mu.Unlock()
		b.wrote(s, did, s.Why, text, false)
	case s.Kind == brain.Tell || s.Kind == brain.Grow || s.Kind == brain.Succeed:
		b.failed(s, err, text)
	default:
		b.wrote(s, protocol.BrainFailed, err.Error(), text, false)
	}
}

// settle puts on the task board what a session of the brain found or repaired. The session does not do that itself, because the computer that it runs on may not have the task.
func (b *fleetBrain) settle(ctx context.Context, cfg protocol.BrainConfig, s brain.Step) error {
	var w brain.Worker
	b.mu.Lock()
	for _, at := range b.m.Workers {
		if at.SessionID == s.Session.SessionID {
			w = *at
		}
	}
	b.mu.Unlock()
	records, _, err := b.c.d.tasks.all()
	if err != nil {
		return err
	}
	if w.Fixes != "" {
		if err := b.fixed(ctx, s, w.Fixes, records); err != nil {
			return err
		}
	}
	if len(w.Tasks) > 0 {
		reply := b.lastReply(ctx, s.Session, 20000)
		if reply == "" && s.Session.State != protocol.HookStateFailed {
			return errors.New("its last reply cannot be read")
		}
		results := brain.Results(reply, w.Tasks)
		for _, id := range w.Tasks {
			r, known := results[id]
			i := slices.IndexFunc(records, func(t protocol.TaskRecord) bool { return t.ID == id })
			if i < 0 || !records[i].OnBoard() || records[i].Card.Column != protocol.TaskColumnReview {
				// Somebody else decided it, or this is a second try of the settling.
				continue
			}
			if !known || !r.Known {
				b.wrote(s, protocol.BrainSettled, cmp.Or(r.Note, "its session gave no verdict"), id+" is not decided", false)
				continue
			}
			req := protocol.TaskAcceptRequest{ID: id, Status: protocol.TaskRejected, By: protocol.TaskByBrain, Note: r.Note}
			if r.Passed {
				merged, why := b.mergeChecked(ctx, cfg, s, &records[i], w.Heads)
				if ctx.Err() != nil {
					// The daemon stops, which may have cut a merge off. The next one settles it.
					return ctx.Err()
				}
				if why != "" {
					b.wrote(s, protocol.BrainSettled, why, id+" passed and is not accepted", false)
					continue
				}
				req.Status = protocol.TaskAccepted
				if merged {
					req.Evidence = []protocol.TaskEvidence{{Text: r.Note}}
				}
			}
			if _, err := b.c.d.tasks.accept(ctx, req); err != nil {
				return fmt.Errorf("record the check of %s: %w", id, err)
			}
			b.mu.Lock()
			if r.Passed {
				delete(b.m.Repaired, id)
			}
			b.mu.Unlock()
			b.wrote(s, protocol.BrainSettled, r.Note, id+" is "+req.Status, false)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, at := range b.m.Workers {
		if at.SessionID == s.Session.SessionID {
			at.Settled = true
		}
	}
	b.saveLocked()
	return nil
}

// mergeChecked merges the open pull requests of a task that passed its check, each at the commit that was checked. merged is false when one stays open, and why says what has to change before the task is checked again. What a person has to merge, because merging is off or did not work, is no such reason: the memory has it (brain.Checked).
func (b *fleetBrain) mergeChecked(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, t *protocol.TaskRecord, heads map[string]string) (merged bool, why string) {
	now := map[string]protocol.HookPullRequest{}
	conflict := map[string]bool{}
	if w := b.c.d.pulls.watcher; w != nil {
		for _, k := range w.Pulls() {
			now[k.URL], conflict[k.URL] = k.HookPullRequest, k.Mergeable != nil && !*k.Mergeable
		}
	}
	open := map[string]string{}
	for _, q := range t.PullRequests {
		p, known := now[q.URL]
		switch {
		case known && p.State != "open" || !known && q.State != "open":
			continue
		case !known || heads[q.URL] == "":
			return false, "the commit that was checked is not known for " + q.URL
		case p.HeadSHA != heads[q.URL]:
			return false, q.URL + " has other commits than the ones that were checked"
		case p.Draft || conflict[q.URL]:
			return false, q.URL + " is a draft or has conflicts"
		}
		open[q.URL] = p.HeadSHA
	}
	if len(open) == 0 {
		b.mu.Lock()
		delete(b.m.Checked, t.ID)
		b.mu.Unlock()
		return true, ""
	}
	left := func(failure string) (bool, string) {
		b.mu.Lock()
		b.m.Checked[t.ID] = brain.Checked{Heads: open, Failure: eventError(failure)}
		b.mu.Unlock()
		return false, ""
	}
	if !cfg.Merge {
		return left("")
	}
	for _, url := range slices.Sorted(maps.Keys(open)) {
		p, head := now[url], open[url]
		if !cfg.Covers(p.ProjectPath) {
			return left(url + " is in a repository that control_center.brain.repos does not have")
		}
		project, err := b.project(ctx, p.ProjectPath)
		if err == nil {
			ctx, cancel := context.WithTimeout(ctx, brainMergeTimeout)
			err = b.merge(ctx, project.Path, p.Number, head)
			cancel()
		}
		if ctx.Err() != nil {
			return false, ""
		}
		if err != nil {
			b.wrote(s, protocol.BrainFailed, "merge "+url+": "+err.Error(), "", false)
			return left(url + ": " + err.Error())
		}
		b.wrote(s, protocol.BrainMerged, "it passed its check at "+head[:min(len(head), 9)], url, false)
	}
	b.mu.Lock()
	delete(b.m.Checked, t.ID)
	b.mu.Unlock()
	return true, ""
}

// succeed starts another agent in the directory of a session that fails, and puts that session away. What is not committed there stays.
func (b *fleetBrain) succeed(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, hint string) error {
	old := s.Session
	title := "Brain: go on with " + cmp.Or(old.Title, old.SessionID)
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	req := &protocol.CreateSessionRequest{
		WorkspaceID: old.WorkspaceID, Cwd: old.Directory, Prompt: brain.SuccessorPrompt(old, hint, cfg.Rules), IdempotencyKey: "brain-" + uuid.NewString(),
		Config: protocol.SessionConfig{Provider: cmp.Or(cfg.Provider, b.c.d.cfgMgr.Config().DefaultProvider), Model: cfg.Model, Title: title, InjectKajiTools: true, Labels: brainLabels()},
	}
	if req.WorkspaceID == "" && req.Cwd == "" {
		return errors.New("the directory of the session is not known")
	}
	// It is noted before its host is asked, with its key: when that is not heard, or this daemon stops, the same request finds the session that it made, and no second agent comes into the directory.
	w := &brain.Worker{Title: title, ServerID: old.ServerID, HostName: old.HostName, StartedAt: b.now().UTC(), Fixes: old.TaskID, From: old.SessionID, Successor: req, Placing: true}
	b.mu.Lock()
	for _, at := range b.m.Workers {
		if at.SessionID == old.SessionID {
			w.Fixes = cmp.Or(at.Fixes, w.Fixes)
		}
	}
	b.m.Workers[s.Case] = w
	b.saveLocked()
	b.mu.Unlock()
	runs, err := b.takeOver(ctx, s.Case, w)
	if err != nil || !runs {
		return err
	}
	if err := b.archive(ctx, old); err != nil {
		// The next looks try it again (Memory.Handed).
		b.wrote(s, protocol.BrainFailed, "put the failed session away: "+err.Error(), "", false)
	}
	return nil
}

// takeOver asks the host of w for its Successor, and reports whether that runs. It is asked again later when the host was not heard.
func (b *fleetBrain) takeOver(ctx context.Context, key string, w *brain.Worker) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, brainCreateTimeout)
	defer cancel()
	b.mu.Lock()
	serverID, req := w.ServerID, *w.Successor
	b.mu.Unlock()
	var snap protocol.SessionSnapshot
	var err error
	if serverID == b.c.local.serverID {
		snap, err = b.c.d.createSessionKeyed(ctx, nil, req)
	} else {
		err = b.c.d.conn.links.Call(ctx, serverID, protocol.MsgCreateSessionReq, req, &snap)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	defer b.saveLocked()
	w.Placing = false
	switch {
	case err == nil:
		w.Successor, w.Why, w.SessionID = nil, "", snap.ID
		for _, at := range b.m.Workers {
			if at.SessionID == w.From {
				at.Fixes = ""
			}
		}
		b.m.Handed[w.From] = brain.Handed{Seen: b.now().UTC(), SameDir: true}
		return true, nil
	case unheard(err) && b.now().Sub(w.StartedAt) < brainGiveUp:
		w.Why, w.Again = "its host was not heard: "+eventError(err.Error()), b.now().Add(brainPlaceAgain)
		return false, nil
	}
	delete(b.m.Workers, key)
	return false, fmt.Errorf("start another agent: %w", err)
}

// recovered gives the place of w up when the session that it should replace does not fail any more: somebody went on with it while its host was not heard.
func (b *fleetBrain) recovered(ctx context.Context, key string, w *brain.Worker) bool {
	snap, found, err := b.c.fetchSession(ctx, w.ServerID, w.From)
	if err != nil || found && !snap.Archived && protocol.SessionHookState(snap) == protocol.HookStateFailed {
		return false
	}
	b.mu.Lock()
	delete(b.m.Workers, key)
	b.saveLocked()
	b.mu.Unlock()
	b.wrote(brain.Step{Case: key, Subject: w.Title}, protocol.BrainWaits, "the session went on by itself", "", false)
	return true
}

// unheard reports whether a host may have done what it was asked for, although it did not say so.
func unheard(err error) bool {
	return errors.Is(err, client.ErrConnectionLost) || errors.Is(err, hub.ErrHostNotConnected) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// fixed puts a task back in review once a session repaired it or went on with it, and adds the pull requests of that session. What somebody decided meanwhile stays as it is, and so does a task whose session did not get to the end.
func (b *fleetBrain) fixed(ctx context.Context, s brain.Step, id string, records []protocol.TaskRecord) error {
	i := slices.IndexFunc(records, func(t protocol.TaskRecord) bool { return t.ID == id })
	// The board does not show a task any more whose session did as it was told and was put away. It has to come back with what the next session did.
	if i < 0 || records[i].MergedInto != "" || records[i].Card == nil || records[i].Card.Column == protocol.TaskColumnNone {
		return nil
	}
	req := protocol.TaskUpdateRequest{ID: id, By: protocol.TaskByBrain}
	for _, q := range s.Session.PullRequests {
		req.PullRequests = append(req.PullRequests, q.URL)
	}
	done := s.Session.State != protocol.HookStateFailed && (!s.Session.PhaseReported || s.Session.Phase == "" || s.Session.Phase == protocol.PhaseDone)
	// What the next session left unfinished comes back too when its board has no other place for it: the check finds what is missing.
	if (done || !records[i].OnBoard()) && records[i].Card.Column != protocol.TaskColumnDone {
		req.Column = protocol.TaskColumnReview
	}
	if req.Column == "" && len(req.PullRequests) == 0 {
		return nil
	}
	if _, err := b.c.d.tasks.changeTask(ctx, req); err != nil {
		return fmt.Errorf("put %s back in review: %w", id, err)
	}
	r := brain.Repaired{Repository: s.Session.Repository, Branch: s.Session.Branch, HostName: s.Session.HostName, Said: b.lastReply(ctx, s.Session, 2000)}
	b.mu.Lock()
	b.m.Repaired[id] = r
	b.mu.Unlock()
	if req.Column != "" {
		b.wrote(s, protocol.BrainSettled, "", id+" is in review again", false)
	}
	return nil
}

// release frees the place of a worker whose session was put away.
func (b *fleetBrain) release(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, w := range b.m.Workers {
		if w.SessionID == sessionID {
			delete(b.m.Workers, key)
		}
	}
}

// local reports whether the session is one of this daemon.
func (b *fleetBrain) local(s *brain.Session) bool { return s.ServerID == b.c.local.serverID }

// tell writes to the session of s. A turn that waits for an open form reads no message, so stop ends that turn first.
func (b *fleetBrain) tell(ctx context.Context, s brain.Step, text string, stop bool) error {
	req := protocol.SendSessionMessageRequest{SessionID: s.Session.SessionID, Text: brain.Signed(text), ClientMessageID: "brain-" + uuid.NewString(), SentFor: protocol.SentForBrain}
	if stop {
		req.ActiveTurnBehavior = protocol.ActiveTurnInterrupt
	}
	ctx, cancel := context.WithTimeout(ctx, brainDeliveryTimeout)
	defer cancel()
	var err error
	if b.local(s.Session) {
		_, err = b.c.d.sessions.SendMessage(req)
	} else {
		err = b.c.d.conn.links.Call(ctx, s.Session.ServerID, protocol.MsgSendSessionMsgReq, req, &protocol.SessionSnapshot{})
	}
	if err == nil {
		b.mu.Lock()
		b.m.Told(s.Session.SessionID, b.now())
		b.mu.Unlock()
	}
	return err
}

func (b *fleetBrain) answer(ctx context.Context, s brain.Step, req protocol.QuestionAnswerRequest) error {
	ctx, cancel := context.WithTimeout(ctx, brainDeliveryTimeout)
	defer cancel()
	var err error
	if b.local(s.Session) {
		err = b.c.d.sessions.ResolveQuestion(req)
	} else {
		err = b.c.d.conn.links.Call(ctx, s.Session.ServerID, protocol.MsgSessionQuestionAnswerReq, req, nil)
	}
	if err == nil {
		b.mu.Lock()
		b.m.Told(s.Session.SessionID, b.now())
		b.mu.Unlock()
	}
	return err
}

// archive puts a session away. One in a turn is stopped first, because an archived session works on until its turn ends. Its files stay.
func (b *fleetBrain) archive(ctx context.Context, s *brain.Session) error {
	if s.State == protocol.HookStateRunning || s.State == protocol.HookStateWaiting {
		if err := b.stop(ctx, s); err != nil {
			return fmt.Errorf("stop it: %w", err)
		}
	}
	if b.local(s) {
		_, err := b.c.d.sessions.Archive(s.SessionID, true)
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, brainDeliveryTimeout)
	defer cancel()
	return b.c.d.conn.links.Call(ctx, s.ServerID, protocol.MsgArchiveSessionReq, map[string]any{"sessionId": s.SessionID, "archived": true}, &protocol.SessionSnapshot{})
}

func (b *fleetBrain) stop(ctx context.Context, s *brain.Session) error {
	if b.local(s) {
		return b.c.d.sessions.Stop(s.SessionID)
	}
	ctx, cancel := context.WithTimeout(ctx, brainDeliveryTimeout)
	defer cancel()
	return b.c.d.conn.links.Call(ctx, s.ServerID, protocol.MsgAbortSessionReq, protocol.SessionAbortRequest{SessionID: s.SessionID}, nil)
}

// grow asks the pool for a node, within its budget.
func (b *fleetBrain) grow(ctx context.Context, cfg protocol.BrainConfig, repo string) (bool, string) {
	want := protocol.HostReserveRequest{Provider: cfg.Provider}
	if repo != "" {
		if p, err := b.project(ctx, repo); err == nil {
			want.RemoteURL = p.RemoteURL
		}
	}
	return b.c.d.growCloud("brain-room", want, b.c.d.conn.placer.Status(ctx), nil, false)
}

func (b *fleetBrain) project(ctx context.Context, repo string) (*protocol.Project, error) {
	p, err := b.c.d.findMoveProject(ctx, "https://github.com/"+repo)
	if err == nil && p == nil {
		err = fmt.Errorf("this computer has no project of %s; add it with kaji project add", repo)
	}
	return p, err
}

// start begins a session for s on whichever host has room, and does not wait for that. w has what its Worker needs beside what s says.
func (b *fleetBrain) start(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, prompt string, w brain.Worker) error {
	p, err := b.project(ctx, s.Repo)
	if err != nil {
		b.mu.Lock()
		for _, t := range s.Tasks {
			if s.Kind == brain.Check {
				w.Tasks = append(w.Tasks, t.ID)
			}
		}
		b.m.NotStarted(s.Case, &w, err.Error(), b.now())
		b.mu.Unlock()
		return err
	}
	title := "Brain: repair " + s.Subject
	if s.Kind == brain.Check {
		title = "Brain: check " + s.Subject
	}
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	req := protocol.CreateWorkspaceRequest{
		ProjectID: p.ID, Cwd: p.Path, Title: title, CreateWorktree: true, InitialPrompt: prompt, PRNumber: s.PR,
		InitialSession: &protocol.SessionConfig{Provider: cfg.Provider, Model: cfg.Model, Title: title, InjectKajiTools: true, Labels: brainLabels()},
		Placement:      &protocol.PlacementRequest{},
	}
	if req.InitialSession.Provider == "" {
		req.InitialSession.Provider = b.c.d.cfgMgr.Config().DefaultProvider
	}
	nameBrainRequest(&req)
	if s.OS != "" {
		req.Placement.NodeSelector = map[string]string{protocol.HostLabelOS: s.OS}
	}
	if s.Avoid != "" {
		req.Placement.AvoidHosts = []string{s.Avoid}
	}
	w.Title, w.StartedAt, w.Request, w.Heads, w.From = title, b.now().UTC(), &req, s.Heads, s.From
	for _, t := range s.Tasks {
		if s.Kind == brain.Check {
			w.Tasks = append(w.Tasks, t.ID)
		} else {
			w.Fixes = t.ID
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m.Workers[s.Case] = &w
	b.placeLocked(ctx, s.Case, &w)
	b.saveLocked()
	return nil
}

// brainLabels say that the brain started a session.
func brainLabels() map[string]string {
	return map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByBrain}.Label(), protocol.LabelAutomation: protocol.AutomationByBrain}
}

// nameBrainRequest gives a request a key of its own, and a branch unless it works on a pull request.
func nameBrainRequest(req *protocol.CreateWorkspaceRequest) {
	id := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	req.IdempotencyKey = "brain-" + id
	if req.PRNumber == 0 {
		req.BranchName = "brain/" + id
	}
}

// placeLocked waits for a host for w beside the brain, which goes on.
func (b *fleetBrain) placeLocked(ctx context.Context, key string, w *brain.Worker) {
	// The memory keeps the request, and is saved while the placement fills in its own.
	req := *w.Request
	session, placement := *req.InitialSession, *req.Placement
	session.Labels, placement.NodeSelector = maps.Clone(session.Labels), maps.Clone(placement.NodeSelector)
	req.InitialSession, req.Placement, req.OpenRepos = &session, &placement, true
	w.Placing = true
	b.placing.Go(func() {
		// It waits as long as it takes: the queue of the daemon would go on without this, and start a session that nobody knows.
		res, err := b.c.d.placeWorkspace(ctx, nil, req)
		if ctx.Err() != nil || err != nil && b.c.d.stopping() {
			// The next daemon asks for it again under the same key.
			return
		}
		if err == nil && res.Session == nil {
			err = errors.New("the workspace was created without a session")
		}
		news := false
		b.mu.Lock()
		w.Placing = false
		switch {
		case err == nil:
			b.m.Started(key, w, b.now())
			if w.From != "" {
				b.m.Handed[w.From] = brain.Handed{Seen: b.now().UTC()}
			}
			w.Request, w.Why, w.SessionID, w.ServerID, w.HostName = nil, "", res.Session.ID, b.c.local.serverID, b.c.d.ownName()
			if res.Host != nil {
				w.ServerID, w.HostName = res.Host.ServerID, res.Host.Name
			}
		case b.unknownLocked(w, err):
			// It may run there. The same host is asked again under the same key, and answers with what it made.
			w.Again = b.now().Add(brainPlaceAgain)
		case w.Keep:
			w.Why, w.Unheard = err.Error(), time.Time{}
			news = b.m.NoRoom(key, w, err.Error(), b.now())
			w.Again = b.now().Add(brainPlaceAgain)
			nameBrainRequest(w.Request)
		default:
			news = b.m.NoRoom(key, w, err.Error(), b.now())
			b.m.NotStarted(key, w, err.Error(), b.now())
			delete(b.m.Workers, key)
		}
		b.saveLocked()
		b.mu.Unlock()
		if news {
			b.wrote(brain.Step{Case: key, Subject: w.Title}, protocol.BrainFailed, "its session could not start: "+err.Error(), "", false)
		}
	})
}

// unknownLocked reports whether the host that was chosen for w may have started it, although that was not heard. A host that is gone for a day is given up.
func (b *fleetBrain) unknownLocked(w *brain.Worker, err error) bool {
	if !unheard(err) {
		return false
	}
	if r, ok, err := b.c.d.store.GetPlacementReceipt(w.Request.IdempotencyKey); err != nil || !ok || r.HostID == "" {
		return false
	}
	if w.Unheard.IsZero() {
		w.Unheard = b.now().UTC()
	}
	return b.now().Sub(w.Unheard) < brainGiveUp
}

// resume asks for a host again for the sessions that waited for one when the last daemon ended, and for those that are kept until there is one.
func (b *fleetBrain) resume(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, w := range b.m.Workers {
		switch {
		case w.SessionID != "" || w.Placing || b.now().Before(w.Again):
		case w.Successor != nil:
			w.Placing = true
			b.placing.Go(func() {
				if b.recovered(ctx, key, w) {
					return
				}
				if _, err := b.takeOver(ctx, key, w); err != nil && ctx.Err() == nil {
					b.wrote(brain.Step{Case: key, Subject: w.Title}, protocol.BrainFailed, err.Error(), "", false)
				}
			})
		case w.Request == nil || w.Request.InitialSession == nil || w.Request.Placement == nil:
			delete(b.m.Workers, key)
		default:
			b.placeLocked(ctx, key, w)
		}
	}
}

// ask has the first judge that works return a verdict. It has no tools: all that comes of it is a brain.Verdict.
func (b *fleetBrain) ask(ctx context.Context, prompt string, validate func(*brain.Verdict) []string) (brain.Verdict, error) {
	cfg, src := b.c.d.cfgMgr.Config(), b.c.d.providers()
	selected := cfg.MetadataGeneration
	if judges := b.config().Judges; len(judges) > 0 {
		selected = protocol.MetadataGenerationConfig{Providers: judges}
	}
	return metadata.GenerateWithFallback(ctx, src, b.c.d.cfgMgr.HomeDir(), prompt, metadata.Schema{Name: "BrainVerdict", JSON: brain.VerdictSchema}, validate, metadata.ResolveCandidates(src.Snapshots(ctx), selected, nil), brainVerdictTimeout)
}

// standing reports whether the session still waits for, or failed with, what s is about.
func standing(s *brain.Session, snap protocol.SessionSnapshot) bool {
	state := protocol.SessionHookState(snap)
	switch {
	case s.State == protocol.HookStateFailed:
		return state == s.State
	case !protocol.StateAsks(state):
		return false
	case len(snap.PendingQuestions) > 0 || len(snap.PendingPermissions) > 0:
		return true
	}
	since := snap.Progress.NeedsSince()
	return since != nil && since.Unix() == s.Asked().Unix()
}

// unchanged reports whether an answer to what the session asked in before, and in the form q if it has one, still fits it.
func unchanged(before, snap protocol.SessionSnapshot, q *protocol.SessionQuestionRequest) bool {
	if q != nil {
		return slices.ContainsFunc(snap.PendingQuestions, func(p protocol.SessionQuestionRequest) bool { return p.ID == q.ID })
	}
	return len(snap.PendingQuestions) == 0 && len(snap.PendingPermissions) == 0 && snap.LastSequence == before.LastSequence
}

// hide takes what Kaji knows as secrets out of what the session of snap wrote, before a model reads it. The secrets of another host stay there, so only those that look like one are found.
func (b *fleetBrain) hide(s *brain.Session, snap protocol.SessionSnapshot) func(string) string {
	if !b.local(s) {
		return func(text string) string { return redactDiagnostic(text) }
	}
	known := b.c.d.sessionRedactor(snap)
	return func(text string) string { return redactDiagnostic(known.Redact(text)) }
}

// decide asks a model what the session of s is answered, and has that done.
func (b *fleetBrain) decide(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, task string) {
	snap, found, err := b.c.fetchSession(ctx, s.Session.ServerID, s.Session.SessionID)
	if err != nil || !found || !standing(s.Session, snap) {
		return
	}
	var q *protocol.SessionQuestionRequest
	if len(snap.PendingQuestions) > 0 {
		q = &snap.PendingQuestions[0]
	}
	if len(snap.PendingPermissions) > 0 || brain.Secret(q) {
		b.leave(s, "it asks for a permission or a secret", cfg.DryRun)
		return
	}
	b.tried(s)
	var hosts []string
	for _, h := range b.c.d.conn.placer.Status(ctx).Hosts {
		if h.Load != nil {
			hosts = append(hosts, h.Name+" ("+h.Load.Caps.Labels[protocol.HostLabelOS]+")")
		}
	}
	prompt := brain.AskPrompt(s, q, task, b.lastReply(ctx, s.Session, 3000), hosts, cfg.Rules, b.hide(s.Session, snap))
	verdict, err := b.judge(ctx, prompt, func(out *brain.Verdict) []string { return out.Check(q) })
	if ctx.Err() != nil {
		b.mu.Lock()
		b.m.Undo(s)
		b.mu.Unlock()
		return
	}
	if err != nil {
		// That says nothing about the session: it is asked about again, and a person hears once that no model works.
		b.mu.Lock()
		b.m.Undo(s)
		news := b.m.Trouble(brain.NoJudge, err.Error(), b.now())
		b.mu.Unlock()
		if news {
			b.wrote(s, protocol.BrainFailed, "no model could decide: "+err.Error(), "", cfg.DryRun)
		}
		return
	}
	b.mu.Lock()
	delete(b.m.Troubles, brain.NoJudge)
	b.mu.Unlock()
	// It takes a while to decide, and somebody may have answered, or turned the brain off.
	now, found, err := b.c.fetchSession(ctx, s.Session.ServerID, s.Session.SessionID)
	if err != nil || !found || !standing(s.Session, now) || !unchanged(snap, now, q) || b.stale(ctx, cfg) {
		b.mu.Lock()
		b.m.Undo(s)
		b.mu.Unlock()
		return
	}
	if why := verdict.ForPerson(); why != "" {
		b.leave(s, why, cfg.DryRun)
		return
	}
	switch verdict.Action {
	case brain.ToPerson:
		b.leave(s, verdict.Reason, cfg.DryRun)
	case brain.Later:
		b.later(s, verdict.Reason, cfg.DryRun)
	case brain.HandOver:
		b.handOver(ctx, cfg, s, verdict, now)
	case brain.Answer:
		if !cfg.DryRun {
			if q != nil {
				err = b.answer(ctx, s, verdict.Reply(*q))
			} else {
				err = b.tell(ctx, s, verdict.Text, false)
			}
		}
		text := verdict.Text
		if len(verdict.Answers) > 0 {
			text = strings.Join(verdict.Answers, "; ")
		}
		if err != nil {
			b.failed(s, err, text)
			return
		}
		b.wrote(s, protocol.BrainAnswered, verdict.Reason, text, cfg.DryRun)
	}
}

// checks reports whether the session is one of the brain that checks tasks.
func (b *fleetBrain) checks(sessionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m.Checks(sessionID)
}

// later leaves the session of s alone for now.
func (b *fleetBrain) later(s brain.Step, why string, dry bool) {
	if !dry {
		b.mu.Lock()
		b.m.Put(s)
		b.mu.Unlock()
	}
	b.wrote(s, protocol.BrainWaits, why, "", dry)
}

// handOver starts a session on a computer that can do it, and has the one that cannot leave what it has. snap is that session.
func (b *fleetBrain) handOver(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, verdict brain.Verdict, snap protocol.SessionSnapshot) {
	form := len(snap.PendingQuestions) > 0
	if b.checks(s.Session.SessionID) {
		// What it could not find out is its verdict, and another session checks again later.
		text := "No other session goes on with this check. End it now: report done, and end your reply with the RESULT line of every task, unknown for what this computer cannot run."
		if !cfg.DryRun {
			if err := b.tell(ctx, s, text, form); err != nil {
				b.failed(s, err, text)
				return
			}
		}
		b.wrote(s, protocol.BrainAnswered, verdict.Reason, text, cfg.DryRun)
		return
	}
	if !cfg.Covers(s.Session.Repository) {
		b.leave(s, "another computer has to go on, and control_center.brain.repos does not have its repository: "+verdict.Reason, cfg.DryRun)
		return
	}
	if s.Session.State == protocol.HookStateFailed && verdict.OS == "" {
		if cfg.DryRun {
			b.wrote(s, protocol.BrainRepair, verdict.Reason, verdict.Text, true)
			return
		}
		b.mu.Lock()
		full := b.m.Places(cfg.Workers()) <= 0
		b.mu.Unlock()
		if full {
			b.later(s, "another agent has to go on, and the brain has no place for one more session: "+verdict.Reason, false)
			return
		}
		if err := b.succeed(ctx, cfg, s, verdict.Text); err != nil {
			b.failed(s, err, "")
			return
		}
		b.wrote(s, protocol.BrainRepair, verdict.Reason, verdict.Text, false)
		return
	}
	next := s
	next.Kind, next.Session, next.Repo, next.OS = brain.Repair, nil, s.Session.Repository, verdict.OS
	for _, p := range s.Session.PullRequests {
		if p.State == "open" && strings.HasPrefix(p.URL, "https://github.com/"+next.Repo+"/") {
			next.PR = p.Number
			break
		}
	}
	next.Text = verdict.Text + "\n\nThe session " + s.Session.SessionID + " on " + s.Session.HostName + " began this on the branch " + s.Session.Branch + " and could not go on there. It was told just now to push what it has, so fetch again before you take something for missing."
	if cfg.DryRun {
		b.wrote(s, protocol.BrainRepair, verdict.Reason, next.Text, true)
		return
	}
	if _, err := b.project(ctx, next.Repo); err != nil {
		// This one must not be told that another goes on.
		b.leave(s, "another computer has to go on, and no session can start there: "+err.Error(), false)
		return
	}
	// The next session sees to the task of this one, so that nobody checks or repairs that beside it.
	next.Tasks = []protocol.TaskRecord{{ID: cmp.Or(s.Session.TaskID, protocol.TaskIDOf(snap))}}
	// It is asked for until a host takes it, because this one is told to stop.
	w := brain.Worker{Keep: true}
	b.mu.Lock()
	var from *brain.Worker
	free := b.m.Places(cfg.Workers())
	for key, at := range b.m.Workers {
		if at.SessionID != s.Session.SessionID {
			continue
		}
		// What one of the brain's own sessions repaired is repaired by the next one, which also takes its place.
		from, w.For, next.Subject = at, cmp.Or(at.For, key), strings.TrimPrefix(at.Title, "Brain: repair ")
		if at.Fixes != "" {
			next.Tasks = []protocol.TaskRecord{{ID: at.Fixes}}
		}
		free++
	}
	full := free <= 0 || b.m.Workers[next.Case] != nil
	if !full {
		// The place is taken before the first session is told, as other verdicts come at the same time.
		b.m.Workers[next.Case] = &brain.Worker{Title: "Brain: repair " + next.Subject, StartedAt: b.now().UTC(), For: w.For, Placing: true}
	}
	b.mu.Unlock()
	if full {
		b.later(s, "another computer has to go on, and the brain has no place for one more session: "+verdict.Reason, false)
		return
	}
	giveBack := func() {
		b.mu.Lock()
		delete(b.m.Workers, next.Case)
		b.mu.Unlock()
	}
	if err := b.tell(ctx, s, "Another session goes on with this on a computer that can. Push what you have to your branch now, without force, and report done with one sentence about how far you got. Do nothing else.", form); err != nil {
		giveBack()
		b.failed(s, err, "")
		return
	}
	next.From, next.Avoid = s.Session.SessionID, s.Session.ServerID
	if err := b.start(ctx, cfg, next, brain.WorkPrompt(next.Text, cfg.Rules), w); err != nil {
		giveBack()
		b.leave(s, "no other session could start: "+err.Error(), false)
		return
	}
	if from != nil {
		b.mu.Lock()
		from.Fixes = ""
		b.mu.Unlock()
	}
	b.wrote(s, protocol.BrainRepair, verdict.Reason, next.Text, false)
}

// lastReply is the end of what the session wrote last, "" while it is in a turn or does not say.
func (b *fleetBrain) lastReply(ctx context.Context, s *brain.Session, most int) string {
	text := ""
	if b.local(s) {
		text = b.c.d.sessions.TurnReply(s.SessionID, "")
	} else if s.State != protocol.HookStateNeedsInput {
		ctx, cancel := context.WithTimeout(ctx, brainDeliveryTimeout)
		defer cancel()
		var res protocol.WaitForFinishResponse
		if b.c.d.conn.links.Call(ctx, s.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: s.SessionID, TimeoutMs: 1000}, &res) == nil {
			text = res.LastMessage
		}
	}
	if r := []rune(text); len(r) > most {
		text = "…" + string(r[len(r)-most:])
	}
	return redactDiagnostic(text)
}
