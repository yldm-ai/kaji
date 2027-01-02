//go:build !js

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// receiverBench is a webhook address behind which a receiver can be stopped and started again.
type receiverBench struct {
	t    *testing.T
	path string
	url  string
	mu   sync.Mutex
	r    *eventhooks.Receiver
}

func newReceiverBench(t *testing.T) *receiverBench {
	b := &receiverBench{t: t, path: filepath.Join(t.TempDir(), "events.jsonl")}
	b.start()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.r == nil {
			// As when nothing listens: no answer.
			panic(http.ErrAbortHandler)
		}
		b.r.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.Close(); b.stop() })
	b.url = srv.URL
	return b
}

func (b *receiverBench) start() {
	b.t.Helper()
	r, err := eventhooks.OpenReceiver(b.path, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		b.t.Fatal(err)
	}
	b.mu.Lock()
	b.r = r
	b.mu.Unlock()
}

func (b *receiverBench) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.r != nil {
		b.r.Close()
		b.r = nil
	}
}

func (b *receiverBench) bodies() (out []string) {
	b.t.Helper()
	data, err := os.ReadFile(b.path)
	if err != nil {
		b.t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		var l struct{ Body string }
		if !strings.HasSuffix(line, "\n") {
			break
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			b.t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, l.Body)
	}
	return out
}

func (b *receiverBench) wait(what string, want func(protocol.HookEvent) bool) (got protocol.HookEvent) {
	b.t.Helper()
	defer func() {
		if b.t.Failed() {
			b.t.Logf("the file has:\n%s", strings.Join(b.bodies(), "\n"))
		}
	}()
	waitFor(b.t, 40*time.Second, what, func() bool {
		for _, body := range b.bodies() {
			var ev protocol.HookEvent
			if err := json.Unmarshal([]byte(body), &ev); err != nil {
				b.t.Fatal(err)
			}
			if want(ev) {
				got = ev
				return true
			}
		}
		return false
	})
	return got
}

func (b *receiverBench) waitType(typ string) protocol.HookEvent {
	b.t.Helper()
	return b.wait(typ, func(ev protocol.HookEvent) bool { return ev.Type == typ })
}

type fakeNodeTokens struct{}

func (fakeNodeTokens) Issue(context.Context, string, string, float64) (cloud.Token, error) {
	return cloud.Token{Key: "sk-node-secret"}, nil
}

func (fakeNodeTokens) Revoke(context.Context, string) error { return nil }

