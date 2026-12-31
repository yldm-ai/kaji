//go:build unix && !js

package schedule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEventOnlyScheduleGetsEndpointWithoutSecret(t *testing.T) {
	f := newFixture(t)
	if _, err := f.runner.Create(protocol.Schedule{Name: "x", Prompt: "p", Provider: "demo", Cwd: t.TempDir()}); err == nil {
		t.Fatal("schedule without cadence or trigger accepted")
	}
	if _, err := f.runner.Create(protocol.Schedule{Name: "x", Prompt: "p", Provider: "demo", Cwd: t.TempDir(), Webhook: &protocol.ScheduleWebhookTrigger{Preset: "bitbucket"}}); err == nil {
		t.Fatal("unknown preset accepted")
	}
	if _, err := f.runner.Create(protocol.Schedule{Name: "x", Prompt: "p", Provider: "demo", Cwd: t.TempDir(), PRTrigger: &protocol.SchedulePRTrigger{URL: "https://example.com/not-a-pr"}}); err == nil {
		t.Fatal("PR trigger without a change request URL accepted")
	}
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "CI", Prompt: "Fix CI", Provider: "demo", Cwd: t.TempDir(),
		Webhook: &protocol.ScheduleWebhookTrigger{EndpointID: "wh-chosen-by-client", Events: []string{" check_run.completed ", "check_run.completed", ""}, Dispatched: 9},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.EventOnly() || sc.NextRunAt != nil || sc.CadenceLabel() != "on events" {
		t.Fatalf("event-only schedule: %+v", sc)
	}
	w := sc.Webhook
	if w.Preset != protocol.WebhookPresetGitHub || w.EndpointID == "" || w.EndpointID == "wh-chosen-by-client" || w.Dispatched != 0 || !slices.Equal(w.Events, []string{"check_run.completed"}) {
		t.Fatalf("webhook trigger: %+v", w)
	}
	ep, ok, err := f.st.WebhookEndpoint(w.EndpointID)
	if err != nil || !ok || ep.TargetID != sc.ID || len(ep.Secret) < 32 {
		t.Fatalf("endpoint: %+v ok=%v err=%v", ep, ok, err)
	}
	raw, _ := json.Marshal(sc)
	if strings.Contains(string(raw), ep.Secret) {
		t.Fatal("the schedule carries its webhook secret")
	}

	// The secret is shown once; rotating replaces it.
	secret, err := f.st.RevealWebhookSecret(ep.ID, false)
	if err != nil || secret != ep.Secret {
		t.Fatalf("reveal: %q %v", secret, err)
	}
	if _, err := f.st.RevealWebhookSecret(ep.ID, false); err == nil {
		t.Fatal("secret shown twice")
	}
	rotated, err := f.st.RevealWebhookSecret(ep.ID, true)
	if err != nil || rotated == secret {
		t.Fatalf("rotate: %q %v", rotated, err)
	}

	// Editing keeps the endpoint; dropping the trigger removes it.
	sc.Name = "CI watch"
	sc.Webhook.EndpointID = ""
	sc, err = f.runner.Update(sc)
	if err != nil || sc.Webhook.EndpointID != ep.ID {
		t.Fatalf("update kept endpoint %v: %+v", err, sc.Webhook)
	}
	sc.Webhook, sc.Cron = nil, "0 9 * * *"
	if _, err := f.runner.Update(sc); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.st.WebhookEndpoint(ep.ID); ok {
		t.Fatal("endpoint survived its trigger")
	}
}

func TestWebhookEventsQueueBehindRunningRun(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	dir := t.TempDir()
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "queue", Prompt: "p", Provider: "demo", Cwd: dir,
		Webhook: &protocol.ScheduleWebhookTrigger{Events: []string{"pull_request.opened"}},
		// The gate holds the first run until the test releases it, then skips every run without starting a session.
		PreRun: &protocol.ScheduleHook{Command: "while [ ! -f release ]; do sleep 0.05; done; exit 2", TimeoutMs: 15000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent("d0", "pull_request", "closed"), nil); err != nil || res != protocol.WebhookResultFiltered {
		t.Fatalf("filtered event: %q %v", res, err)
	}
	for _, d := range []string{"d1", "d2"} {
		if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent(d, "pull_request", "opened"), nil); err != nil || res != protocol.WebhookResultQueued {
			t.Fatalf("event %s: %q %v", d, res, err)
		}
	}
	if ids, _ := f.st.QueuedTriggerSchedules(); !slices.Contains(ids, sc.ID) {
		t.Fatal("second event did not wait in the queue")
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runs := f.waitRuns(t, sc.ID, 2)
	if len(runs) != 2 || runs[1].Trigger == nil || runs[1].Trigger.DeliveryID != "d1" || runs[0].Trigger == nil || runs[0].Trigger.DeliveryID != "d2" {
		t.Fatalf("runs: %+v", runs)
	}
	if ids, _ := f.st.QueuedTriggerSchedules(); slices.Contains(ids, sc.ID) {
		t.Fatal("queue not drained")
	}
	got, _ := f.runner.Get(sc.ID)
	if got.Webhook.Dispatched != 2 {
		t.Fatalf("dispatched: %+v", got.Webhook)
	}
}

