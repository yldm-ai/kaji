//go:build !js

package schedule

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A run whose session waits for its usage limit or for a permission leaves its slot to others.
func TestWaitingRunGivesItsSlotBack(t *testing.T) {
	t.Parallel()
	for name, prompt := range map[string]string{"usage limit": "simulate the usage limit", "permission": "deploy it"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: 1} })
			create := func(prompt string) protocol.Schedule {
				sc, err := f.runner.Create(protocol.Schedule{Name: prompt, Prompt: prompt, Provider: "demo", Cwd: t.TempDir(), Cron: "0 0 1 7 *"})
				if err != nil {
					t.Fatal(err)
				}
				return sc
			}
			waits, works := create(prompt), create("hello")
			if _, err := f.runner.RunOnce(waits.ID); err != nil {
				t.Fatal(err)
			}
			snap := f.waitRuntime(t, func(s protocol.ScheduleRuntimeSnapshot) bool {
				return s.SlotsInUse == 0 && len(s.InFlight) == 1 && s.InFlight[0].SessionID != ""
			})
			f.runner.fire(works.ID)
			f.waitRuns(t, works.ID, 1)

			session := snap.InFlight[0].SessionID
			if ag, _ := f.sessions.Get(session); len(ag.PendingPermissions) > 0 {
				// The turn goes on at once with the answer, and its run counts again.
				if err := f.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: session, PermissionID: ag.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
					t.Fatal(err)
				}
			} else {
				f.sessions.StopWork(session)
			}
			f.waitRuns(t, waits.ID, 1)
			if snap := f.runner.Runtime(); snap.SlotsInUse != 0 || len(snap.InFlight) != 0 {
				t.Fatalf("at the end: %+v", snap)
			}
		})
	}
}

// After the reset the sessions take slots in the order they began to wait, before a run that has not started.
func TestSlotsAfterAResetGoInOrder(t *testing.T) {
	f := newFixture(t)
	f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: 2} })
	now := time.Now().UTC()
	reset, tomorrow := now.Add(-time.Minute), now.Add(24*time.Hour)
	r := f.runner
	r.mu.Lock()
	for id, run := range map[string]*inflightRun{
		"works":  {},
		"second": {rests: now.Add(-time.Hour), resetAt: &reset},
		"first":  {rests: now.Add(-2 * time.Hour), resetAt: &reset},
		"later":  {rests: now.Add(-3 * time.Hour), resetAt: &tomorrow},
		"asks":   {rests: now.Add(-3 * time.Hour)},
	} {
		run.runID, run.sessionID = "run-"+id, "session-"+id
		r.inflight[id] = run
		r.runSessions.Store(run.sessionID, id)
	}
	if used, taken := r.slotsInUseLocked(), r.slotsTakenLocked(); used != 1 || taken != 3 {
		t.Errorf("%d in use and %d taken, want 1 and 3", used, taken)
	}
	r.mu.Unlock()
	may := func(id string, want bool) {
		t.Helper()
		if got := r.mayResume("session-"+id, "turn-"+id); got != want {
			t.Fatalf("%s may go on: %v", id, got)
		}
	}
	may("second", false)
	may("first", true)
	may("second", false)
	r.mu.Lock()
	delete(r.inflight, "works")
	r.mu.Unlock()
	may("second", true)
	may("stranger", true)
	r.mu.Lock()
	clear(r.inflight)
	r.mu.Unlock()
}
