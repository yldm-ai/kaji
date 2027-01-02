//go:build !js && !ios && !android

package rollout

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// testFleet is a control computer with one other host. Each field breaks one thing.
type testFleet struct {
	nodes   []protocol.CloudNode
	runs    string // the version on the cloud node
	calls   []string
	session string

	notCovered, failedNode, lostHost, oldVersion, wrongAnswer, silent bool

	// pool is a node of the cloud pool that is offline once the canary runs, and removed the ID of a host that is gone by then.
	pool    bool
	removed string
	// others is the number of further hosts, which stay online.
	others  int
	install []Result
	broken  []string // agents that the canary breaks
	noAgent bool
	// defaultMode is the mode in which the agents start, or "" for full access.
	defaultMode string
	// lateModes leaves the modes of the agents out until a session was started.
	lateModes bool
	// startMode is the mode in which the canary starts a session; nil does it right. looks counts the sessions.
	startMode func(f *testFleet, as protocol.ClientType, mode string) (string, error)
	looks     int

	// asked are the turns with their sessions, and running the sessions with a turn that does not end and that no agent worker has, which keeps the daemon from being replaced.
	asked   []string
	running map[string]bool
	// turn is what comes of a turn in one of the sessions that live through the update, or of the new one after it; nil answers.
	turn func(provider, session string) error
	// absent is an agent that the node does not have.
	absent string

	// cloud is what the control computer says about its accounts, stuck those whose machines stay booting, and lateFailure those whose machines start and fail then.
	cloud              protocol.CloudStatus
	stuck, lateFailure []string
	// noTools are accounts whose machines do not get their tools.
	noTools []string
}

func (f *testFleet) Status(context.Context) (protocol.ControlStatus, error) {
	st := protocol.ControlStatus{Hosts: []protocol.ControlHost{{Name: "control", Online: true}, {HostID: "mini", Name: "mini", Online: !f.lostHost || f.runs != "0.2.0.171"}, {HostID: "laptop", Name: "laptop"}}}
	if f.pool {
		st.Hosts = append(st.Hosts, protocol.ControlHost{HostID: "cloud-p1", Name: "gcp-p1", Online: f.runs != "0.2.0.171"})
	}
	for i := range f.others {
		name := fmt.Sprintf("other-%d", i)
		st.Hosts = append(st.Hosts, protocol.ControlHost{HostID: name, Name: name, Online: true})
	}
	if f.runs == "0.2.0.171" {
		st.Hosts = slices.DeleteFunc(st.Hosts, func(h protocol.ControlHost) bool { return h.HostID != "" && h.HostID == f.removed })
	}
	for _, n := range f.nodes {
		st.Hosts = append(st.Hosts, protocol.ControlHost{HostID: n.HostID, Name: n.Spec.Name, Online: true, Version: f.runs})
	}
	return st, nil
}

func (f *testFleet) Cloud(context.Context) (protocol.CloudStatus, error) {
	st := protocol.CloudStatus{Nodes: slices.Clone(f.nodes), Providers: f.cloud.Providers, Pool: f.cloud.Pool}
	// It is ready at the next look.
	for i := range f.nodes {
		switch n := &f.nodes[i]; {
		case slices.Contains(f.stuck, n.Spec.AccountRef()):
			n.Phase, n.Detail = protocol.CloudNodeBooting, "Waiting for the machine to start"
			continue
		case slices.Contains(f.noTools, n.Spec.AccountRef()):
			if n.InstallingTools {
				n.Phase, n.Error = protocol.CloudNodeFailed, "it printed nothing for 5m0s"
			} else {
				n.Phase, n.InstallingTools = protocol.CloudNodeInstalling, true
			}
			continue
		case slices.Contains(f.lateFailure, n.Spec.AccountRef()):
			if n.Phase == protocol.CloudNodeInstalling {
				n.Phase, n.Error = protocol.CloudNodeFailed, "no agent provider works"
			} else {
				n.Phase = protocol.CloudNodeInstalling
			}
			continue
		}
		if f.nodes[i].Phase = protocol.CloudNodeReady; f.failedNode {
			f.nodes[i].Phase, f.nodes[i].Error = protocol.CloudNodeFailed, "no capacity"
		}
	}
	return st, nil
}

