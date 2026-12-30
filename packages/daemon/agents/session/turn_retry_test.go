//go:build !js

package session

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// retryTry is what the agent does in one try of a turn.
type retryTry struct {
	say, tool   string
	err         error
	undelivered []string
	// cost is what the try costs, which the agent adds to where the counter stood.
	cost float64
	// forgets marks the conversation as one the agent cannot reopen.
	forgets bool
}

var errOverloaded = errors.New("API Error: 529 Overloaded")

// retryProvider plays tries one after the other and repeats the last one.
type retryProvider struct {
	turnLimitProvider
	tries []retryTry
	reqs  []providers.TurnRequest
}

func (p *retryProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	try := p.tries[min(len(p.reqs), len(p.tries)-1)]
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	if try.tool != "" {
		sink.OnToolCallStart(try.tool, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make"})
		if !strings.HasPrefix(try.tool, "open") {
			sink.OnToolCallUpdate(try.tool, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: "ok"})
		}
	}
	if try.say != "" {
		sink.OnAssistantDelta(try.say)
	}
	usage := protocol.SessionUsage{InputTokens: 100, OutputTokens: 10, TotalCostUSD: req.CostSoFar + try.cost}
	if try.cost > 0 {
		sink.OnUsage(usage)
	}
	handle := &protocol.SessionPersistenceHandle{Provider: "limit-test", ProviderSessionID: "native-1"}
	if try.forgets {
		handle.Metadata = map[string]any{"neverReopens": true}
	}
	return providers.TurnResult{
		Persistence: handle,
		Usage:       &usage,
		Undelivered: try.undelivered,
	}, try.err
}

func (p *retryProvider) requests() []providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]providers.TurnRequest(nil), p.reqs...)
}

func newRetryManager(t *testing.T, retries int, tries ...retryTry) (*Manager, *retryProvider) {
	t.Helper()
	p := &retryProvider{tries: tries}
	mgr, _ := newRewindTestManager(t, p)
	mgr.retryWait = func(int) time.Duration { return time.Millisecond }
	mgr.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{TurnRetries: retries} })
	return mgr, p
}

func retryRows(t *testing.T, mgr *Manager, id string) (retries []protocol.TurnRetry, all []string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, id) {
		if r.Item.Retry != nil {
			retries = append(retries, *r.Item.Retry)
		}
		text := string(r.Item.Type)
		if r.Item.Type == protocol.TimelineAssistantMessage {
			text += " " + r.Item.Text
		} else if r.Item.Type == protocol.TimelineToolCall {
			text += " " + string(r.Item.ToolStatus)
		}
		if r.Item.Streaming {
			text += " streaming"
		}
		all = append(all, text)
	}
	return retries, all
}

func TestTurnIsTriedAgainAfterPassingErrors(t *testing.T) {
	for _, c := range []struct {
		name    string
		tries   []retryTry
		prompts []string
		rows    []string
	}{
		{"nothing said yet: the prompt is sent again",
			[]retryTry{{err: errOverloaded}, {err: errOverloaded}, {say: "Done."}},
			[]string{"fix it", "fix it", "fix it"},
			[]string{"user_message", "notification", "notification", "assistant_message Done."}},
		{"cut off midway: the agent continues in rows of its own",
			[]retryTry{{say: "Working on", tool: "open-1", err: errors.New("stream disconnected before completion: error sending request")}, {say: "Done."}},
			[]string{"fix it", turnRetryPrompt},
			[]string{"user_message", "tool_call canceled", "assistant_message Working on", "notification", "assistant_message Done."}},
		{"a message the failed try did not take goes along until the agent answers",
			[]retryTry{{say: "Hm", err: errOverloaded, undelivered: []string{"and the tests"}}, {err: errOverloaded}, {say: "Done."}},
			[]string{"fix it", turnRetryPrompt + "\n\nand the tests", turnRetryPrompt + "\n\nand the tests"},
			[]string{"user_message", "assistant_message Hm", "notification", "notification", "assistant_message Done."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, p := newRetryManager(t, 5, c.tries...)
			ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || len(snap.QueuedMessages) != 0 {
				t.Fatalf("session = %s, error %q, queue %+v", snap.Status, snap.LastError, snap.QueuedMessages)
			}
			var prompts []string
			for i, r := range p.requests() {
				prompts = append(prompts, r.Prompt)
				if i > 0 && (r.Resume == nil || r.Resume.ProviderSessionID != "native-1" || r.TurnID != p.reqs[0].TurnID) {
					t.Errorf("try %d ran as turn %s in %+v", i+1, r.TurnID, r.Resume)
				}
			}
			if !reflect.DeepEqual(prompts, c.prompts) {
				t.Errorf("prompts = %q", prompts)
			}
			if _, rows := retryRows(t, mgr, ag.ID); !reflect.DeepEqual(rows, c.rows) {
				t.Errorf("rows = %q", rows)
			}
			if snap.Usage == nil || snap.Usage.InputTokens != 100*len(c.tries) || snap.Usage.OutputTokens != 10*len(c.tries) {
				t.Errorf("usage = %+v, want that of %d tries", snap.Usage, len(c.tries))
			}
		})
	}
}