func TestQueuedEventSurvivesRestartButStartedRunIsNotReplayed(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "durable", Prompt: "p", Provider: "demo", Cwd: t.TempDir(),
		Webhook: &protocol.ScheduleWebhookTrigger{},
		PreRun:  &protocol.ScheduleHook{Command: "exit 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.Close()
	// The daemon stopped with one run started and one event still waiting.
	started := webhookEvent("started", "push", "")
	if err := f.st.SaveScheduleRun(protocol.ScheduleRun{ID: "run-started", ScheduleID: sc.ID, Status: protocol.ScheduleRunRunning, StartedAt: time.Now().UTC(), Trigger: &started}); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.st.EnqueueScheduleTrigger(sc.ID, webhookEvent("waiting", "push", ""), maxQueuedTriggers); err != nil || !ok {
		t.Fatalf("enqueue: %v %v", ok, err)
	}

	r2, err := NewRunner(f.st, f.sessions, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r2.Close)
	f.runner = r2
	r2.ResumeQueuedTriggers()
	runs := f.waitRuns(t, sc.ID, 2)
	if len(runs) != 2 {
		t.Fatalf("runs after restart: %+v", runs)
	}
	byDelivery := map[string]protocol.ScheduleRun{}
	for _, r := range runs {
		byDelivery[r.Trigger.DeliveryID] = r
	}
	if r := byDelivery["started"]; r.ID != "run-started" || r.Status != protocol.ScheduleRunInterrupted {
		t.Fatalf("interrupted run: %+v", r)
	}
	if r := byDelivery["waiting"]; r.Status != protocol.ScheduleRunSkipped {
		t.Fatalf("queued run: %+v", r)
	}
}

func TestQueuedEventWaitsForRunSlot(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: 1} })
	dir := t.TempDir()
	hold, err := f.runner.Create(protocol.Schedule{
		Name: "hold", Prompt: "p", Provider: "demo", Cwd: dir, Cron: "0 0 1 1 *",
		PreRun: &protocol.ScheduleHook{Command: "while [ ! -f release ]; do sleep 0.05; done; exit 2", TimeoutMs: 15000},
	})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "events", Prompt: "p", Provider: "demo", Cwd: t.TempDir(),
		Webhook: &protocol.ScheduleWebhookTrigger{},
		PreRun:  &protocol.ScheduleHook{Command: "exit 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.RunOnce(hold.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent("d1", "push", ""), nil); err != nil || res != protocol.WebhookResultQueued {
		t.Fatalf("event: %q %v", res, err)
	}
	// The event's run waits for the only slot, and the event stays queued until the run holds it.
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(f.runner.Runtime().Waiting, sc.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("event run not waiting for a slot: %+v", f.runner.Runtime())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if has, err := f.st.HasScheduleTriggers(sc.ID); err != nil || !has {
		t.Fatalf("event left the queue before its run took a slot: %v %v", has, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runs := f.waitRuns(t, sc.ID, 1)
	if len(runs) != 1 || runs[0].Trigger == nil || runs[0].Trigger.DeliveryID != "d1" || runs[0].Status != protocol.ScheduleRunSkipped {
		t.Fatalf("runs: %+v", runs)
	}
	if has, _ := f.st.HasScheduleTriggers(sc.ID); has {
		t.Fatal("queue not drained")
	}
}

func TestWebhookMaxRunsPausesSchedule(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "breaker", Prompt: "p", Provider: "demo", Cwd: t.TempDir(), Cron: "0 0 1 1 *",
		Webhook: &protocol.ScheduleWebhookTrigger{MaxRuns: 2},
		PreRun:  &protocol.ScheduleHook{Command: "exit 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range []string{"a", "b"} {
		if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent(d, "push", ""), nil); err != nil || res != protocol.WebhookResultQueued {
			t.Fatalf("event %s: %q %v", d, res, err)
		}
		f.waitRuns(t, sc.ID, i+1)
	}
	got, _ := f.runner.Get(sc.ID)
	if !got.Paused || got.Webhook.Dispatched != 2 || got.NextRunAt != nil {
		t.Fatalf("breaker did not pause: %+v %+v", got, got.Webhook)
	}
	if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent("c", "push", ""), nil); err != nil || res != protocol.WebhookResultIgnored {
		t.Fatalf("paused schedule took an event: %q %v", res, err)
	}
	got, err = f.runner.SetPaused(sc.ID, false)
	if err != nil || got.Paused || got.Webhook.Dispatched != 0 || got.NextRunAt == nil {
		t.Fatalf("resume: %v %+v %+v", err, got, got.Webhook)
	}
}

