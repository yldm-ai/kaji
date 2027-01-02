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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/automation/brain"
	"github.com/yldm-ai/kaji/packages/daemon/config"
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
	// brainPlaceTimeout is how long a session of the brain keeps one of its places while no host has room for it.
	brainPlaceTimeout = 30 * time.Minute
	brainMergeTimeout = 2 * time.Minute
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
		return c.d.git.MergeChangeRequest(ctx, cwd, number, "squash", head)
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
	next, resumed := time.Now().Add(controlWatchTimeout), false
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
		if !resumed {
			resumed = true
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

func (b *fleetBrain) status(look bool) (protocol.ControlBrainStatus, error) {
	cfg := b.config()
	if look {
		if !cfg.Enabled {
			return protocol.ControlBrainStatus{}, errors.New("the brain is off; turn it on with kaji daemon config set control_center.brain.enabled true")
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
	v, task, err := b.view(ctx)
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
		log, workers := b.m.Log, b.m.Workers
		b.m = brain.NewMemory()
		b.m.Dry, b.m.Log, b.m.Workers = cfg.DryRun, log, workers
	}
	steps := brain.Plan(v, b.m, cfg)
	b.mu.Unlock()

	var asks errgroup.Group
	asks.SetLimit(brainAsksAtOnce)
	written := 0
	for _, s := range steps {
		if s.Kind == brain.Ask || s.Kind == brain.Tell {
			if written++; written > brainAsksMost {
				continue
			}
		}
		if s.Kind == brain.Ask {
			asks.Go(func() error {
				b.decide(ctx, cfg, v, s, task[s.Session.SessionID])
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

// view collects what the brain goes by, and what each session was asked to do.
func (b *fleetBrain) view(ctx context.Context) (brain.View, map[string]string, error) {
	c, d := b.c, b.c.d
	ctx, cancel := context.WithTimeout(ctx, brainLookTimeout)
	defer cancel()
	reports := c.sessions(ctx, nil, protocol.ControlSessionsRequest{}, "").Sessions
	placement := c.placements(ctx)
	records, _, err := d.tasks.all()
	if err != nil {
		return brain.View{}, nil, fmt.Errorf("read the task board: %w", err)
	}
	v := brain.View{Now: b.now(), Rollout: c.rollouts.current()}
	task, ours, of := map[string]string{}, map[string]bool{}, map[string]protocol.TaskRecord{}
	for _, r := range records {
		for _, q := range r.PullRequests {
			ours[q.URL] = true
		}
		if r.SessionID != "" {
			task[r.SessionID], of[r.SessionID] = r.Prompt, r
		}
		if r.OnBoard() {
			v.Tasks = append(v.Tasks, r)
		}
	}
	if d.pulls.watcher != nil {
		for _, k := range d.pulls.watcher.Pulls() {
			if k.State != "open" {
				continue
			}
			if k.Owner == nil && !ours[k.URL] {
				// Nobody here opened it.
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
			s.Dispatched, s.Cut = known.Dispatched || r.TaskKey != "", known.Cut != nil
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

func (b *fleetBrain) undo(s brain.Step) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m.Undo(s)
}

// leave leaves the case to a person, and says so once.
func (b *fleetBrain) leave(s brain.Step, why string, dry bool) {
	b.mu.Lock()
	b.m.Leave(s, why, b.now())
	b.mu.Unlock()
	b.wrote(s, protocol.BrainPerson, why, "", dry)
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
		err = b.tell(ctx, s, text)
	case brain.Repair:
		err = b.start(ctx, cfg, s, brain.WorkPrompt(s.Text))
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
		err = b.start(ctx, cfg, s, brain.WorkPrompt(s.Text)+brain.Claims(said, answered, repaired))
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
				why = "the cloud pool is off"
			}
			err = errors.New(why)
		}
	}
	if err != nil {
		b.wrote(s, protocol.BrainFailed, err.Error(), text, false)
		return
	}
	b.wrote(s, did, s.Why, text, false)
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
	if w.Fixes != "" && s.Session.State != protocol.HookStateFailed {
		req := protocol.TaskUpdateRequest{ID: w.Fixes, By: protocol.TaskByBrain, Column: protocol.TaskColumnReview}
		for _, q := range s.Session.PullRequests {
			req.PullRequests = append(req.PullRequests, q.URL)
		}
		if _, err := b.c.d.tasks.changeTask(ctx, req); err != nil {
			return fmt.Errorf("put %s back in review: %w", w.Fixes, err)
		}
		r := brain.Repaired{Branch: s.Session.Branch, HostName: s.Session.HostName, Said: b.lastReply(ctx, s.Session, 2000)}
		b.mu.Lock()
		b.m.Repaired[w.Fixes] = r
		b.mu.Unlock()
		b.wrote(s, protocol.BrainSettled, w.Fixes+" is in review again", "", false)
	}
	if len(w.Tasks) > 0 {
		reply := b.lastReply(ctx, s.Session, 20000)
		if reply == "" && s.Session.State != protocol.HookStateFailed {
			return errors.New("its last reply cannot be read")
		}
		results := brain.Results(reply, w.Tasks)
		records, _, err := b.c.d.tasks.all()
		if err != nil {
			return err
		}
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
				delete(b.m.Rejected, id)
			} else {
				b.m.Rejected[id]++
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

// mergeChecked merges the open pull requests of a task that passed its check, each at the commit that was checked. merged is false when one is left open because merging is off, and why says what else kept it from being merged.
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
		return true, ""
	}
	if !cfg.Merge {
		b.mu.Lock()
		b.m.Checked[t.ID] = open
		b.mu.Unlock()
		return false, ""
	}
	for url, head := range open {
		p := now[url]
		if !cfg.Covers(p.ProjectPath) {
			return false, url + " is in a repository that control_center.brain.repos does not have"
		}
		project, err := b.project(ctx, p.ProjectPath)
		if err == nil {
			ctx, cancel := context.WithTimeout(ctx, brainMergeTimeout)
			err = b.merge(ctx, project.Path, p.Number, head)
			cancel()
		}
		if err != nil {
			return false, "merge " + url + ": " + err.Error()
		}
		b.wrote(s, protocol.BrainMerged, "it passed its check at "+head[:min(len(head), 9)], url, false)
	}
	return true, ""
}

// succeed starts another agent in the directory of a session that fails, and puts that session away. What is not committed there stays.
func (b *fleetBrain) succeed(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, hint string) error {
	old := s.Session
	title := "Brain: go on with " + cmp.Or(old.Title, old.SessionID)
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	req := protocol.CreateSessionRequest{
		WorkspaceID: old.WorkspaceID, Cwd: old.Directory, Prompt: brain.SuccessorPrompt(old, hint), IdempotencyKey: "brain-" + uuid.NewString()[:8],
		Config: protocol.SessionConfig{Provider: cmp.Or(cfg.Provider, b.c.d.cfgMgr.Config().DefaultProvider), Model: cfg.Model, Title: title, InjectKajiTools: true, Labels: map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByBrain}.Label()}},
	}
	if req.WorkspaceID == "" && req.Cwd == "" {
		return errors.New("the directory of the session is not known")
	}
	callCtx, cancel := context.WithTimeout(ctx, brainMergeTimeout)
	defer cancel()
	var snap protocol.SessionSnapshot
	var err error
	if b.local(old) {
		snap, err = b.c.d.createSessionKeyed(callCtx, nil, req)
	} else {
		err = b.c.d.conn.links.Call(callCtx, old.ServerID, protocol.MsgCreateSessionReq, req, &snap)
	}
	if err != nil {
		return fmt.Errorf("start another agent: %w", err)
	}
	b.mu.Lock()
	w := &brain.Worker{Title: title, ServerID: old.ServerID, SessionID: snap.ID, HostName: old.HostName, StartedAt: b.now().UTC(), Fixes: old.TaskID}
	for _, at := range b.m.Workers {
		if at.SessionID == old.SessionID {
			w.Fixes, at.Fixes = cmp.Or(at.Fixes, w.Fixes), ""
		}
	}
	b.m.Workers[s.Case] = w
	b.saveLocked()
	b.mu.Unlock()
	if err := b.archive(ctx, old); err != nil {
		b.wrote(s, protocol.BrainFailed, "put the failed session away: "+err.Error(), "", false)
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

func (b *fleetBrain) tell(ctx context.Context, s brain.Step, text string) error {
	req := protocol.SendSessionMessageRequest{SessionID: s.Session.SessionID, Text: brain.Signed(text), ClientMessageID: "brain-" + uuid.NewString(), SentFor: protocol.SentForBrain}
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

// start begins a session for s on whichever host has room, and does not wait for that.
func (b *fleetBrain) start(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, prompt string) error {
	p, err := b.project(ctx, s.Repo)
	if err != nil {
		return err
	}
	id := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	title := "Brain: repair " + s.Subject
	if s.Kind == brain.Check {
		title = "Brain: check " + s.Subject
	}
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	req := protocol.CreateWorkspaceRequest{
		ProjectID: p.ID, Cwd: p.Path, Title: title, CreateWorktree: true, InitialPrompt: prompt, IdempotencyKey: "brain-" + id,
		InitialSession: &protocol.SessionConfig{Provider: cfg.Provider, Model: cfg.Model, Title: title, InjectKajiTools: true, Labels: map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByBrain}.Label()}},
		Placement:      &protocol.PlacementRequest{},
	}
	if req.InitialSession.Provider == "" {
		req.InitialSession.Provider = b.c.d.cfgMgr.Config().DefaultProvider
	}
	if s.PR > 0 {
		req.PRNumber = s.PR
	} else {
		req.BranchName = "brain/" + id
	}
	if s.OS != "" {
		req.Placement.NodeSelector = map[string]string{protocol.HostLabelOS: s.OS}
	}
	if s.Avoid != "" {
		req.Placement.AvoidHosts = []string{s.Avoid}
	}
	w := &brain.Worker{Title: title, StartedAt: b.now().UTC(), Request: &req, Heads: s.Heads, From: s.From}
	for _, t := range s.Tasks {
		if s.Kind == brain.Check {
			w.Tasks = append(w.Tasks, t.ID)
		} else {
			w.Fixes = t.ID
		}
	}
	b.mu.Lock()
	b.m.Workers[s.Case] = w
	b.saveLocked()
	b.mu.Unlock()
	b.place(ctx, s, w)
	return nil
}

// place waits for a host beside the brain, which goes on.
func (b *fleetBrain) place(ctx context.Context, s brain.Step, w *brain.Worker) {
	// The memory keeps the request, and is saved while the placement fills in its own.
	req := *w.Request
	session, placement := *req.InitialSession, *req.Placement
	session.Labels, placement.NodeSelector = maps.Clone(session.Labels), maps.Clone(placement.NodeSelector)
	req.InitialSession, req.Placement, req.OpenRepos = &session, &placement, true
	b.placing.Go(func() {
		placeCtx, cancel := context.WithTimeout(ctx, brainPlaceTimeout)
		defer cancel()
		res, err := b.c.d.placeWorkspace(placeCtx, nil, req)
		if ctx.Err() != nil {
			// The next daemon asks for it again under the same key.
			return
		}
		if err == nil && res.Session == nil {
			err = errors.New("the workspace was created without a session")
		}
		b.mu.Lock()
		if err != nil {
			delete(b.m.Workers, s.Case)
		} else {
			if w.From != "" {
				b.m.Handed[w.From] = b.now().UTC()
			}
			w.Request, w.SessionID, w.ServerID, w.HostName = nil, res.Session.ID, b.c.local.serverID, b.c.local.name
			if res.Host != nil {
				w.ServerID, w.HostName = res.Host.ServerID, res.Host.Name
			}
		}
		b.saveLocked()
		b.mu.Unlock()
		if err != nil {
			b.wrote(s, protocol.BrainFailed, "its session could not start: "+err.Error(), "", false)
		}
	})
}

// resume goes on with the sessions that waited for a host when the last daemon ended.
func (b *fleetBrain) resume(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, w := range b.m.Workers {
		if w.SessionID != "" {
			continue
		}
		if w.Request == nil || w.Request.InitialSession == nil || w.Request.Placement == nil {
			delete(b.m.Workers, key)
			continue
		}
		b.place(ctx, brain.Step{Case: key, Subject: w.Title}, w)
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
	if s.State == protocol.HookStateFailed {
		return state == s.State
	}
	return protocol.StateAsks(state)
}

// decide asks a model what the session of s is answered, and has that done.
func (b *fleetBrain) decide(ctx context.Context, cfg protocol.BrainConfig, v brain.View, s brain.Step, task string) {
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
	verdict, err := b.judge(ctx, brain.AskPrompt(s, q, task, b.lastReply(ctx, s.Session, 3000), hosts), func(out *brain.Verdict) []string { return out.Check(q) })
	if err != nil {
		b.undo(s)
		b.wrote(s, protocol.BrainFailed, "no model could decide: "+err.Error(), "", cfg.DryRun)
		return
	}
	// It takes a while to decide, and somebody may have answered.
	if snap, found, err = b.c.fetchSession(ctx, s.Session.ServerID, s.Session.SessionID); err != nil || !found || !standing(s.Session, snap) || q != nil && !slices.ContainsFunc(snap.PendingQuestions, func(p protocol.SessionQuestionRequest) bool { return p.ID == q.ID }) {
		return
	}
	switch verdict.Action {
	case brain.ToPerson:
		b.leave(s, verdict.Reason, cfg.DryRun)
	case brain.Later:
		b.wrote(s, protocol.BrainWaits, verdict.Reason, "", cfg.DryRun)
	case brain.HandOver:
		b.handOver(ctx, cfg, s, verdict)
	case brain.Answer:
		if !cfg.DryRun {
			if q != nil {
				err = b.answer(ctx, s, verdict.Reply(*q))
			} else {
				err = b.tell(ctx, s, verdict.Text)
			}
		}
		text := verdict.Text
		if len(verdict.Answers) > 0 {
			text = strings.Join(verdict.Answers, "; ")
		}
		if err != nil {
			b.wrote(s, protocol.BrainFailed, err.Error(), text, false)
			return
		}
		b.wrote(s, protocol.BrainAnswered, verdict.Reason, text, cfg.DryRun)
	}
}

// handOver starts a session on a computer that can do it, and has the one that cannot leave what it has.
func (b *fleetBrain) handOver(ctx context.Context, cfg protocol.BrainConfig, s brain.Step, verdict brain.Verdict) {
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
		full := b.m.Open() >= cfg.Workers()
		b.mu.Unlock()
		if full {
			b.undo(s)
			return
		}
		if err := b.succeed(ctx, cfg, s, verdict.Text); err != nil {
			b.wrote(s, protocol.BrainFailed, err.Error(), "", false)
			return
		}
		b.wrote(s, protocol.BrainRepair, verdict.Reason, verdict.Text, false)
		return
	}
	next := s
	next.Kind, next.Session, next.Repo, next.OS = brain.Repair, nil, s.Session.Repository, verdict.OS
	if s.Session.TaskID != "" {
		next.Tasks = []protocol.TaskRecord{{ID: s.Session.TaskID}}
	}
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
	b.mu.Lock()
	full := b.m.Open() >= cfg.Workers()
	for _, w := range b.m.Workers {
		if w.SessionID == s.Session.SessionID && !full {
			// What one of the brain's own sessions repaired is repaired by the next one.
			next.Subject, next.Tasks = strings.TrimPrefix(w.Title, "Brain: repair "), nil
			if w.Fixes != "" {
				next.Tasks, w.Fixes = []protocol.TaskRecord{{ID: w.Fixes}}, ""
			}
		}
	}
	b.mu.Unlock()
	if full {
		b.undo(s)
		return
	}
	if err := b.tell(ctx, s, "Another session goes on with this on a computer that can. Push what you have to your branch now, without force, and report done with one sentence about how far you got. Do nothing else."); err != nil {
		b.wrote(s, protocol.BrainFailed, err.Error(), "", false)
		return
	}
	next.From, next.Avoid = s.Session.SessionID, s.Session.ServerID
	if err := b.start(ctx, cfg, next, brain.WorkPrompt(next.Text)); err != nil {
		b.leave(s, "no other session could start: "+err.Error(), false)
		return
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