// Each event a manager was missing is made by what it is about, goes through a daemon and its webhook and is in the file of a receiver. After restarts of both sides nothing is there twice and the numbers of each stream go on.
func TestControlEventsReachTheReceiverOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	// The disk of the home and that of the test files are then the same one.
	t.Setenv("HOME", t.TempDir())
	recv := newReceiverBench(t)
	machine := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	home, cache := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(cache, "big"), make([]byte, 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+recv.url+"\ncloud:\n  aws:\n    daily_budget_usd: 10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	full := resources.DefaultThresholds()
	full.DiskEnter, full.DiskSevere, full.DiskExit = 1<<62, 1<<62, 1<<62
	start := func() (*Daemon, *client.Client) {
		mock := providers.NewMockProvider()
		mock.StepDelay = time.Millisecond
		d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{mock}, GCBuildCaches: []string{cache}, ResourceThresholds: &full, Cloud: &CloudOptions{
			PollInterval: 50 * time.Millisecond,
			Open:         func(string, map[string]string) (cloud.Provider, error) { return &nodeProvider, nil },
			Installable:  func(string) error { return nil },
			Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
			Run:          func(context.Context, sshtunnel.Target, string) (string, error) { return "", nil },
			Tokens:       fakeNodeTokens{},
			HostURL:      func(string) string { return machine.WSURL() },
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d, dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	}
	d, cl := start()

	// host disk severe with what fills it
	ev := recv.waitType(protocol.HookHostPressure)
	if use := ev.Host.DiskUse; ev.Host.Level != protocol.PressureSevere || len(use) == 0 || use[0].Kind != protocol.DiskUseCache || use[0].Bytes != 8<<20 || !strings.Contains(ev.Summary, "the most is in "+use[0].Path) {
		t.Errorf("disk: %+v, %q", ev.Host, ev.Summary)
	}

	// session completed with its result and pull request
	const pull = "https://github.com/acme/app/pull/7"
	id := runTurn(t, d, "hello")
	ev = recv.wait("the reply as the result", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookSessionIdle && ev.Session.ID == id })
	if ev.Result == nil || ev.Result.Summary == "" || !strings.Contains(ev.Summary, "Result: ") {
		t.Errorf("result: %+v, %q", ev.Result, ev.Summary)
	}
	reported := resultOf(protocol.SessionSnapshot{LastAssistantText: "Bye."}, protocol.ControlSession{State: protocol.HookStateDone, Progress: &protocol.SessionProgress{Phase: protocol.PhaseDone, Activity: "Login works", PullRequest: pull}})
	if reported == nil || reported.Summary != "Login works" || len(reported.PullRequests) != 1 || reported.PullRequests[0] != pull {
		t.Errorf("reported result: %+v", reported)
	}

	// a question that nobody answers for ten minutes
	asks := runTurn(t, d, "ask me a question")
	recv.wait("the question", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionQuestion && ev.Session.ID == asks
	})
	d.control.tick(time.Now().Add(9 * time.Minute))
	d.control.tick(time.Now().Add(11 * time.Minute))
	ev = recv.waitType(protocol.HookSessionStuck)
	if ev.Session.ID != asks || ev.Stuck == nil || ev.Stuck.Reason != protocol.StuckNoAnswer || len(ev.Needs) == 0 {
		t.Errorf("escalation: %+v", ev)
	}

	// credentials of a link, and of a cloud node
	link, err := cl.CreateControlLink(ctx, protocol.CreateControlLinkRequest{Name: "phone"})
	if err != nil {
		t.Fatal(err)
	}
	about := func(typ, id string) func(protocol.HookEvent) bool {
		return func(ev protocol.HookEvent) bool { return ev.Type == typ && ev.Auth.ID == id }
	}
	if ev = recv.wait("the link", about(protocol.HookAuthIssued, link.Principal.ID)); ev.Auth.ExpiresAt == nil || !strings.Contains(ev.Summary, "phone was issued") {
		t.Errorf("issued: %+v, %q", ev.Auth, ev.Summary)
	}
	if err := cl.RevokePrincipal(ctx, link.Principal.ID); err != nil {
		t.Fatal(err)
	}
	if ev = recv.wait("its end", about(protocol.HookAuthRevoked, link.Principal.ID)); !strings.Contains(ev.Summary, "phone was revoked") {
		t.Errorf("revoked: %q", ev.Summary)
	}
	if err := cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": "AKIA", "secretAccessKey": "s3cret"}}); err != nil {
		t.Fatal(err)
	}
	order := func(name, image string) protocol.CloudNode {
		t.Helper()
		q, err := cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Name: name, Image: image}})
		if err != nil {
			t.Fatal(err)
		}
		n, err := cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	node := func(typ, name string) protocol.HookEvent {
		t.Helper()
		return recv.wait(typ+" of "+name, func(ev protocol.HookEvent) bool { return ev.Type == typ && ev.Cloud.Name == name })
	}
	order("builder", protocol.CloudStockImage)
	node(protocol.HookCloudCreated, "builder")
	node(protocol.HookCloudReady, "builder")
	if err := cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: "builder", Force: true}); err != nil {
		t.Fatal(err)
	}
	if ev = node(protocol.HookCloudDestroyed, "builder"); ev.Cloud.CostUSD == nil || *ev.Cloud.CostUSD <= 0 || *ev.Cloud.CostUSD > 0.1 || !strings.Contains(ev.Summary, "It has cost ") {
		t.Errorf("destroyed: %+v, %q", ev.Cloud, ev.Summary)
	}
	// The daemon behind this one has no EveryAPI, so the node gets its token and loses it again.
	signed := "kaji-node-" + order("signed", "").ID
	recv.wait("the node's token", about(protocol.HookAuthIssued, signed))
	recv.wait("the end of the node's token", about(protocol.HookAuthRevoked, signed))
	node(protocol.HookCloudDestroyed, "signed")

	d.hostEvents.cloudRefused("aws", "AWS", errors.New("the credentials for AWS belong to account 222222222222"))
	if ev = recv.wait("the key of the wrong account", about(protocol.HookAuthExpired, "aws")); ev.Auth.Kind != protocol.AuthCloud || ev.Severity != protocol.SeverityError || !strings.Contains(ev.Summary, "the sign-in to AWS has ended or is refused") || !strings.Contains(ev.Summary, "222222222222") {
		t.Errorf("refused: %+v, %q, %q", ev.Auth, ev.Severity, ev.Summary)
	}

	// the budget is used up
	now := time.Now()
	if err := d.store.SetCloudRate("old", "aws", now, 1e6); err != nil {
		t.Fatal(err)
	}
	if err := d.store.SetCloudRate("old", "aws", now.Add(time.Minute), 0); err != nil {
		t.Fatal(err)
	}
	d.hostEvents.check(ctx, now.Add(2*time.Minute))
	recv.wait("the budget", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookCloudBudget && ev.Cloud.Percent == 100
	})

	// a rollout fails, as `kaji rollout` records it
	if err := rolloutlog.Append(home, protocol.HookRolloutFailed, protocol.HookRollout{Commit: "abc", Version: "9.9.9", Error: "the host did not answer"}); err != nil {
		t.Fatal(err)
	}
	if ev = recv.waitType(protocol.HookRolloutFailed); ev.Rollout.Error == "" {
		t.Errorf("rollout: %+v", ev.Rollout)
	}

	// The receiver restarts, gets all of it again and keeps nothing twice.
	waitFor(t, 20*time.Second, "all events to be delivered", func() bool { return d.control.sender.Delivery().Waiting == 0 })
	recv.stop()
	before := recv.bodies()
	recv.start()
	for _, body := range before {
		resp, err := http.Post(recv.url, "application/json", strings.NewReader(body))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("a replay was answered with %v, %v", resp, err)
		}
		_ = resp.Body.Close()
	}
	if after := recv.bodies(); len(after) != len(before) {
		t.Errorf("%d events became %d after a replay", len(before), len(after))
	}

	// What happens while the receiver is away arrives once it is back, over a restart of the daemon as well.
	recv.stop()
	if _, err := cl.CreateControlLink(ctx, protocol.CreateControlLinkRequest{Name: "tablet"}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, _ = start()
	recv.start()
	recv.wait("the event of the outage", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookAuthIssued && strings.Contains(ev.Auth.Name, "tablet")
	})
	last := runTurn(t, d, "hello again")
	recv.wait("an event after both restarts", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionIdle && ev.Session.ID == last
	})

	// What asks for somebody and what else is important have streams of their own.
	type numbers struct {
		sequence int64
		hosts    map[string]int64
	}
	ids, streams := map[string]bool{}, map[string]*numbers{}
	for i, body := range recv.bodies() {
		if strings.Contains(body, "sk-node-secret") || strings.Contains(body, link.Token) {
			t.Errorf("an event has a credential: %s", body)
		}
		var ev protocol.HookEvent
		if err := json.NewDecoder(bytes.NewReader([]byte(body))).Decode(&ev); err != nil {
			t.Fatal(err)
		}
		last := streams[ev.Stream]
		if last == nil {
			last = &numbers{hosts: map[string]int64{}}
			streams[ev.Stream] = last
		}
		sequence, ofHost := ev.Sequence-last.sequence, ev.HostSequence-last.hosts[ev.ServerID]
		// During the outage events let each other by, which takes new numbers.
		if ids[ev.ID] || ev.Stream == "" || sequence < 1 || ofHost < 1 || i < len(before) && (sequence != 1 || ofHost != 1) {
			t.Errorf("event %d, %s: id %s, stream %s, sequence %d after %d, of the host %d after %d", i, ev.Type, ev.ID, ev.Stream, ev.Sequence, last.sequence, ev.HostSequence, last.hosts[ev.ServerID])
		}
		ids[ev.ID], last.sequence, last.hosts[ev.ServerID] = true, ev.Sequence, ev.HostSequence
	}
	if len(streams) != 3 {
		t.Errorf("%d streams, want one of the questions, one of the other important events and one of the rest", len(streams))
	}
}