func TestRunPromptFramesTrigger(t *testing.T) {
	ev := webhookEvent("d9", "check_run", "completed")
	sc := protocol.Schedule{ID: "sched-1", Name: "CI", Prompt: "Fix the failing check", Silent: true}
	body := buildFireBody(sc, protocol.ScheduleRun{ID: "run-1", Trigger: &ev})
	for _, want := range []string{`Schedule "CI" fired (id=sched-1, run=run-1).`, "Fix the failing check", "event: check_run", "action: completed", "delivery_id: d9", "untrusted data", "[Silent scheduled run]"} {
		if !strings.Contains(body, want) {
			t.Fatalf("fire body lacks %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "untrusted data") > strings.Index(body, "[Silent scheduled run]") {
		t.Fatal("the silent instruction must follow the framed event")
	}
	if p := runPrompt(sc, protocol.ScheduleRun{}); strings.Contains(p, "<event-") {
		t.Fatalf("cadence run framed an event: %s", p)
	}
}

type fakePRTriggers struct {
	mu  sync.Mutex
	set map[string]string
}

func (p *fakePRTriggers) Set(id, url, change string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.set[id] = url + " " + change
}

func (p *fakePRTriggers) Remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.set, id)
}

func (p *fakePRTriggers) get(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.set[id]
}

func TestPRTriggerFollowsScheduleState(t *testing.T) {
	f := newFixture(t)
	early, err := f.runner.Create(protocol.Schedule{Name: "early", Prompt: "p", Provider: "demo", Cwd: t.TempDir(), PRTrigger: &protocol.SchedulePRTrigger{URL: "https://GitHub.com/Acme/Widgets/pull/42/files"}})
	if err != nil {
		t.Fatal(err)
	}
	if early.PRTrigger.URL != "https://github.com/acme/widgets/pull/42" || early.PRTrigger.Change != protocol.PRChangeAny {
		t.Fatalf("canonical trigger: %+v", early.PRTrigger)
	}
	prs := &fakePRTriggers{set: map[string]string{}}
	f.runner.SetPRTriggers(prs)
	if got := prs.get(early.ID); got != "https://github.com/acme/widgets/pull/42 any" {
		t.Fatalf("existing trigger not armed: %q", got)
	}
	early.PRTrigger.Change = protocol.PRChangeMerged
	early, err = f.runner.Update(early)
	if err != nil || prs.get(early.ID) != "https://github.com/acme/widgets/pull/42 merged" {
		t.Fatalf("edited trigger: %v %q", err, prs.get(early.ID))
	}
	if _, err := f.runner.SetPaused(early.ID, true); err != nil || prs.get(early.ID) != "" {
		t.Fatalf("paused trigger still armed: %v %q", err, prs.get(early.ID))
	}
	if _, err := f.runner.SetPaused(early.ID, false); err != nil || prs.get(early.ID) == "" {
		t.Fatalf("resumed trigger not armed: %v", err)
	}
	if err := f.runner.Delete(early.ID); err != nil || prs.get(early.ID) != "" {
		t.Fatalf("deleted trigger still armed: %v", err)
	}
}

