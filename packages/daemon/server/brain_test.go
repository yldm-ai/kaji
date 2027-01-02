//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/automation/brain"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// brainBench has the brain of center look when a test says so, at a time that the test sets, with a judge that answers by what the prompt holds.
type brainBench struct {
	t  *testing.T
	d  *Daemon
	cl *client.Client

	mu      sync.Mutex
	ahead   time.Duration
	says    map[string]brain.Verdict
	prompts []string
}

func newBrainBench(t *testing.T, center *Daemon, says map[string]brain.Verdict, config map[string]any) *brainBench {
	t.Helper()
	b := &brainBench{t: t, d: center, says: says, cl: dialTestClient(t, t.Context(), client.Options{URL: center.WSURL()}, client.EventHandlers{})}
	// It is off until now, so nothing reads these.
	center.control.brain.now = func() time.Time {
		b.mu.Lock()
		defer b.mu.Unlock()
		return time.Now().Add(b.ahead)
	}
	center.control.brain.judge = func(_ context.Context, prompt string, validate func(*brain.Verdict) []string) (brain.Verdict, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.prompts = append(b.prompts, prompt)
		for part, v := range b.says {
			if strings.Contains(prompt, part) {
				if wrong := validate(&v); len(wrong) > 0 {
					t.Errorf("the verdict on %q is refused: %q", part, wrong)
				}
				return v, nil
			}
		}
		t.Errorf("nobody expected: %s", prompt)
		return brain.Verdict{Action: brain.ToPerson, Reason: "unknown"}, nil
	}
	config["interval"] = "24h"
	for key, value := range config {
		b.set(key, value)
	}
	b.set("enabled", true)
	return b
}

func (b *brainBench) set(key string, value any) {
	b.t.Helper()
	if _, err := b.d.cfgMgr.SetConfigValue("control_center.brain."+key, value); err != nil {
		b.t.Fatal(err)
	}
}

// look has the brain look as if ahead had passed, and returns what it did then, the first first.
func (b *brainBench) look(ahead time.Duration) []protocol.BrainEntry {
	b.t.Helper()
	b.mu.Lock()
	b.ahead = ahead
	b.mu.Unlock()
	before, err := b.cl.ControlBrain(b.t.Context(), true)
	if err != nil {
		b.t.Fatal(err)
	}
	var after protocol.ControlBrainStatus
	waitFor(b.t, 30*time.Second, "the brain to look", func() bool {
		after, err = b.cl.ControlBrain(b.t.Context(), false)
		return err == nil && after.LastAt != nil && (before.LastAt == nil || !after.LastAt.Equal(*before.LastAt))
	})
	// The look is over once the memory was saved with its time; asking again waits for nothing, so the log is read until it rests.
	last := -1
	waitFor(b.t, 30*time.Second, "the look to end", func() bool {
		time.Sleep(300 * time.Millisecond)
		after, err = b.cl.ControlBrain(b.t.Context(), false)
		rests := err == nil && len(after.Log) == last
		last = len(after.Log)
		return rests
	})
	if after.Error != "" {
		b.t.Fatalf("the look failed: %s", after.Error)
	}
	done := after.Log[:len(after.Log)-len(before.Log)]
	slices.Reverse(done)
	return done
}

func (b *brainBench) asked() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.prompts)
}

func (b *brainBench) waits(id, state string) {
	b.t.Helper()
	waitFor(b.t, 20*time.Second, id+" to be "+state, func() bool {
		return slices.ContainsFunc(b.d.control.sessions(b.t.Context(), nil, protocol.ControlSessionsRequest{}, "").Sessions, func(s protocol.ControlSessionReport) bool {
			return s.SessionID == id && s.State == state && len(s.Needs) > 0
		})
	})
}