func (f *testFleet) Create(_ context.Context, name, account string) (protocol.CloudNode, error) {
	f.calls = append(f.calls, strings.TrimSpace("create "+name+" "+account))
	if f.notCovered {
		return protocol.CloudNode{}, errors.New("the pool is off")
	}
	n := protocol.CloudNode{ID: "n1", HostID: "cloud-n1", Phase: protocol.CloudNodeCreating, Spec: protocol.CloudNodeSpec{Provider: account, Name: name, InstanceType: "e2-standard-4", Zone: "z"}}
	f.nodes, f.runs = append(f.nodes, n), "0.2.0.170"
	return n, nil
}

func (f *testFleet) Destroy(ctx context.Context, id string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.calls = append(f.calls, "destroy "+id)
	f.nodes = slices.DeleteFunc(f.nodes, func(n protocol.CloudNode) bool { return n.ID == id })
	return nil
}

func (f *testFleet) Install(_ context.Context, _ string, b Build) Result {
	if len(f.running) > 0 {
		return Result{Outcome: Waiting, Detail: "1 running session turn"}
	}
	if len(f.install) > 0 {
		res := f.install[0]
		f.install = f.install[1:]
		if res.Outcome != Rolled {
			return res
		}
	}
	if !f.oldVersion {
		f.runs = b.Version
	}
	return Result{Outcome: Rolled, From: "0.2.0.170", Version: b.Version}
}

func (f *testFleet) Providers(context.Context, string) ([]protocol.ProviderSnapshotEntry, error) {
	list := []protocol.ProviderSnapshotEntry{{Provider: "demo", Enabled: true, Status: protocol.ProviderStatusReady}, {Provider: "cursor", Enabled: true, Status: protocol.ProviderStatusUnavailable}}
	for _, p := range []string{"everyapi-claude", "everyapi-codex"} {
		e := protocol.ProviderSnapshotEntry{Provider: p, Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: f.agentMode(), Modes: []protocol.SessionMode{{ID: "build"}, {ID: "full-access"}}}
		if f.lateModes && f.looks == 0 {
			e.Modes = nil
		}
		if f.noAgent || f.runs == "0.2.0.171" && slices.Contains(f.broken, p) {
			e.Status, e.Error = protocol.ProviderStatusError, "crashed"
		}
		if p != f.absent {
			list = append(list, e)
		}
	}
	return list, nil
}

func (f *testFleet) agentMode() string { return cmp.Or(f.defaultMode, "full-access") }

func (f *testFleet) StartMode(_ context.Context, _ string, as protocol.ClientType, _, mode string) (string, error) {
	f.looks++
	if f.startMode != nil {
		return f.startMode(f, as, mode)
	}
	return cmp.Or(mode, f.agentMode()), nil
}

// askedMu guards what the agents that are asked at the same time change in a testFleet.
var askedMu sync.Mutex

// Ask calls the session of the check "session" se-1, and the others old or new after the daemon that they begin with.
func (f *testFleet) Ask(ctx context.Context, _, provider, prompt string) (string, string, error) {
	askedMu.Lock()
	id := "new-" + provider
	if f.runs == "0.2.0.170" {
		id = "old-" + provider
	} else if f.session == "" {
		id, f.session = "se-1", "se-1"
	}
	askedMu.Unlock()
	answer, err := f.answer(ctx, provider, id, prompt)
	return id, answer, err
}

func (f *testFleet) Again(ctx context.Context, _, session, prompt string) (string, error) {
	_, provider, _ := strings.Cut(session, "-")
	return f.answer(ctx, provider, session+" again", prompt)
}

var errAgentHangs = errors.New("the agent hangs")

func (f *testFleet) answer(ctx context.Context, provider, session, prompt string) (string, error) {
	askedMu.Lock()
	f.asked = append(f.asked, session)
	askedMu.Unlock()
	if f.turn != nil && session != "se-1" {
		err := f.turn(provider, session)
		if errors.Is(err, errAgentHangs) {
			askedMu.Lock()
			f.running = map[string]bool{session: true}
			askedMu.Unlock()
			<-ctx.Done()
			return "", ctx.Err()
		}
		if err != nil {
			return "", err
		}
	}
	if f.wrongAnswer {
		return "I cannot do that", nil
	}
	return prompt[strings.LastIndex(prompt, " ")+1:] + "\n", nil
}

func (f *testFleet) Stop(_ context.Context, _, session string) error {
	askedMu.Lock()
	defer askedMu.Unlock()
	delete(f.running, session)
	return nil
}