// An event whose run found its session at work counts for the run limit once it runs, and not before.
func TestWebhookLimitCountsAWaitingEventOnce(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	clk := f.useClock(t)
	ag, dir := f.idleSession(t), t.TempDir()
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "builds", Prompt: "p", TargetSessionID: ag.ID, Cwd: dir,
		Webhook: &protocol.ScheduleWebhookTrigger{MaxRuns: 1},
		PreRun:  &protocol.ScheduleHook{Command: "while [ ! -e go ]; do sleep 0.05; done", TimeoutMs: 20000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent("a", "push", ""), nil); err != nil || res != protocol.WebhookResultQueued {
		t.Fatalf("event: %q %v", res, err)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Webhook.Dispatched == 1 })
	if _, err := f.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.waitRuntime(t, func(rt protocol.ScheduleRuntimeSnapshot) bool { return rt.SlotsInUse == 0 })
	got, _ := f.runner.Get(sc.ID)
	if got.Paused || got.Webhook.Dispatched != 0 {
		t.Fatalf("after an event that could not run yet: paused %v, %d dispatched", got.Paused, got.Webhook.Dispatched)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Deferred != nil })
	f.abortAndWait(t, ag.ID)
	f.runner.reconcile(clk.Advance(2*time.Minute), false)
	runs := f.waitRuns(t, sc.ID, 1)
	if got, _ = f.runner.Get(sc.ID); !got.Paused || got.Webhook.Dispatched != 1 || runs[0].Trigger == nil || runs[0].Trigger.DeliveryID != "a" {
		t.Fatalf("after the event ran: %+v %+v, run %+v", got, got.Webhook, runs[0])
	}
}

// An event that waited for its schedule and never started a run is not left as queued in the delivery log, which says why it was dropped.
func TestDroppedWebhookEventsAreLogged(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	gate := &protocol.ScheduleHook{Command: "while [ ! -f release ]; do sleep 0.05; done; exit 2", TimeoutMs: 15000}
	for _, c := range []struct {
		reason string
		sc     protocol.Schedule
		end    func(f *fixture, sc protocol.Schedule) error
		want   []string // of the deliveries a, b and c
	}{
		{protocol.WebhookDroppedRunLimit, protocol.Schedule{Webhook: &protocol.ScheduleWebhookTrigger{MaxRuns: 2}, PreRun: gate}, nil, []string{"", "", protocol.WebhookDroppedRunLimit}},
		{protocol.WebhookDroppedPaused, protocol.Schedule{Webhook: &protocol.ScheduleWebhookTrigger{}, PreRun: gate}, func(f *fixture, sc protocol.Schedule) error {
			_, err := f.runner.SetPaused(sc.ID, true)
			return err
		}, []string{"", protocol.WebhookDroppedPaused, protocol.WebhookDroppedPaused}},
		{protocol.WebhookDroppedCompleted, protocol.Schedule{Webhook: &protocol.ScheduleWebhookTrigger{}, MaxRuns: 1, PreRun: &protocol.ScheduleHook{Command: "while [ ! -f release ]; do sleep 0.05; done", TimeoutMs: 15000}}, nil, []string{"", protocol.WebhookDroppedCompleted, protocol.WebhookDroppedCompleted}},
	} {
		t.Run(c.reason, func(t *testing.T) {
			f := newFixture(t)
			dir := t.TempDir()
			sc := c.sc
			sc.Name, sc.Prompt, sc.Provider, sc.Cwd = "hooked", "p", "demo", dir
			sc, err := f.runner.Create(sc)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{"a", "b", "c"} {
				if res, err := f.runner.TriggerWebhook(sc.ID, webhookEvent(d, "push", ""), nil); err != nil || res != protocol.WebhookResultQueued {
					t.Fatalf("event %s: %q %v", d, res, err)
				}
				// The first one is taken before the others wait for it.
				for deadline := time.Now().Add(10 * time.Second); d == "a"; time.Sleep(5 * time.Millisecond) {
					if has, _ := f.st.HasScheduleTriggers(sc.ID); !has {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("the first event did not start")
					}
				}
			}
			if c.end != nil {
				if err := c.end(f, sc); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				log, err := f.st.WebhookLog(sc.Webhook.EndpointID, time.Now())
				if err != nil || len(log) != 3 {
					t.Fatalf("log: %+v %v", log, err)
				}
				slices.Reverse(log)
				got := []string{log[0].Dropped, log[1].Dropped, log[2].Dropped}
				if slices.Equal(got, c.want) {
					for _, d := range log {
						if want := map[bool]string{true: protocol.WebhookResultQueued, false: protocol.WebhookResultIgnored}[d.Dropped == ""]; d.Result != want || d.Status != 202 || d.Label() != "push · acme/widgets #7" {
							t.Fatalf("line %+v, want %s", d, want)
						}
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("dropped %q, want %q", got, c.want)
				}
			}
		})
	}
}
