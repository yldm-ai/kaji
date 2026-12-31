package schedule

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// All runs of a schedule with KeepSession go to the session that the first one created.
func TestKeepSessionSharesOneSession(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Digest", Cron: "0 0 1 1 *", Prompt: "what is new?", Cwd: t.TempDir(), KeepSession: true, ArchiveOnFinish: true, Silent: true})
	if err != nil {
		t.Fatal(err)
	}
	if !sc.KeepSession || sc.ArchiveOnFinish || sc.IsHeartbeat || sc.KeptSessionID != "" {
		t.Fatalf("new schedule: %+v", sc)
	}
	for range 2 {
		if _, err := f.runner.RunOnce(sc.ID); err != nil {
			t.Fatal(err)
		}
		f.waitRuns(t, sc.ID, 1)
	}
	runs := f.waitRuns(t, sc.ID, 2)
	kept := runs[0].SessionID
	if kept == "" || runs[1].SessionID != kept {
		t.Fatalf("runs went to sessions %q and %q", runs[1].SessionID, kept)
	}
	if snap, ok := f.sessions.Get(kept); !ok || snap.Archived {
		t.Fatalf("the kept session was put away: %+v", snap)
	}
	got, err := f.runner.Get(sc.ID)
	if err != nil || got.KeptSessionID != kept || got.TargetSessionID != "" || got.SessionInUse() != kept {
		t.Fatalf("the schedule after its runs: %+v %v", got, err)
	}
	rows, _, _, err := f.st.FetchTimeline(kept, 0, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	prompts := 0
	for _, row := range rows {
		if row.Item.Type == protocol.TimelineUserMessage && strings.Contains(row.Item.Text, "what is new?") {
			prompts++
		}
	}
	if prompts != 2 {
		t.Fatalf("the kept session has %d prompts, want 2", prompts)
	}
}

// A schedule does not end with the session it keeps: the next run creates another one. So does a run after its setup changed, while a new name or prompt keeps the session.
func TestKeepSessionStartsAnotherOne(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "ping", Cwd: t.TempDir(), KeepSession: true})
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	run := func() string {
		t.Helper()
		if _, err := f.runner.RunOnce(sc.ID); err != nil {
			t.Fatal(err)
		}
		ran++
		r := f.waitRuns(t, sc.ID, ran)[0]
		if r.Status != protocol.ScheduleRunCompleted {
			t.Fatalf("run %d: %+v", ran, r)
		}
		if sc, err = f.runner.Get(sc.ID); err != nil || sc.Completed || sc.KeptSessionID != r.SessionID {
			t.Fatalf("after run %d in %s: %+v %v", ran, r.SessionID, sc, err)
		}
		return r.SessionID
	}
	first := run()
	if _, err := f.sessions.Archive(first, true); err != nil {
		t.Fatal(err)
	}
	second := run()
	if second == first {
		t.Fatal("the run went to an archived session")
	}
	sc.Name, sc.Prompt, sc.KeptSessionID = "Ping", "ping again", "made-up"
	if sc, err = f.runner.Update(sc); err != nil {
		t.Fatal(err)
	}
	if got := run(); got != second {
		t.Fatalf("a new prompt moved the runs from %s to %s", second, got)
	}
	sc.Cwd = t.TempDir()
	if sc, err = f.runner.Update(sc); err != nil {
		t.Fatal(err)
	}
	if got := run(); got == second {
		t.Fatal("the runs stayed in the session of the old directory")
	}
	sc.KeepSession = false
	if sc, err = f.runner.Update(sc); err != nil || sc.KeptSessionID != "" {
		t.Fatalf("a schedule that keeps no session still names one: %+v %v", sc, err)
	}
}

// A schedule for an existing session keeps none of its own beside it.
func TestKeepSessionNeedsNewSessions(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "ping", TargetSessionID: f.idleSession(t).ID, KeepSession: true})
	if err != nil || sc.KeepSession {
		t.Fatalf("%+v %v", sc, err)
	}
}

// A pre-run command that fails is told once, by the schedule and not by the session it keeps too, and the schedule keeps the session.
func TestKeepSessionGateFailure(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Cron: "0 0 1 1 *", Prompt: "ping", Cwd: t.TempDir(), KeepSession: true})
	if err != nil {
		t.Fatal(err)
	}
	kept := f.runAndSettle(t, sc.ID).SessionID
	if _, err := f.sessions.ClearAttention(kept); err != nil {
		t.Fatal(err)
	}
	if sc, err = f.runner.Get(sc.ID); err != nil {
		t.Fatal(err)
	}
	sc.PreRun = &protocol.ScheduleHook{Command: "echo 'HTTP 401: Bad credentials' >&2; exit 1"}
	if sc, err = f.runner.Update(sc); err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	got := f.waitSchedule(t, sc.ID, func(sc protocol.Schedule) bool { return sc.Trouble != nil })
	if got.Completed || got.KeptSessionID != kept {
		t.Fatalf("the schedule after its command failed: %+v", got)
	}
	if snap, _ := f.sessions.Get(kept); snap.AttentionRequired {
		t.Fatalf("the kept session tells it too: %q", snap.AttentionReason)
	}
}