func (f *testFleet) Events(_ context.Context, req protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error) {
	res := protocol.ControlEventsResponse{Stream: "s", After: 7, At: time.Now()}
	if req.Stream == "" || f.silent {
		return res, nil
	}
	for _, id := range []string{"se-other", f.session} {
		data, err := json.Marshal(protocol.HookEvent{Type: protocol.HookSessionIdle, Time: time.Now(), Session: &protocol.HookSession{ID: id}})
		if err != nil {
			return res, err
		}
		res.Events = append(res.Events, protocol.ControlJournalEvent{At: time.Now(), Event: data})
	}
	return res, nil
}

func TestACanaryIsTriedOnANewCloudHost(t *testing.T) {
	// 0.2.5.122 was released like this: the app could choose the mode that asks, and its sessions ran with full access.
	appIsNotHeard := func(f *testFleet, as protocol.ClientType, mode string) (string, error) {
		if as == protocol.ClientDesktop {
			mode = ""
		}
		return cmp.Or(mode, f.agentMode()), nil
	}
	alwaysAsks := func(_ *testFleet, _ protocol.ClientType, mode string) (string, error) {
		return cmp.Or(mode, "default"), nil
	}
	atFirst := func(f *testFleet, _ protocol.ClientType, mode string) (string, error) {
		switch {
		case f.looks == 1:
			return "", errors.New("the connection broke off")
		case f.looks == 3 && mode == "":
			return "default", nil
		}
		return cmp.Or(mode, f.agentMode()), nil
	}
	choiceLostOnce := func(f *testFleet, _ protocol.ClientType, mode string) (string, error) {
		if f.looks == 1 {
			mode = ""
		}
		return cmp.Or(mode, f.agentMode()), nil
	}
	ownName := func(f *testFleet, _ protocol.ClientType, mode string) (string, error) {
		if mode == "default" {
			mode = "build"
		}
		return cmp.Or(mode, f.agentMode()), nil
	}
	leftover := protocol.CloudNode{ID: "n0", HostID: "cloud-n0", Phase: protocol.CloudNodeReady, Spec: protocol.CloudNodeSpec{Name: "canary-0-2-0-169"}}
	users := protocol.CloudNode{ID: "u1", HostID: "cloud-u1", Phase: protocol.CloudNodeReady, Spec: protocol.CloudNodeSpec{Name: "canary-of-mine"}}
	for name, c := range map[string]struct {
		fleet testFleet
		// failed is the check that ends it, and why a part of its detail. Without them it passes.
		failed, why string
		kept        bool // no node was created
	}{
		"passes":                      {},
		"the node is busy at first":   {fleet: testFleet{install: []Result{{Outcome: Waiting, Detail: "busy"}, {Outcome: Rolled}}}},
		"a leftover node goes":        {fleet: testFleet{nodes: []protocol.CloudNode{leftover, users}}},
		"an idle node is destroyed":   {fleet: testFleet{pool: true, removed: "cloud-p1"}},
		"no budget":                   {testFleet{notCovered: true}, CheckHost, "the pool is off", true},
		"the machine does not come":   {testFleet{failedNode: true}, CheckHost, "no capacity", false},
		"no agent on the node":        {testFleet{noAgent: true}, CheckHost, "no agent works", false},
		"the build crashes":           {testFleet{install: []Result{{Outcome: Failed, Detail: "crashed"}}}, CheckInstall, "crashed", false},
		"the node keeps a newer one":  {testFleet{install: []Result{{Outcome: Current, Version: "0.2.0.180"}}}, CheckInstall, "0.2.0.180", false},
		"the node is out of reach":    {testFleet{install: slices.Repeat([]Result{{Outcome: Waiting, Detail: "no route"}}, 1000)}, CheckInstall, "no route", false},
		"another version runs there":  {testFleet{oldVersion: true}, CheckOnline, "runs 0.2.0.170", false},
		"a host goes offline":         {testFleet{lostHost: true}, CheckOnline, "missing mini", false},
		"a cloud node goes offline":   {testFleet{pool: true}, CheckOnline, "missing gcp-p1", false},
		"one of many goes offline":    {fleet: testFleet{lostHost: true, others: 2}},
		"two of many go offline":      {testFleet{lostHost: true, pool: true, others: 2}, CheckOnline, "missing gcp-p1, mini", false},
		"and not the node itself":     {testFleet{oldVersion: true, lostHost: true, others: 2}, CheckOnline, "runs 0.2.0.170", false},
		"a host is removed":           {testFleet{removed: "mini"}, CheckOnline, "missing mini", false},
		"an agent stops working":      {testFleet{broken: []string{"everyapi-codex"}}, CheckProviders, "everyapi-codex (error crashed)", false},
		"the agents ask by default":   {fleet: testFleet{defaultMode: "default"}},
		"and call it by their name":   {fleet: testFleet{defaultMode: "build", startMode: alwaysAsks}},
		"a wrong default at first":    {fleet: testFleet{startMode: atFirst}},
		"a choice is lost once":       {testFleet{startMode: choiceLostOnce}, CheckModes, `everyapi-claude, started in the mode default by the client desktop, runs in the mode "full-access", not "default"`, false},
		"the modes are known late":    {fleet: testFleet{lateModes: true, startMode: ownName}},
		"the app is not heard":        {testFleet{startMode: appIsNotHeard}, CheckModes, `everyapi-claude, started in the mode default by the client desktop, runs in the mode "full-access", not "default"`, false},
		"all sessions ask":            {testFleet{startMode: alwaysAsks}, CheckModes, `started without a mode by the client desktop, runs in the mode "default", not "full-access"`, false},
		"the session answers nothing": {testFleet{wrongAnswer: true}, CheckSession, "I cannot", false},
		"the event does not arrive":   {testFleet{silent: true}, CheckHook, "told of no end of se-1", false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, notes := &c.fleet, 0
				a := Accept(t.Context(), f, Build{Version: "0.2.0.171"}, func(Acceptance) { notes++ })
				if a.Accepts("0.2.0.171") != (c.failed == "") || a.Accepts("0.2.0.172") {
					t.Fatalf("%+v", a)
				}
				if last := a.Checks[len(a.Checks)-1]; c.failed != "" && (last.Passed || last.Name != c.failed || !strings.Contains(a.Failure(), c.why)) {
					t.Fatalf("ended with %+v, want %s: %s", last, c.failed, c.why)
				}
				if want := len(a.Checks) + min(len(a.Recorded), 1); notes != want || (len(a.Recorded) > 0) != (c.failed == "") {
					t.Errorf("%d notes of %d checks and %d recorded results", notes, len(a.Checks), len(a.Recorded))
				}
				// Whatever happened, no machine goes on costing money, and nobody else's goes away.
				for _, n := range f.nodes {
					if n.ID != "u1" {
						t.Errorf("%s is left", n.ID)
					}
				}
				if got := slices.Contains(f.calls, "destroy n1"); got == c.kept {
					t.Errorf("calls %q", f.calls)
				}
				if f.nodes != nil && len(f.nodes) == 0 && name == "a leftover node goes" {
					t.Error("the user's node was destroyed")
				}
			})
		})
	}
}