// An agent that knows only what a try costs itself goes on counting where the try before it stopped.
func TestEachTryOfATurnAddsItsCost(t *testing.T) {
	mgr, p := newRetryManager(t, 5, retryTry{cost: 1, err: errOverloaded}, retryTry{cost: 1, err: errOverloaded}, retryTry{cost: 0.5, say: "Done."}, retryTry{cost: 0.25, say: "Done."})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and now?"})
	waitTurnFinished(t, mgr, ag.ID)
	var counters []float64
	for _, r := range p.requests() {
		counters = append(counters, r.CostSoFar)
	}
	if !reflect.DeepEqual(counters, []float64{0, 1, 2, 2.5}) {
		t.Errorf("the tries began at %v", counters)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Limits == nil || snap.Limits.CostUsedUSD != 2.75 || snap.Limits.CostUnknown {
		t.Errorf("limits = %+v", snap.Limits)
	}
	var replies []float64
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineAssistantMessage && r.Item.TurnUsage != nil {
			replies = append(replies, r.Item.TurnUsage.TotalCostUSD)
		}
	}
	if !reflect.DeepEqual(replies, []float64{2.5, 0.25}) {
		t.Errorf("the replies tell %v, want what each turn cost", replies)
	}
}

func TestTurnIsNotTriedAgain(t *testing.T) {
	for _, c := range []struct {
		name    string
		retries int
		try     retryTry
		runs    int
	}{
		{"turned off", 0, retryTry{err: errOverloaded}, 1},
		{"a refused login", 5, retryTry{err: errors.New("Failed to authenticate. API Error: 401 Service unavailable")}, 1},
		{"no credit left", 5, retryTry{err: errors.New("API Error: 429 insufficient_quota")}, 1},
		{"a used-up account", 5, retryTry{err: &providers.UsageLimitError{Message: "You've hit your limit"}}, 1},
		{"a rate limit without a reset", 2, retryTry{err: &providers.UsageLimitError{Message: "API Error: 429 Too many requests"}}, 3},
		{"still down after the last try", 2, retryTry{err: errOverloaded}, 3},
		{"a step forward in every try", 1, retryTry{tool: "call", err: errOverloaded}, 1 + turnRetryTotal},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, p := newRetryManager(t, c.retries, c.try)
			ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
			snap, _ := mgr.Get(ag.ID)
			if snap.Status != protocol.SessionStatusError || snap.LastError != c.try.err.Error() {
				t.Errorf("session = %s, error %q", snap.Status, snap.LastError)
			}
			if n := len(p.requests()); n != c.runs {
				t.Errorf("ran %d times, want %d", n, c.runs)
			}
			if retries, _ := retryRows(t, mgr, ag.ID); len(retries) != c.runs-1 {
				t.Errorf("retry rows = %+v", retries)
			}
		})
	}
}

