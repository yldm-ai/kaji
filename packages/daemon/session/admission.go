//go:build !js

package session

import (
	"log"
	"sync"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Admission: a session that would go on by itself, because a restart cut its turn or held its queue or because its usage limit reset, first asks whether the host may run it. One that may not waits as it is and asks again (RetryHeldBack), so a restart does not start everything at once and a cordoned host stays quiet. A turn that runs, and a prompt that somebody sends to the session, never ask.

// Admission returns why a session may not go on by itself now, "" when it may. byPerson means that a person's own prompt waits in it.
type Admission func(snap protocol.SessionSnapshot, byPerson bool) (why string)

type admission struct {
	ask atomic.Pointer[Admission]
	// resuming serializes ResumeRecoveredSessions, and resumed is set once it ran.
	resuming sync.Mutex
	resumed  bool

	mu sync.Mutex
	// held is why each session waits.
	held map[string]string
}

// SetAdmission registers who decides whether a session may go on by itself.
func (m *Manager) SetAdmission(fn Admission) { m.admission.ask.Store(&fn) }

// SetBuildEnv registers what adds the limits for builds to the environment of an agent.
func (m *Manager) SetBuildEnv(fn func(env map[string]string) map[string]string) {
	m.buildEnv.Store(&fn)
}

// admit reports whether la may go on by itself now, and remembers it as held back otherwise. The caller holds no session lock, as the answer depends on all sessions.
func (m *Manager) admit(la *liveSession, byPerson bool) bool {
	ask := m.admission.ask.Load()
	if ask == nil {
		return true
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	why := (*ask)(snap, byPerson)
	a := &m.admission
	a.mu.Lock()
	defer a.mu.Unlock()
	if why == "" {
		if _, waited := a.held[snap.ID]; waited {
			delete(a.held, snap.ID)
			log.Printf("session %s: goes on now", snap.ID)
		}
		return true
	}
	if _, waits := a.held[snap.ID]; !waits {
		log.Printf("session %s: does not go on by itself: %s", snap.ID, why)
	}
	if a.held == nil {
		a.held = map[string]string{}
	}
	a.held[snap.ID] = why
	return false
}

// HeldBack counts the sessions that wait for their admission.
func (m *Manager) HeldBack() int {
	a := &m.admission
	a.mu.Lock()
	ids := make([]string, 0, len(a.held))
	for id := range a.held {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	n := 0
	for _, id := range ids {
		// Somebody may have started, archived or deleted it meanwhile, or called off what it waited for.
		if la, ok := m.lookup(id); ok {
			la.mu.Lock()
			s := &la.snap
			pending := s.Labels[resumeOnStartupLabel] == "true" || len(s.QueuedMessages) > 0 || s.UsageLimit.WaitingForReset() || s.Goal != nil && s.Goal.Status == protocol.GoalActive
			waits := pending && !la.snap.Archived && la.snap.Status != protocol.SessionStatusRunning && la.snap.Status != protocol.SessionStatusInitializing && la.snap.Status != protocol.SessionStatusClosed
			la.mu.Unlock()
			if waits {
				n++
				continue
			}
		}
		a.mu.Lock()
		delete(a.held, id)
		a.mu.Unlock()
	}
	return n
}

// RetryHeldBack asks again for the sessions that were held back. Those at a usage limit ask by themselves.
func (m *Manager) RetryHeldBack() {
	if m.TurnsHeld() || m.HeldBack() == 0 {
		return
	}
	m.ResumeHeldTurns()
	m.ResumeRecoveredSessions("")
}