// TestTheAnswersAcrossTheUpdateAreOnlyRecorded: whatever becomes of them, the version is accepted and its host goes away.
func TestTheAnswersAcrossTheUpdateAreOnlyRecorded(t *testing.T) {
	claude := func(err error, sessions ...string) func(string, string) error {
		return func(provider, session string) error {
			if provider == protocol.EveryAPIClaudeProviderID && slices.Contains(sessions, strings.Replace(session, "-"+provider, "", 1)) {
				return err
			}
			return nil
		}
	}
	gone := errors.New("no such conversation")
	for name, c := range map[string]struct {
		fleet testFleet
		// line is what is said of Claude Code, and asked its turns.
		line   string
		asked  []string
		within time.Duration
	}{
		"it goes on":               {testFleet{}, "passed: old-everyapi-claude answered in 0s before the update and in 0s after it", []string{"old", "old again"}, time.Minute},
		"no answer after it":       {testFleet{turn: claude(gone, "old again", "new")}, "FAILED: old-everyapi-claude answered in 0s before the update and not after it: no such conversation; nor did a new session: no such conversation", []string{"old", "old again", "new"}, time.Minute},
		"it fails once":            {testFleet{turn: claude(gone, "old again")}, "passed: old-everyapi-claude answered in 0s before the update and not after it: no such conversation; new-everyapi-claude, a new session, answered in 0s", []string{"old", "old again", "new"}, time.Minute},
		"no answer before it":      {testFleet{turn: claude(gone, "old")}, "not checked: before the update: no such conversation", []string{"old"}, time.Minute},
		"it hangs before it":       {testFleet{turn: claude(errAgentHangs, "old")}, "not checked: before the update: no answer within 1m30s", []string{"old"}, 2 * time.Minute},
		"it hangs after it":        {testFleet{turn: claude(errAgentHangs, "old again", "new")}, "FAILED: old-everyapi-claude answered in 0s before the update and not after it: no answer within 1m30s; nor did a new session: no answer within 1m15s", []string{"old", "old again", "new"}, 4 * time.Minute},
		"the host has no such one": {testFleet{absent: protocol.EveryAPIClaudeProviderID}, "not checked: before the update: it was not ready", nil, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, began := &c.fleet, time.Now()
				a := Accept(t.Context(), f, Build{Version: "0.2.0.171"}, func(Acceptance) {})
				if !a.Accepts("0.2.0.171") || len(a.Checks) != len(AcceptanceChecks) || len(f.nodes) != 0 {
					t.Fatalf("%+v, nodes %v", a, f.nodes)
				}
				lines := a.Lines()[len(a.Checks):]
				if want := "recorded, not required: everyapi-claude " + c.line; len(lines) != 2 || lines[0] != want || !strings.HasPrefix(lines[1], "recorded, not required: everyapi-codex passed: old-everyapi-codex ") {
					t.Errorf("recorded %q, want %s", lines, want)
				}
				var asked []string
				for _, s := range f.asked {
					if strings.Contains(s, "claude") {
						asked = append(asked, strings.Replace(s, "-everyapi-claude", "", 1))
					}
				}
				if !slices.Equal(asked, c.asked) {
					t.Errorf("asked %q, want %q", asked, c.asked)
				}
				if took := time.Since(began); took > c.within {
					t.Errorf("it took %s", took)
				}
			})
		})
	}
}