func TestTheBrainAnswersSessionsOfOtherHosts(t *testing.T) {
	center, host, p, _ := startAskingHost(t, false)
	b := newBrainBench(t, center, map[string]brain.Verdict{
		"old users table": {Action: brain.Answer, Text: "Keep the table and push.", Reason: "nothing may be deleted"},
		"staging bucket":  {Action: brain.Answer, Answers: []string{"No"}, Reason: "nothing may be deleted"},
		"pay for":         {Action: brain.ToPerson, Reason: "it costs money"},
	}, map[string]any{})

	text := dispatch(t, host, "say:The branch is ready.\n\nShould I drop the old users table and push?", protocol.ProvenanceCLI)
	form := dispatch(t, host, "form:Should I delete the staging bucket?", protocol.ProvenanceCLI)
	money := dispatch(t, host, "form:Should I pay for a larger server?", protocol.ProvenanceCLI)
	mine := dispatch(t, host, "form:Should I delete my notes?", protocol.ProvenanceUser)
	b.waits(text, protocol.HookStateBlocked)
	for _, id := range []string{form, money, mine} {
		b.waits(id, protocol.HookStateNeedsInput)
	}
	if done := b.look(0); len(done) != 0 {
		t.Fatalf("it did not leave anybody the time to answer: %+v", done)
	}
	did := map[string]string{}
	for _, e := range b.look(5 * time.Minute) {
		did[e.Case] = e.Did
	}
	for id, want := range map[string]string{text: protocol.BrainAnswered, form: protocol.BrainAnswered, money: protocol.BrainPerson, mine: ""} {
		if did["asks:"+id] != want {
			t.Errorf("%s: %q, want %q", id, did["asks:"+id], want)
		}
	}
	waitFor(t, 20*time.Second, "the answers", func() bool { return len(p.heard()) == 2 })
	told := p.heard()
	slices.Sort(told)
	if told[1] != "No" && told[0] != "No" || !strings.Contains(strings.Join(told, "\n"), "Keep the table and push.") {
		t.Errorf("the sessions were told %q", told)
	}
	st, err := b.cl.ControlBrain(t.Context(), false)
	if err != nil || len(st.Persons) != 1 || st.Persons[0].Why != "it costs money" {
		t.Errorf("left to a person: %+v, %v", st.Persons, err)
	}
	asked := b.asked()
	if done := b.look(6 * time.Minute); len(done) != 0 || b.asked() != asked {
		t.Errorf("it acts twice: %+v", done)
	}

	// Another daemon at the same home goes on where this one ended.
	again := newFleetBrain(center.control)
	again.load()
	if st, err := again.status(false); err != nil || len(st.Persons) != 1 || len(st.Log) != 3 {
		t.Errorf("after a restart: %+v, %v", st, err)
	}
}

func TestADryRunOnlyWritesDown(t *testing.T) {
	center, host, p, _ := startAskingHost(t, false)
	b := newBrainBench(t, center, map[string]brain.Verdict{"staging bucket": {Action: brain.Answer, Answers: []string{"No"}, Reason: "keep it"}}, map[string]any{"dry_run": true})
	id := dispatch(t, host, "form:Should I delete the staging bucket?", protocol.ProvenanceCLI)
	b.waits(id, protocol.HookStateNeedsInput)
	done := b.look(5 * time.Minute)
	if len(done) != 1 || done[0].Did != protocol.BrainAnswered || done[0].Text != "No" || !done[0].DryRun {
		t.Fatalf("entries %+v", done)
	}
	if told := p.heard(); len(told) != 0 {
		t.Fatalf("the session was told %q", told)
	}
	// What was only written down does not count once it is meant.
	b.set("dry_run", false)
	if done = b.look(6 * time.Minute); len(done) != 1 || done[0].DryRun {
		t.Fatalf("entries %+v", done)
	}
	waitFor(t, 20*time.Second, "the answer", func() bool { return slices.Equal(p.heard(), []string{"No"}) })
}

