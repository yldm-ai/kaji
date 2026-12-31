package schedule

import (
	"log"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// validateKeptSession settles Schedule.KeepSession and its session: a schedule for a bot or an existing session has one already, and another setup needs a new one.
func (r *Runner) validateKeptSession(sc *protocol.Schedule, kept protocol.Schedule) {
	sc.KeptSessionID = ""
	if sc.TargetsSession() || sc.BotID != "" {
		sc.KeepSession = false
	}
	if !sc.KeepSession {
		return
	}
	sc.ArchiveOnFinish = false
	if kept.KeepSession && sameSetup(*sc, kept) {
		sc.KeptSessionID = kept.KeptSessionID
	}
}

// runProvider is the provider of the sessions that sc creates, empty when its profile gives it. A schedule saved without a provider or a profile runs the demo agent.
func runProvider(sc protocol.Schedule) string {
	if sc.Provider == "" && sc.ProfileID == "" {
		return "demo"
	}
	return sc.Provider
}

// sameSetup reports whether the sessions that a and b create start alike.
func sameSetup(a, b protocol.Schedule) bool {
	return runProvider(a) == runProvider(b) && a.Model == b.Model && a.Mode == b.Mode && a.ThinkingOption == b.ThinkingOption && a.ProfileID == b.ProfileID &&
		a.WorkspaceID == b.WorkspaceID && a.Cwd == b.Cwd && a.Isolation == b.Isolation
}

// inKeptSession points a run at the session that the schedule keeps. A session that was archived or deleted is not taken up again, so the run creates another one.
func (r *Runner) inKeptSession(sc protocol.Schedule) protocol.Schedule {
	if !sc.KeepSession {
		return sc
	}
	sc.TargetSessionID = ""
	if sc.KeptSessionID == "" {
		return sc
	}
	snap, ok := r.sessions.Get(sc.KeptSessionID)
	if ok && (snap.Archived || snap.Status == protocol.SessionStatusClosed) || !ok && r.sessions.Gone(sc.KeptSessionID) {
		return sc
	}
	sc.TargetSessionID = sc.KeptSessionID
	return sc
}

// keepSession records the session that a run of sc created for the runs after it, unless the schedule was changed meanwhile.
func (r *Runner) keepSession(sc protocol.Schedule, sessionID string) {
	r.mu.Lock()
	cur, ok, err := r.load(sc.ID)
	if err == nil && ok && cur.KeepSession && sameSetup(cur, sc) {
		cur.KeptSessionID = sessionID
		_, err = r.store.SaveSchedule(cur)
	}
	r.mu.Unlock()
	if err != nil {
		log.Printf("schedule %s: the session of its runs could not be saved, so the next run starts another one: %v", sc.ID, err)
	}
}