// What is cut off while the answers are recorded was accepted before, and no failure of an agent is recorded.
func TestACutOffRecordingSaysNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		f := &testFleet{turn: func(_, session string) error {
			if strings.HasSuffix(session, "again") {
				cancel()
				return errAgentHangs
			}
			return nil
		}}
		if a := Accept(ctx, f, Build{Version: "0.2.0.171"}, func(Acceptance) {}); !a.Accepts("0.2.0.171") || a.Recorded != nil || len(f.nodes) != 0 {
			t.Fatalf("%+v, nodes %v", a, f.nodes)
		}
	})
}

func TestACutOffAcceptanceDestroysItsHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &testFleet{install: slices.Repeat([]Result{{Outcome: Waiting}}, 100)}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if a := Accept(ctx, f, Build{Version: "0.2.0.171"}, func(Acceptance) {}); a.Accepts("0.2.0.171") || len(f.nodes) != 0 {
			t.Fatalf("%+v, nodes %v", a, f.nodes)
		}
	})
}

// channelTarget notes the order in which a build goes through the channels.
type channelTarget struct {
	fakeTarget
	steps *[]string
	// uploadFails and promoteFails are how many tries fail.
	uploadFails, promoteFails int
	// queue is how long the rest of a release waits for its build slot.
	queue time.Duration
}

func (c *channelTarget) try(what string, fails *int, b Build) error {
	if *fails > 0 {
		*fails--
		return errors.New("offline")
	}
	*c.steps = append(*c.steps, what+" "+b.Commit)
	return nil
}
func (c *channelTarget) Complete(ctx context.Context, b Build) (Build, error) {
	select {
	case <-time.After(c.queue):
		return b, nil
	case <-ctx.Done():
		return b, ctx.Err()
	}
}
func (c *channelTarget) Upload(ctx context.Context, b Build) error {
	if end, ok := ctx.Deadline(); !ok || time.Until(end) != uploadTimeout {
		return fmt.Errorf("the upload has %v, not %v", time.Until(end), uploadTimeout)
	}
	return c.try("canary", &c.uploadFails, b)
}
func (c *channelTarget) Promote(ctx context.Context, b Build) error {
	if end, ok := ctx.Deadline(); !ok || time.Until(end) != uploadTimeout {
		return fmt.Errorf("the promotion has %v, not %v", time.Until(end), uploadTimeout)
	}
	return c.try("release", &c.promoteFails, b)
}

type stepNode struct {
	recorder
	steps *[]string
}

func (n *stepNode) Roll(ctx context.Context, b Build, retry, watch bool) Result {
	res := n.recorder.Roll(ctx, b, retry, watch)
	if res.Outcome == Rolled {
		*n.steps = append(*n.steps, "host "+b.Commit)
	}
	return res
}