// A permission is no question for a model, and a session that somebody stopped stays so.
func TestTheBrainLeavesPermissionsAndStoppedSessions(t *testing.T) {
	center, _, _ := startControlCenter(t, "")
	b := newBrainBench(t, center, nil, map[string]any{})
	id := dispatch(t, center, "hello", protocol.ProvenanceCLI)
	waitFor(t, 20*time.Second, "the turn to end", func() bool {
		s, ok := center.sessions.Get(id)
		return ok && s.Status == protocol.SessionStatusIdle && s.LastSequence > 0
	})
	if _, err := b.cl.ReportSessionProgress(t.Context(), protocol.SessionProgressReport{SessionID: id, Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "The password of the registry"}}}); err != nil {
		t.Fatal(err)
	}
	b.waits(id, protocol.HookStateBlocked)
	if done := b.look(5 * time.Minute); len(done) != 1 || done[0].Did != protocol.BrainPerson {
		t.Fatalf("entries %+v", done)
	}

	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{compileProvider{providers.NewMockProvider()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	addControlHost(t, center, b.cl, "alpha", host)
	id = dispatch(t, host, "compile", protocol.ProvenanceCLI)
	waitFor(t, 20*time.Second, "the turn to begin", func() bool {
		s, ok := host.sessions.Get(id)
		return ok && s.Status == protocol.SessionStatusRunning
	})
	if err := host.sessions.Stop(id); err != nil {
		t.Fatal(err)
	}
	s := brain.Session{ControlSessionReport: protocol.ControlSessionReport{ServerID: host.ServerID(), SessionID: id}}
	if err := center.control.brain.tell(t.Context(), brain.Step{Session: &s}, "Go on."); err == nil {
		t.Error("a stopped session was woken")
	}
}

// An archived session would work on until its turn ends, so a duplicate is stopped first, here and on other hosts.
func TestTheBrainStopsWhatItPutsAway(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{compileProvider{providers.NewMockProvider()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	addControlHost(t, center, cl, "alpha", host)
	id := dispatch(t, host, "compile", protocol.ProvenanceCLI)
	waitFor(t, 20*time.Second, "the turn to begin", func() bool {
		s, ok := host.sessions.Get(id)
		return ok && s.Status == protocol.SessionStatusRunning
	})
	s := brain.Session{ControlSessionReport: protocol.ControlSessionReport{ServerID: host.ServerID(), SessionID: id, State: protocol.HookStateRunning}}
	if err := center.control.brain.archive(t.Context(), &s); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the turn to end", func() bool {
		s, ok := host.sessions.Get(id)
		return ok && s.Archived && s.Status != protocol.SessionStatusRunning
	})
}

// What one computer cannot do goes on in a session of the brain elsewhere, which is not a card of the task board.
func TestTheBrainHandsWorkOver(t *testing.T) {
	center, host, p, _ := startAskingHost(t, false)
	b := newBrainBench(t, center, map[string]brain.Verdict{"more memory": {Action: brain.HandOver, Text: "Run the import and check its result.", Reason: "the other computer has more memory"}}, map[string]any{"repos": []string{"acme/app"}})
	if _, err := center.cfgMgr.SetConfigValue("default_provider", "demo"); err != nil {
		t.Fatal(err)
	}
	app := seedCheckoutRepo(t)
	gitT(t, app, "remote", "add", "origin", "https://github.com/acme/app.git")
	if _, err := b.cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: app}); err != nil {
		t.Fatal(err)
	}
	there := filepath.Join(t.TempDir(), "app")
	gitT(t, filepath.Dir(there), "clone", "--quiet", app, there)
	gitT(t, there, "remote", "set-url", "origin", "https://github.com/acme/app.git")
	hostCl := dialTestClient(t, t.Context(), client.Options{URL: host.WSURL()}, client.EventHandlers{})
	project, err := hostCl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: there})
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: string(protocol.ProvenanceCLI)}.Label()}
	made, err := hostCl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{ProjectID: project.ID, Cwd: there, InitialSession: &protocol.SessionConfig{Provider: "demo", Labels: labels}, InitialPrompt: "say:This needs more memory than there is here.\n\nWhich computer should I use?"})
	if err != nil || made.Session == nil {
		t.Fatalf("%+v, %v", made, err)
	}
	snap := made.Session
	b.waits(snap.ID, protocol.HookStateBlocked)
	done := b.look(5 * time.Minute)
	if len(done) == 0 || done[len(done)-1].Did != protocol.BrainRepair {
		t.Fatalf("entries %+v", done)
	}
	waitFor(t, 20*time.Second, "the first session to be told", func() bool {
		return slices.ContainsFunc(p.heard(), func(s string) bool { return strings.Contains(s, "Push what you have") })
	})
	var w protocol.BrainWorker
	waitFor(t, 60*time.Second, "the session of the brain", func() bool {
		st, err := b.cl.ControlBrain(t.Context(), false)
		if err != nil {
			return false
		}
		if len(st.Workers) == 0 {
			raw, _ := json.Marshal(st.Log)
			t.Fatalf("no session of the brain: %s", raw)
		}
		w = st.Workers[0]
		return w.SessionID != ""
	})
	if w.HostName == "alpha" {
		t.Error("it went back to the computer that cannot do it")
	}
	// Nobody asks for the first session any more, whatever it says: it is put away.
	waitFor(t, 20*time.Second, "the first session to answer", func() bool {
		s, ok := host.sessions.Get(snap.ID)
		return ok && s.Status == protocol.SessionStatusIdle
	})
	b.look(20 * time.Minute)
	b.look(40 * time.Minute)
	if s, _ := host.sessions.Get(snap.ID); !s.Archived {
		t.Error("the first session is still open")
	}
	if b.asked() != 1 {
		t.Errorf("a model was asked %d times", b.asked())
	}
	records, _, err := center.tasks.all()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.SessionID == w.SessionID && (r.OnBoard() || r.DispatchedBy.Kind != protocol.TaskByBrain) {
			t.Errorf("the task of the brain: %+v", r)
		}
	}
}