// listedModels is a provider that lists models.
type listedModels struct {
	*retryProvider
	entry protocol.ProviderSnapshotEntry
}

func (p listedModels) Snapshot(context.Context) protocol.ProviderSnapshotEntry { return p.entry }

func TestLastErrorNamesAnUnlistedModel(t *testing.T) {
	models := []protocol.AgentModelDefinition{{ID: "small"}, {ID: "large-2", Aliases: []string{"large"}}}
	for model, c := range map[string]struct {
		entry protocol.ProviderSnapshotEntry
		named bool
	}{
		"other":   {protocol.ProviderSnapshotEntry{Models: models}, true},
		"small":   {protocol.ProviderSnapshotEntry{Models: models}, false},
		"large":   {protocol.ProviderSnapshotEntry{Models: models}, false},
		"default": {protocol.ProviderSnapshotEntry{Models: models}, false},
		"":        {protocol.ProviderSnapshotEntry{Models: models}, false},
		"pending": {protocol.ProviderSnapshotEntry{Models: models, CatalogPending: true}, false},
		"nothing": {protocol.ProviderSnapshotEntry{}, false},
	} {
		mgr, p := newRetryManager(t, 1, retryTry{err: errOverloaded})
		la := &liveSession{snap: protocol.SessionSnapshot{Model: model}}
		err := mgr.nameUnlistedModel(t.Context(), la, listedModels{p, c.entry}, errOverloaded)
		if !errors.Is(err, errOverloaded) || strings.Contains(err.Error(), "limit-test does not list the model "+model) != c.named || !providers.IsPassingError(err.Error()) {
			t.Errorf("%q: %v", model, err)
		}
	}
}

func TestWaitingToRetryKeepsTheSessionRunning(t *testing.T) {
	mgr, p := newRetryManager(t, 5, retryTry{err: errOverloaded}, retryTry{say: "Done."})
	mgr.retryWait = func(int) time.Duration { return time.Hour }
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: "fix it", Config: protocol.SessionConfig{Provider: "limit-test"}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var snap protocol.SessionSnapshot
	for {
		if snap, _ = mgr.Get(ag.ID); snap.Activity == protocol.ActivityWaiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session never waited: %+v", snap)
		}
		time.Sleep(time.Millisecond)
	}
	if snap.Status != protocol.SessionStatusRunning || snap.ActiveTurnID == "" || snap.AttentionRequired {
		t.Errorf("while waiting: status %s, turn %q, attention %v", snap.Status, snap.ActiveTurnID, snap.AttentionRequired)
	}
	la, _ := mgr.lookup(ag.ID)
	if !mgr.stallPaused(la, ag.ID) {
		t.Error("the wait counts as a stall")
	}
	retries, _ := retryRows(t, mgr, ag.ID)
	if want := (protocol.TurnRetry{Attempt: 1, Max: 5, WaitSeconds: 3600, Error: errOverloaded.Error()}); len(retries) != 1 || retries[0] != want {
		t.Errorf("retry rows = %+v", retries)
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Activity != "" || len(p.requests()) != 1 {
		t.Errorf("after the stop: status %s, activity %q, %d tries", snap.Status, snap.Activity, len(p.requests()))
	}
}

func TestTurnRetryWaits(t *testing.T) {
	var got []time.Duration
	for i := range protocol.MaxTurnRetries {
		got = append(got, turnRetryWait(i+1))
	}
	want := []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute, 4 * time.Minute}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("waits = %v", got)
	}
}

func TestRowsOfLastTry(t *testing.T) {
	row := func(seq int64, retry *protocol.TurnRetry) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Retry: retry}}
	}
	if got := rowsOfLastTry([]protocol.TimelineRow{row(1, nil), row(2, &protocol.TurnRetry{}), row(3, nil), row(4, &protocol.TurnRetry{}), row(5, nil)}); len(got) != 1 || got[0].Sequence != 5 {
		t.Errorf("rows = %+v", got)
	}
	if got := rowsOfLastTry([]protocol.TimelineRow{row(1, nil)}); len(got) != 1 {
		t.Errorf("rows without a retry = %+v", got)
	}
}