func TestACanaryBecomesAReleaseBeforeAnyHostGetsIt(t *testing.T) {
	for name, c := range map[string]struct {
		uploadFails, promoteFails int
		queue                     time.Duration
		hostFails                 int
		refused                   bool
		noAcceptance              bool
		want                      string
		events                    []string
	}{
		"accepted":               {want: "[canary c1 try c1 release c1 host c1]", events: []string{protocol.HookReleasePublished, protocol.HookRolloutDone}},
		"GitHub is out of reach": {uploadFails: 3, want: "[canary c1 try c1 release c1 host c1]", events: []string{protocol.HookReleasePublished, protocol.HookRolloutDone}},
		"the tests of the clients hold the build slot": {queue: 2 * uploadTimeout, want: "[canary c1 try c1 release c1 host c1]", events: []string{protocol.HookReleasePublished, protocol.HookRolloutDone}},
		"the promotion is repeated":                    {promoteFails: 3, want: "[canary c1 try c1 release c1 host c1]", events: []string{protocol.HookReleasePublished, protocol.HookRolloutDone}},
		"no cloud host at first":                       {hostFails: 2, want: "[canary c1 try c1 try c1 try c1 release c1 host c1]", events: []string{protocol.HookReleasePublished, protocol.HookRolloutDone}},
		"never a cloud host":                           {hostFails: 1000, want: "[canary c1" + strings.Repeat(" try c1", hostTries) + "]", events: []string{protocol.HookRolloutFailed}},
		"refused":                                      {refused: true, want: "[canary c1 try c1]", events: []string{protocol.HookRolloutFailed}},
		"nothing can try it":                           {noAcceptance: true, want: "[canary c1]", events: []string{protocol.HookRolloutFailed}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir, steps, told := t.TempDir(), []string{}, &toldEvents{}
				f := &fixture{head: "c0", nodes: []Node{&stepNode{steps: &steps}}}
				r := told.runner(f.runner(t, dir))
				r.Target = &channelTarget{steps: &steps, uploadFails: c.uploadFails, promoteFails: c.promoteFails, queue: c.queue}
				r.Accept = func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
					steps = append(steps, "try "+b.Commit)
					if st := state(t, dir).Rollout; st.Phase != PhaseCanary || publication(t, dir).Channel() != ChannelCanary {
						t.Errorf("tried in phase %s", st.Phase)
					}
					if c.hostFails > 0 {
						c.hostFails--
						return Acceptance{Version: b.Version, Checks: []Check{{Name: CheckHost, Detail: "install: no capacity"}}}
					}
					if c.refused {
						return Acceptance{Version: b.Version, Checks: []Check{{Name: CheckHost, Passed: true}, {Name: CheckInstall, Detail: "crashed"}}}
					}
					return accepted(ctx, b, note)
				}
				if c.noAcceptance {
					r.Accept = nil
				}
				watchWith(t, r, func() {
					pause(time.Second)
					f.head = "c1"
					pause(hostTries * hostRetry)
				})
				if got := fmt.Sprint(steps); got != c.want {
					t.Errorf("%s, want %s", got, c.want)
				}
				st, pub := state(t, dir), publication(t, dir)
				if released := slices.Contains(c.events, protocol.HookReleasePublished); released != (pub.Channel() == ChannelRelease) || released != (st.Rollout.Phase == PhaseDone) || !released && st.Rollout.Phase != PhaseFailed || st.Pending != nil {
					t.Errorf("rollout %+v, publication %+v", st.Rollout, pub)
				}
				for _, ev := range []string{protocol.HookReleasePublished, protocol.HookRolloutDone, protocol.HookRolloutFailed} {
					if slices.Contains(told.types, ev) != slices.Contains(c.events, ev) {
						t.Errorf("told %v, want of the end %v", told.types, c.events)
					}
				}
				if i := slices.Index(told.types, protocol.HookRolloutFailed); c.refused && (!strings.Contains(told.events[i].Error, "install: crashed") || told.events[i].Version != "v-c1") {
					t.Errorf("reported %+v", told.events[i])
				}
			})
		})
	}
}

func TestANewerCommitDoesNotWaitForTheCloudHostOfTheLastOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		steps := []string{}
		f := &fixture{head: "c0", nodes: []Node{&stepNode{steps: &steps}}}
		r := f.runner(t, t.TempDir())
		r.Target = &channelTarget{steps: &steps}
		r.Accept = func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
			steps = append(steps, "try "+b.Commit)
			if b.Commit == "c1" {
				return Acceptance{Version: b.Version, Checks: []Check{{Name: CheckHost, Detail: "no capacity"}}}
			}
			return accepted(ctx, b, note)
		}
		watchWith(t, r, func() {
			pause(time.Second)
			f.head = "c1"
			pause(hostRetry / 2)
			f.head = "c2"
			pause(hostRetry / 2)
		})
		if want := "[canary c1 try c1 canary c2 try c2 release c2 host c2]"; fmt.Sprint(steps) != want {
			t.Errorf("%v, want %s", steps, want)
		}
	})
}