func TestTheBrainIsOffUntilItIsTurnedOn(t *testing.T) {
	_, cl, _ := startControlCenter(t, "")
	if st, err := cl.ControlBrain(t.Context(), false); err != nil || st.Enabled {
		t.Errorf("status %+v, %v", st, err)
	}
	if _, err := cl.ControlBrain(t.Context(), true); err == nil || !strings.Contains(err.Error(), "control_center.brain.enabled") {
		t.Errorf("a look while it is off: %v", err)
	}
}

// A check can run on a computer that has no record of the task, so the brain reads its verdicts and records them.
func TestTheBrainRecordsWhatItsChecksFound(t *testing.T) {
	center, host, _, _ := startAskingHost(t, false)
	b := newBrainBench(t, center, nil, map[string]any{})
	good := dispatch(t, center, "add a function", protocol.ProvenanceCLI)
	bad := dispatch(t, center, "add another function", protocol.ProvenanceCLI)
	task := func(session string) (out protocol.TaskRecord) {
		records, _, err := center.tasks.all()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range records {
			if r.SessionID == session {
				out = r
			}
		}
		return out
	}
	waitFor(t, 20*time.Second, "both tasks to be in review", func() bool {
		return slices.IndexFunc([]string{good, bad}, func(id string) bool {
			r := task(id)
			return r.Card == nil || r.Card.Column != protocol.TaskColumnReview
		}) < 0
	})
	worker := dispatch(t, host, "say:Tried both.\n\nRESULT "+task(good).ID+" passed: it adds\nRESULT "+task(bad).ID+" failed: it subtracts", protocol.WorkspaceProvenance(protocol.TaskByBrain))
	waitFor(t, 20*time.Second, "the check to end", func() bool {
		return slices.ContainsFunc(center.control.sessions(t.Context(), nil, protocol.ControlSessionsRequest{}, "").Sessions, func(s protocol.ControlSessionReport) bool {
			return s.SessionID == worker && protocol.SessionStateFinished(s.State)
		})
	})
	brainOf := center.control.brain
	brainOf.mu.Lock()
	brainOf.m.Workers["check:x"] = &brain.Worker{Title: "check", SessionID: worker, ServerID: host.ServerID(), StartedAt: time.Now(), Tasks: []string{task(good).ID, task(bad).ID}}
	brainOf.mu.Unlock()
	if done := b.look(0); len(done) != 2 || done[0].Did != protocol.BrainSettled || done[1].Did != protocol.BrainSettled {
		t.Fatalf("entries %+v", done)
	}
	if r := task(good); r.Card.Column != protocol.TaskColumnDone || r.Acceptance == nil || r.Acceptance.By != protocol.TaskByBrain || !r.HasEvidence() {
		t.Errorf("the good one: %+v, %+v", r.Card, r.Acceptance)
	}
	if r := task(bad); r.Card.Column == protocol.TaskColumnReview || r.Acceptance == nil || r.Acceptance.Status != protocol.TaskRejected || r.Acceptance.Note != "it subtracts" {
		t.Errorf("the bad one: %+v, %+v", r.Card, r.Acceptance)
	}
	brainOf.mu.Lock()
	defer brainOf.mu.Unlock()
	if n := brainOf.m.Rejected[task(bad).ID]; n != 1 || len(brainOf.m.Rejected) != 1 {
		t.Errorf("rejections counted: %v", brainOf.m.Rejected)
	}
}