func TestRefusedAccountNamesItsReason(t *testing.T) {
	for text, want := range map[string]string{
		"Invalid API key · Please run /login":                       protocol.VerifySignIn,
		"Credit balance is too low":                                 protocol.VerifyNoCredit,
		"You've hit your usage limit. Try again at 3:05 PM.":        protocol.VerifyLimit,
		"API Error: 429 usage_limit_reached":                        protocol.VerifyLimit,
		"API Error: 529 Overloaded":                                 "",
		"unexpected status 404 Not Found: The model does not exist": "",
	} {
		if got := RefusalReason(errors.New(text)); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestFailedTurnNamesItsKind(t *testing.T) {
	for _, c := range []struct {
		name, code string
		err        error
	}{
		{"overloaded", protocol.ErrorCodeTurnServiceAway, errOverloaded},
		{"no network", protocol.ErrorCodeTurnServiceAway, errors.New("API Error: Connection error.")},
		{"wrong key", protocol.ErrorCodeTurnSignIn, errors.New("Invalid API key · Please run /login")},
		{"named by the agent", protocol.ErrorCodeTurnSignIn, &providers.SignInError{Message: "API Error: 403 Your organization has been disabled."}},
		{"named by the agent with passing words", protocol.ErrorCodeTurnSignIn, &providers.SignInError{Message: "stream disconnected"}},
		{"no credit", protocol.ErrorCodeTurnNoCredit, errors.New("Credit balance is too low")},
		{"a file about an author", "", errors.New("authors.txt: no space left on device")},
	} {
		t.Run(c.name, func(t *testing.T) {
			mgr, _ := newRetryManager(t, 0, retryTry{err: c.err})
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: "fix it"})
			if err != nil {
				t.Fatal(err)
			}
			var last protocol.TimelineItem
			for deadline := time.Now().Add(10 * time.Second); last.Type != protocol.TimelineError && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if rows := activeRows(t, mgr, ag.ID); len(rows) > 0 {
					last = rows[len(rows)-1].Item
				}
			}
			if last.Type != protocol.TimelineError || last.ErrorCode != c.code || last.Text != c.err.Error() {
				t.Fatalf("the turn ends with %s %q %q", last.Type, last.ErrorCode, last.Text)
			}
			if want := map[string]string{protocol.ErrorCodeTurnSignIn: "limit-test", protocol.ErrorCodeTurnNoCredit: "limit-test"}[c.code]; last.FromProvider != want {
				t.Fatalf("the error is about %q, want %q", last.FromProvider, want)
			}
		})
	}
}

func TestSignInErrorIsNotRetriedAsPassingFailure(t *testing.T) {
	signInErr := &providers.SignInError{Message: "stream disconnected"}
	mgr, prov := newRetryManager(t, 2, retryTry{err: signInErr}, retryTry{say: "should not run"})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}, Prompt: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	var last protocol.TimelineItem
	for deadline := time.Now().Add(10 * time.Second); last.Type != protocol.TimelineError && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if rows := activeRows(t, mgr, ag.ID); len(rows) > 0 {
			last = rows[len(rows)-1].Item
		}
	}
	if last.Type != protocol.TimelineError || last.ErrorCode != protocol.ErrorCodeTurnSignIn || last.FromProvider != "limit-test" {
		t.Fatalf("the turn ends with %s %q from %q", last.Type, last.ErrorCode, last.FromProvider)
	}
	if calls := len(prov.requests()); calls != 1 {
		t.Fatalf("SignInError was tried %d times, want 1", calls)
	}
	if !modelFailed(&providers.SignInError{Message: "stream closed"}) {
		t.Error("a SignInError with a short message is not handed over to a backup model")
	}
	if retryable(protocol.SessionSnapshot{}, &providers.SignInError{Message: "stream closed"}) {
		t.Error("a swarm worker with a SignInError is retried")
	}
}