// One moment without a network costs no build that passed its checks. Only an outage that lasts lets a newer commit go first.
func TestAFailedPublicationIsRepeatedBeforeANewerCommit(t *testing.T) {
	const both = " try c2 release c2 host c2]"
	for name, c := range map[string]struct {
		uploadFails, promoteFails int
		want                      string
	}{
		"one upload":           {uploadFails: 1, want: "[canary c1 try c1 release c1 host c1 canary c2" + both},
		"one promotion":        {promoteFails: 1, want: "[canary c1 try c1 release c1 host c1 canary c2" + both},
		"uploads for longer":   {uploadFails: remoteTries + 1, want: "[canary c2" + both},
		"promotion for longer": {promoteFails: remoteTries + 1, want: "[canary c1 try c1 canary c2" + both},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				steps := []string{}
				f := &fixture{head: "c0", nodes: []Node{&stepNode{steps: &steps}}}
				r := f.runner(t, t.TempDir())
				r.Retry = time.Minute
				r.Target = &channelTarget{steps: &steps, uploadFails: c.uploadFails, promoteFails: c.promoteFails}
				r.Accept = func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
					steps = append(steps, "try "+b.Commit)
					return accepted(ctx, b, note)
				}
				watchWith(t, r, func() {
					pause(time.Second)
					f.head = "c1"
					// c1 is built and its first call has failed by now. The next one is due in less than a minute.
					pause(r.Quiet + 30*time.Second)
					f.head = "c2"
					pause(time.Hour)
				})
				if got := fmt.Sprint(steps); got != c.want {
					t.Errorf("%s, want %s", got, c.want)
				}
			})
		})
	}
}

// A watch that ends while a canary is tried goes on with it, and one that passed is not tried twice.
func TestARestartGoesOnWithTheCanary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, steps := t.TempDir(), []string{}
		f := &fixture{head: "c0", nodes: []Node{&stepNode{steps: &steps}}}
		target := &channelTarget{steps: &steps, promoteFails: 1000}
		watch := func(accept func(context.Context, Build, func(Acceptance)) Acceptance) {
			r := f.runner(t, dir)
			r.Target, r.Accept = target, func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
				steps = append(steps, "try "+b.Commit)
				return accept(ctx, b, note)
			}
			watchWith(t, r, func() {
				pause(time.Second)
				f.head = "c1"
				pause(10 * time.Minute)
			})
		}
		watch(func(ctx context.Context, b Build, _ func(Acceptance)) Acceptance {
			<-ctx.Done()
			return Acceptance{Version: b.Version, Checks: []Check{{Name: CheckHost, Detail: "cut off"}}}
		})
		if ro := state(t, dir).Rollout; !ro.unfinished() || state(t, dir).Pending == nil {
			t.Fatalf("%+v", ro)
		}
		watch(accepted)
		target.promoteFails = 0
		watch(accepted)
		if want := "[canary c1 try c1 try c1 release c1 host c1]"; fmt.Sprint(steps) != want {
			t.Errorf("%v, want %s", steps, want)
		}
	})
}

// A state of a version that brought builds to the hosts first can have one that is no release yet.
func TestAResumedRolloutIsReleasedFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		steps := []string{}
		f := &fixture{head: "c1", nodes: []Node{&stepNode{steps: &steps}}}
		r := f.runner(t, t.TempDir())
		r.Target = &channelTarget{steps: &steps}
		r.state = State{Head: "c1", Rollout: &Rollout{Commit: "c1", Version: "v-c1", Phase: PhaseWaiting}}
		if err := r.step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if want := "[canary c1 release c1 host c1]"; fmt.Sprint(steps) != want {
			t.Errorf("%v, want %s", steps, want)
		}
	})
}

type channels struct{ promoted []string }

func (*channels) Canary(_ context.Context, version string) (Build, error) {
	if version != "0.2.0.171" {
		return Build{}, errors.New("not published")
	}
	return Build{Version: version, Commit: "c1"}, nil
}

func (c *channels) Promote(_ context.Context, b Build) error {
	c.promoted = append(c.promoted, b.Version)
	return nil
}

