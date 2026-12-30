//go:build !js

package schedule

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// afterOutage saves schedules as a daemon left them that ended at seen, and returns the runner of the one that comes up now. A zero seen is data of a daemon that did not write the time down.
func afterOutage(t *testing.T, seen time.Time, schedules ...protocol.Schedule) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range schedules {
		if _, err := st.SaveSchedule(sc); err != nil {
			t.Fatal(err)
		}
	}
	if !seen.IsZero() {
		if err := st.MarkSchedulesSeen(seen); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE schedules SET data = json_set(data, '$.updatedAt', ?)`, old); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = store.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return &fixture{st: st, sessions: am, runner: r}
}

func dailyAt(t time.Time) string {
	t = t.In(cronwake.Zone())
	return fmt.Sprintf("%d %d * * *", t.Minute(), t.Hour())
}

// What came due while no daemon ran runs once, one schedule after another, unless it ran since or comes again within the hour.
func TestMissedRunsAreMadeUpOnce(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	now := time.Now()
	due, hourAgo := now.Add(-2*time.Hour), now.Add(-time.Hour)
	gate := &protocol.ScheduleHook{Command: "while [ ! -f release ]; do sleep 0.05; done; exit 2", TimeoutMs: 20000}
	base := func(id string) protocol.Schedule {
		return protocol.Schedule{ID: id, Name: id, Prompt: "p", Provider: "demo", Cwd: dir, PreRun: gate, CreatedAt: now.Add(-100 * time.Hour)}
	}
	daily := base("daily")
	daily.Cron = dailyAt(due)
	interval := base("interval")
	interval.EveryMs, interval.CreatedAt = (24 * time.Hour).Milliseconds(), now.Add(-25*time.Hour)
	often := base("often")
	often.Cron = "*/10 * * * *"
	ran := base("ran")
	ran.Cron, ran.LastRunAt = daily.Cron, &hourAgo
	paused := base("paused")
	paused.Cron, paused.Paused = daily.Cron, true
	later := base("later")
	later.Cron = dailyAt(now.Add(2 * time.Hour))
	f := afterOutage(t, now.Add(-3*time.Hour), interval, daily, often, ran, paused, later)

	f.runner.reconcile(time.Now(), false)
	snap := f.waitRuntime(t, func(s protocol.ScheduleRuntimeSnapshot) bool { return s.SlotsInUse == 1 })
	if snap.InFlight[0].ScheduleID != "daily" || !slices.Equal(snap.Waiting, []string{"interval"}) {
		t.Fatalf("runtime: %+v", snap)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.waitRuns(t, "daily", 1)
	f.waitRuns(t, "interval", 1)
	f.runner.reconcile(time.Now(), false)
	next := f.restart(t)
	next.runner.reconcile(time.Now(), false)
	next.waitRuntime(t, func(s protocol.ScheduleRuntimeSnapshot) bool { return s.SlotsInUse == 0 })
	for id, want := range map[string]int{"daily": 1, "interval": 1, "often": 0, "ran": 0, "paused": 0, "later": 0} {
		if runs := next.runs(t, id); len(runs) != want {
			t.Errorf("%s: %d runs, want %d", id, len(runs), want)
		}
	}
}

// The first start of this version makes up for nothing, and writes the time down from then on.
func TestNothingIsMadeUpFromOlderData(t *testing.T) {
	now := time.Now()
	f := afterOutage(t, time.Time{}, protocol.Schedule{ID: "daily", Prompt: "hello", Provider: "demo", Cwd: t.TempDir(), Cron: dailyAt(now.Add(-2 * time.Hour)), CreatedAt: now.Add(-100 * time.Hour)})
	f.runner.reconcile(now, false)
	if runs := f.runs(t, "daily"); len(runs) != 0 {
		t.Fatalf("runs: %+v", runs)
	}
	if seen, err := f.st.SchedulesSeen(); err != nil || now.Sub(seen) > 2*time.Second {
		t.Fatalf("seen %v, %v", seen, err)
	}
}

// A run that waited for a slot when the daemon closed runs under the next one.
func TestWaitingRunOutlivesARestart(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: 1} })
	create := func(name, check string) protocol.Schedule {
		sc, err := f.runner.Create(protocol.Schedule{Name: name, Prompt: "p", Provider: "demo", Cwd: t.TempDir(), Cron: "0 0 1 7 *", PreRun: &protocol.ScheduleHook{Command: check, TimeoutMs: 20000}})
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	first, second := create("first", "sleep 15; exit 2"), create("second", "exit 2")
	if _, err := f.runner.RunOnce(first.ID); err != nil {
		t.Fatal(err)
	}
	f.runner.fire(second.ID)
	if w := f.runner.Runtime().Waiting; !slices.Equal(w, []string{second.ID}) {
		t.Fatalf("waiting: %v", w)
	}
	next := f.restart(t)
	sc, err := next.runner.Get(second.ID)
	if err != nil || sc.Deferred == nil || sc.Deferred.LastReason != protocol.ScheduleDeferDaemonRestart {
		t.Fatalf("after the restart: %v %+v", err, sc.Deferred)
	}
	next.runner.reconcile(sc.Deferred.RetryAt, false)
	next.waitRuns(t, second.ID, 1)
}