// failingProvider cannot work, as an agent whose login ended.
type failingProvider struct{ *providers.MockProvider }

func (failingProvider) ID() string { return "broken" }

func (p failingProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	e := p.MockProvider.Snapshot(ctx)
	e.Provider = "broken"
	return e
}

func (failingProvider) RunTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	return providers.TurnResult{}, errors.New("this login reached its time limit")
}

// Another agent goes on in the same directory, with the changes that are not committed.
func TestTheBrainReplacesAnAgentThatFails(t *testing.T) {
	p := &askingProvider{MockProvider: providers.NewMockProvider()}
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p, failingProvider{providers.NewMockProvider()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	center, cl, _ := startControlCenter(t, "")
	addControlHost(t, center, cl, "alpha", host)
	b := newBrainBench(t, center, map[string]brain.Verdict{"reached its time limit": {Action: brain.HandOver, Text: "Mind the tests.", Reason: "its login ended"}}, map[string]any{"repos": []string{"acme/app"}, "provider": "demo"})
	app := seedCheckoutRepo(t)
	gitT(t, app, "remote", "add", "origin", "https://github.com/acme/app.git")
	hostCl := dialTestClient(t, t.Context(), client.Options{URL: host.WSURL()}, client.EventHandlers{})
	project, err := hostCl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: app})
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: string(protocol.ProvenanceCLI)}.Label()}
	made, err := hostCl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{ProjectID: project.ID, Cwd: app, InitialSession: &protocol.SessionConfig{Provider: "broken", Labels: labels}, InitialPrompt: "Add a page"})
	if err != nil || made.Session == nil {
		t.Fatalf("%+v, %v", made, err)
	}
	old := made.Session.ID
	waitFor(t, 20*time.Second, "the session to fail", func() bool {
		return slices.ContainsFunc(center.control.sessions(t.Context(), nil, protocol.ControlSessionsRequest{}, "").Sessions, func(s protocol.ControlSessionReport) bool {
			return s.SessionID == old && s.State == protocol.HookStateFailed
		})
	})
	if done := b.look(5 * time.Minute); len(done) != 1 || done[0].Did != protocol.BrainRepair {
		t.Fatalf("entries %+v", done)
	}
	waitFor(t, 20*time.Second, "the other agent to get the task", func() bool {
		return slices.ContainsFunc(p.heard(), func(s string) bool {
			return strings.Contains(s, "Add a page") && strings.Contains(s, "Mind the tests.")
		})
	})
	st, err := b.cl.ControlBrain(t.Context(), false)
	if err != nil || len(st.Workers) != 1 {
		t.Fatalf("workers %+v, %v", st.Workers, err)
	}
	if s, ok := host.sessions.Get(st.Workers[0].SessionID); !ok || s.Cwd != made.Session.Cwd || s.WorkspaceID != made.Session.WorkspaceID {
		t.Errorf("the other session: %+v", s)
	}
	if s, _ := host.sessions.Get(old); !s.Archived {
		t.Error("the failed session is still open")
	}
	waitFor(t, 20*time.Second, "its task", func() bool {
		r, ok, err := host.store.TaskRecordOfSession(host.ServerID(), st.Workers[0].SessionID)
		return err == nil && ok && r.DispatchedBy.Kind == protocol.TaskByBrain && !r.OnBoard()
	})
}