func TestAPublishedCanaryIsPromotedOnceItPassed(t *testing.T) {
	refused := func(_ context.Context, b Build, _ func(Acceptance)) Acceptance {
		return Acceptance{Version: b.Version, Checks: []Check{{Name: CheckHost, Detail: "no budget"}}}
	}
	silentAgent := func(ctx context.Context, b Build, note func(Acceptance)) Acceptance {
		a := accepted(ctx, b, note)
		a.Recorded = []Check{{Name: "everyapi-claude", Detail: "no answer"}}
		note(a)
		return a
	}
	for _, c := range []struct {
		version, event, why string
		accept              func(context.Context, Build, func(Acceptance)) Acceptance
	}{
		{"0.2.0.171", protocol.HookReleasePublished, "", silentAgent},
		{"0.2.0.171", protocol.HookRolloutFailed, "no budget", refused},
		{"0.2.0.172", "", "not published", accepted},
	} {
		ch, told, logged := &channels{}, "", []string(nil)
		_, err := PromoteCanary(t.Context(), ch, c.version, c.accept, func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }, func(event string, _ protocol.HookRollout) { told += event })
		if (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) || told != c.event || (len(ch.promoted) == 1) != (c.why == "") {
			t.Errorf("%s: %v, told %q, promoted %v", c.version, err, told, ch.promoted)
		}
		// A result that does not count is logged once like the others, and refuses nothing.
		if want := "recorded, not required: everyapi-claude FAILED: no answer"; c.why == "" && (len(logged) != len(AcceptanceChecks)+1 || logged[len(logged)-1] != want) {
			t.Errorf("logged %q, want %q at the end", logged, want)
		}
	}
}

// TestCanaryGoesToTheNextCloud: a machine that does not start says nothing about the canary, and another cloud may have one that does.
func TestCanaryGoesToTheNextCloud(t *testing.T) {
	account := func(id string, configured bool) protocol.CloudProvider {
		return protocol.CloudProvider{ID: id, Configured: configured}
	}
	cloud := protocol.CloudStatus{
		Providers: []protocol.CloudProvider{account("aws", true), account("gcp", true), account("azure", false)},
		Pool: protocol.CloudPoolStatus{Accounts: []string{"aws", "azure", "gcp"}, Tiers: []protocol.CloudTier{
			{Tier: protocol.TaskTierLight, Account: "azure"}, {Tier: protocol.TaskTierStandard, Account: "aws"}, {Tier: protocol.TaskTierStandard, Account: "azure"}, {Tier: protocol.TaskTierStandard, Account: "gcp"},
		}},
	}
	const node = "canary-0-2-0-171"
	for name, c := range map[string]struct {
		fleet  testFleet
		calls  []string
		passed bool
		want   string
		within time.Duration
	}{
		"Google Cloud first": {testFleet{}, []string{"create " + node + " gcp", "destroy n1"}, true, "", 5 * time.Minute},
		"then the next":      {testFleet{stuck: []string{"gcp"}}, []string{"create " + node + " gcp", "destroy n1", "create " + node + " aws", "destroy n1"}, true, "", 25 * time.Minute},
		"none":               {testFleet{stuck: []string{"gcp", "aws"}}, []string{"create " + node + " gcp", "destroy n1", "create " + node + " aws", "destroy n1"}, false, "aws: the machine did not start within 20m0s: booting: Waiting for the machine to start", 45 * time.Minute},
		"no tools":           {testFleet{noTools: []string{"gcp"}}, []string{"create " + node + " gcp", "destroy n1", "create " + node + " aws", "destroy n1"}, true, "", 5 * time.Minute},
		"it started":         {testFleet{lateFailure: []string{"gcp"}}, []string{"create " + node + " gcp", "destroy n1"}, false, "gcp: the node is failed: no agent provider works", 5 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &c.fleet
				f.cloud = cloud
				began := time.Now()
				a := Accept(t.Context(), f, Build{Version: "0.2.0.171"}, func(Acceptance) {})
				if !slices.Equal(f.calls, c.calls) {
					t.Fatalf("calls = %q, want %q", f.calls, c.calls)
				}
				if a.Accepts("0.2.0.171") != c.passed || !c.passed && !strings.Contains(a.Failure(), c.want) {
					t.Fatalf("failure = %q", a.Failure())
				}
				if took := time.Since(began); took > c.within {
					t.Fatalf("it took %s", took)
				}
			})
		})
	}
}