var nodeProvider fakeCloudProvider

func TestDiskUseNamesTheWorkspace(t *testing.T) {
	d, cl, _ := startControlCenter(t, "[host.pressure]")
	d.opts.GCBuildCaches = []string{}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "video"), make([]byte, 64<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	use := d.diskUse(t.Context(), dir)
	if len(use) < 2 || use[0].Kind != protocol.DiskUseWorkspace || use[0].WorkspaceID == "" || use[0].Bytes < 64<<20 || use[1].Kind != protocol.DiskUseHome {
		t.Fatalf("disk use = %+v", use)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if use := d.diskUse(ended, dir); len(use) != 0 {
		t.Errorf("measured without time: %+v", use)
	}
}

// An event gets from a daemon to the output of a reader within 5 seconds and once, however often the receiver and the reader restart.
func TestControlEventReachesTheReaderOnce(t *testing.T) {
	recv := newReceiverBench(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+recv.url+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	open := func() *eventhooks.Follower {
		f, err := eventhooks.OpenFollower(recv.path, recv.path+".cursor")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(f.Close)
		return f
	}
	seen := map[string]int{}
	poll := func(f *eventhooks.Follower) {
		t.Helper()
		if err := f.Poll(time.Now(), func(e eventhooks.FollowedEvent) error { seen[e.Event.ID]++; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	f := open()
	res, err := d.control.test(t.Context(), "")
	if err != nil || res.Error != "" {
		t.Fatalf("%+v, %v", res, err)
	}
	waitFor(t, 5*time.Second, "the test event", func() bool { poll(f); return seen[res.Event.ID] == 1 })
	id := runTurn(t, d, "hello")
	idle := recv.wait("the end of the turn", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionIdle && ev.Session.ID == id
	})
	waitFor(t, 5*time.Second, "the end of the turn at the reader", func() bool { poll(f); return seen[idle.ID] == 1 })
	waitFor(t, 5*time.Second, "all events to be delivered", func() bool { return d.control.sender.Delivery().Waiting == 0 })
	if l := d.control.sender.Delivery().Latency; l == nil || l.Count == 0 || l.MaxMillis > 5000 {
		t.Errorf("latency = %+v", l)
	}
	poll(f)
	for range 2 {
		f.Close()
		recv.stop()
		recv.start()
		f = open()
		poll(f)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("event %s was handed on %d times", id, n)
		}
	}
}

// The question of a session is with the reader within 5 seconds, although the receiver took an event before it and never answers that one.
func TestQuestionReachesTheReaderPastAStuckEvent(t *testing.T) {
	recv := newReceiverBench(t)
	release, stuck := make(chan struct{}), make(chan struct{}, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Webhook-Event") != protocol.HookSessionCreated {
			recv.r.ServeHTTP(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		stuck <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+srv.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	f, err := eventhooks.OpenFollower(recv.path, recv.path+".cursor")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	id := runTurn(t, d, "ask me a question")
	select {
	case <-stuck:
	case <-time.After(5 * time.Second):
		t.Fatal("the receiver did not get the event that it holds")
	}
	var took time.Duration
	waitFor(t, 20*time.Second, "the question", func() bool {
		if err := f.Poll(time.Now(), func(e eventhooks.FollowedEvent) error {
			if e.Event.Type == protocol.HookSessionQuestion && e.Event.Session.ID == id {
				took = time.Since(e.Event.Time)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return took > 0
	})
	t.Logf("the question took %s", took)
	if took > 5*time.Second {
		t.Errorf("the question took %s", took)
	}
	if n := d.control.sender.Delivery().Waiting; n == 0 {
		t.Error("nothing was stuck")
	}
}

// A control-center restart may restore the same backlog summary more than once.
// It must not replay that noise ahead of a fresh question, and answering the
// question must produce one resolved event with the original wait details.
func TestFreshQuestionBeatsReplayedBacklogAndResolves(t *testing.T) {
	recv := newReceiverBench(t)
	home := t.TempDir()
	old := time.Now().UTC().Add(-2 * time.Hour)
	backlog := &protocol.HookBacklog{Count: 3, Types: map[string]int{protocol.HookSessionIdle: 3}, From: old, To: old.Add(time.Minute)}
	queued := []protocol.HookEvent{
		{ID: "replayed-backlog-1", Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "old-control", Backlog: backlog},
		{ID: "replayed-backlog-2", Type: protocol.HookEventsBacklog, Time: time.Now().UTC(), ServerID: "old-control", Backlog: backlog},
	}
	b, err := json.Marshal(queued)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "control-webhook-queue.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n  webhook_url: "+recv.url+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	id := runTurn(t, d, "ask me a question")
	question := recv.wait("the fresh question", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionQuestion && ev.Session != nil && ev.Session.ID == id
	})
	if question.HostName == "" || question.Session.ID != id || question.NeedsInputSince == nil || len(question.Needs) == 0 || question.Needs[0].AgeSeconds < 0 || question.Needs[0].AgeSeconds > 2 {
		t.Fatalf("question metadata = %+v", question)
	}

	snap, ok := d.sessions.Get(id)
	if !ok || len(snap.PendingQuestions) != 1 {
		t.Fatalf("session = %+v, want one question", snap)
	}
	answers := map[string]string{}
	for _, q := range snap.PendingQuestions[0].Questions {
		answers[cmp.Or(q.Header, q.Question)] = q.Options[0].Label
	}
	if err := d.sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: snap.PendingQuestions[0].ID, Answers: answers}); err != nil {
		t.Fatal(err)
	}
	resolved := recv.wait("the resolved event", func(ev protocol.HookEvent) bool {
		return ev.Type == protocol.HookSessionResolved && ev.Session != nil && ev.Session.ID == id
	})
	if resolved.PreviousState != protocol.HookStateNeedsInput || resolved.NeedsInputSince == nil || len(resolved.Needs) == 0 {
		t.Fatalf("resolved = %+v", resolved)
	}

	waitFor(t, 5*time.Second, "the restored queue to drain", func() bool { return d.control.sender.Delivery().Waiting == 0 })
	var backlogCount int
	var questionAt, backlogAt = -1, -1
	for i, body := range recv.bodies() {
		var ev protocol.HookEvent
		if err := json.Unmarshal([]byte(body), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == protocol.HookEventsBacklog {
			backlogCount++
			if backlogAt < 0 {
				backlogAt = i
			}
		}
		if ev.ID == question.ID {
			questionAt = i
		}
	}
	if backlogCount != 1 || questionAt < 0 || backlogAt < 0 || questionAt > backlogAt {
		t.Fatalf("question at %d, backlog at %d, backlog count %d", questionAt, backlogAt, backlogCount)
	}
}