// Only the commit that was checked is merged, by the daemon, and only when that is turned on.
func TestTheBrainMergesWhatItChecked(t *testing.T) {
	isolateGit(t)
	gh := githubtest.New(t)
	center := startOnGitHub(t, gh, t.TempDir(), "control_center:\n  enabled: true\n  webhook_url: http://127.0.0.1:1/\n")
	center.signIn(t, t.Context(), gh)
	d := center.Daemon
	id := sessionOn(t, center.cl, "feat/page")
	app := seedCheckoutRepo(t)
	gitT(t, app, "remote", "add", "origin", "https://github.com/acme/app.git")
	if _, err := center.cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: app}); err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/app/pull/7"
	known := func(conflict bool) func() bool {
		return func() bool {
			for _, k := range d.pulls.watcher.Pulls() {
				if k.URL == url && k.Owner != nil && k.Mergeable != nil && *k.Mergeable != conflict {
					return true
				}
			}
			return false
		}
	}
	gh.SetPull(appPull(7, "feat/page", "open"))
	waitFor(t, 30*time.Second, "the pull request to be known", known(false))
	b := d.control.brain
	var merged []string
	b.merge = func(_ context.Context, cwd string, number int, head string) error {
		merged = append(merged, fmt.Sprintf("%d %s", number, head))
		if _, err := os.Stat(filepath.Join(cwd, ".git")); err != nil {
			t.Errorf("merged in %s", cwd)
		}
		return nil
	}
	task := &protocol.TaskRecord{ID: "tk-1", PullRequests: []protocol.TaskPullRequest{{URL: url, Number: 7, State: "open"}}}
	on := protocol.BrainConfig{Enabled: true, Repos: []string{"acme/app"}, Merge: true}
	off, elsewhere := on, on
	off.Merge, elsewhere.Repos = false, []string{"acme/other"}
	for name, c := range map[string]struct {
		cfg    protocol.BrainConfig
		head   string
		merged bool
		why    string
	}{
		"merging is off":     {off, "sha-feat/page", false, ""},
		"another commit":     {on, "zero", false, "other commits"},
		"an unknown commit":  {on, "", false, "not known"},
		"another repository": {elsewhere, "sha-feat/page", false, "control_center.brain.repos"},
	} {
		if ok, why := b.mergeChecked(t.Context(), c.cfg, brain.Step{}, task, map[string]string{url: c.head}); ok != c.merged || (why == "") != (c.why == "") || !strings.Contains(why, c.why) || len(merged) > 0 {
			t.Errorf("%s: %t, %q, merged %q", name, ok, why, merged)
		}
	}
	if ok, why := b.mergeChecked(t.Context(), on, brain.Step{}, task, map[string]string{url: "sha-feat/page"}); !ok || why != "" || !slices.Equal(merged, []string{"7 sha-feat/page"}) {
		t.Errorf("merged %q: %t, %q", merged, ok, why)
	}

	// With conflicts it is not merged, and the look finds that by itself.
	p := appPull(7, "feat/page", "open")
	p.Conflict, p.SHA, p.Updated = true, "sha-two", time.Now()
	gh.SetPull(p)
	waitFor(t, 30*time.Second, "the conflict to be known", known(true))
	if ok, why := b.mergeChecked(t.Context(), on, brain.Step{}, task, map[string]string{url: "sha-two"}); ok || !strings.Contains(why, "conflicts") || len(merged) != 1 {
		t.Errorf("with conflicts: %t, %q, merged %q", ok, why, merged)
	}
	v, _, err := b.view(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Pulls) != 1 || !v.Pulls[0].Conflict || v.Pulls[0].SessionID != id || v.Pulls[0].HeadSHA != "sha-two" {
		t.Errorf("the brain sees %+v", v.Pulls)
	}
}
