//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A subagent on another host that its lead does not wait for has no finish subscription. This daemon writes down that it exists, so that Stop reaches it as well, also when its host is away at that moment.

const (
	// stopRetryInterval is the pause before a host is asked again to stop a subagent. A host whose link comes up is asked at once.
	stopRetryInterval = 30 * time.Second
	// stopTellAfter is how long a host has to confirm a stop before the conversation says that the subagent still runs.
	stopTellAfter = 3 * time.Second
)

type elsewhere struct {
	mu     sync.Mutex
	hostID string
	// subs holds the subagents on other hosts by reference, and sending those whose host is being asked to stop them.
	subs    map[string]store.RemoteSubagent
	sending map[string]bool
	// online holds the hosts whose link is up; up is closed when another one joins them.
	online map[string]bool
	up     chan struct{}
	// tellMu is held while a conversation is told about a stop, so that what it says comes in order.
	tellMu sync.Mutex
	// retry and tellAfter are the constants stopRetryInterval and stopTellAfter, shorter in tests.
	retry, tellAfter time.Duration
}

func (e *elsewhere) host() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hostID
}

// of lists the subagents that a session started on other hosts.
func (e *elsewhere) of(leadID string) (subs []store.RemoteSubagent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, sub := range e.subs {
		if sub.LeadSessionID == leadID {
			subs = append(subs, sub)
		}
	}
	slices.SortFunc(subs, func(a, b store.RemoteSubagent) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.SessionID, b.SessionID))
	})
	return subs
}

// wanted returns a subagent whose host has not confirmed a stop yet.
func (e *elsewhere) wanted(ref string) (store.RemoteSubagent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sub, ok := e.subs[ref]
	return sub, ok && sub.StopWantedAt != nil
}

func (e *elsewhere) nextUp() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.up == nil {
		e.up = make(chan struct{})
	}
	return e.up
}

// putElsewhereLocked keeps sub. The caller holds m.elsewhere.mu.
func (m *Manager) putElsewhereLocked(sub store.RemoteSubagent) error {
	if m.elsewhere.subs == nil {
		m.elsewhere.subs = map[string]store.RemoteSubagent{}
	}
	m.elsewhere.subs[sub.Ref()] = sub
	return m.store.SaveRemoteSubagent(sub)
}

func (m *Manager) dropElsewhereLocked(ref string) {
	delete(m.elsewhere.subs, ref)
	if err := m.store.DeleteRemoteSubagent(ref); err != nil {
		log.Printf("forget subagent %s: %v", ref, err)
	}
}

func (m *Manager) loadElsewhere() error {
	subs, err := m.store.ListRemoteSubagents()
	if err != nil {
		return err
	}
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	m.elsewhere.subs = make(map[string]store.RemoteSubagent, len(subs))
	for _, sub := range subs {
		if sub.StopWantedAt == nil && m.Gone(sub.LeadSessionID) {
			m.dropElsewhereLocked(sub.Ref())
			continue
		}
		m.elsewhere.subs[sub.Ref()] = sub
	}
	return nil
}

// forgetElsewhere drops the subagents of a session that is deleted, except those that are still to be stopped.
func (m *Manager) forgetElsewhere(leadID string) {
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	for ref, sub := range m.elsewhere.subs {
		if sub.LeadSessionID == leadID && sub.StopWantedAt == nil {
			m.dropElsewhereLocked(ref)
		}
	}
}

// SetHostID tells the manager the serverId of its daemon, by which other hosts know its sessions.
func (m *Manager) SetHostID(id string) {
	m.elsewhere.mu.Lock()
	m.elsewhere.hostID = id
	m.elsewhere.mu.Unlock()
}

// SelfRef is the reference by which other hosts know a session of this one, "" for no session.
func (m *Manager) SelfRef(sessionID string) string {
	host := m.elsewhere.host()
	if sessionID == "" || host == "" {
		return ""
	}
	return protocol.SessionRef(host, sessionID)
}

// HostsOnline is told which hosts have a link whenever that may have changed.
func (m *Manager) HostsOnline(ids []string) {
	e := &m.elsewhere
	e.mu.Lock()
	defer e.mu.Unlock()
	joined := false
	online := make(map[string]bool, len(ids))
	for _, id := range ids {
		online[id] = true
		joined = joined || !e.online[id]
	}
	e.online = online
	if joined && e.up != nil {
		close(e.up)
		e.up = nil
	}
}

// StartElsewhere writes a subagent down before its host is asked for it, and refuses one of a session that was stopped.
func (m *Manager) StartElsewhere(sub store.RemoteSubagent) error {
	if m.starterStopped(sub.LeadSessionID, sub.Operation) {
		return errSenderStopped
	}
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	return m.putElsewhereLocked(sub)
}

// StartedElsewhere takes the host's answer to its creation. The subagent of a session that was stopped meanwhile is stopped too.
func (m *Manager) StartedElsewhere(sub store.RemoteSubagent, err error) error {
	lost := errors.Is(err, client.ErrConnectionLost) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
	if err != nil && !lost {
		m.elsewhere.mu.Lock()
		m.dropElsewhereLocked(sub.Ref())
		m.elsewhere.mu.Unlock()
		return err
	}
	if m.starterStopped(sub.LeadSessionID, sub.Operation) {
		m.stopElsewhere(sub, sub.LeadSessionID)
		return cmp.Or(err, errSenderStopped)
	}
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	if _, ok := m.elsewhere.subs[sub.Ref()]; !ok {
		return errors.Join(err, m.putElsewhereLocked(sub))
	}
	return err
}

// SpeakElsewhere lets a session send a message to one on another host and returns the message's SentFor. A stop that the recipient has not heard of yet reaches it first, so that it does not end the new work.
func (m *Manager) SpeakElsewhere(ctx context.Context, leadID, ref string) (sentFor string, err error) {
	if leadID == "" {
		return "", nil
	}
	if m.stops.has(leadID) {
		return "", errSenderStopped
	}
	if sub, ok := m.elsewhere.wanted(ref); ok {
		state, err := m.askToStop(ctx, sub)
		if err != nil {
			return "", fmt.Errorf("%s was to be stopped and has not been yet: %w", ref, err)
		}
		m.stoppedElsewhere(ref, state)
	}
	return m.SelfRef(leadID), nil
}

// SpokeElsewhere notes what a session sent to its subagent on another host.
func (m *Manager) SpokeElsewhere(leadID, ref, text string) {
	operation := m.OperationOf(leadID)
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	if sub, ok := m.elsewhere.subs[ref]; ok {
		sub.LastPrompt, sub.EndedBefore = protocol.PreviewText(text), nil
		if sub.LeadSessionID == leadID {
			sub.Operation = operation
		}
		if rec, ok := m.recordElsewhere(sub); ok {
			sub.EndedBefore = rec.FinishedAt
		}
		if err := m.putElsewhereLocked(sub); err != nil {
			log.Printf("note what subagent %s was sent: %v", ref, err)
		}
	}
}

// recordElsewhere is what the task ledger last heard about a subagent.
func (m *Manager) recordElsewhere(sub store.RemoteSubagent) (protocol.TaskRecord, bool) {
	rec, ok, err := m.store.TaskRecordOfSession(sub.ServerID, sub.SessionID)
	return rec, ok && err == nil
}

// endedElsewhere reports whether a subagent is known to have done the last work it was given.
func (m *Manager) endedElsewhere(sub store.RemoteSubagent) bool {
	rec, ok := m.recordElsewhere(sub)
	if !ok || !protocol.TaskStatusEnded(rec.Status) {
		return false
	}
	return sub.EndedBefore == nil || rec.FinishedAt == nil || !rec.FinishedAt.Equal(*sub.EndedBefore)
}

// stopElsewhere has the host of sub stop it, now or as soon as it can be reached. askedIn is the session the user stopped.
func (m *Manager) stopElsewhere(sub store.RemoteSubagent, askedIn string) {
	m.elsewhere.mu.Lock()
	if now, ok := m.elsewhere.subs[sub.Ref()]; ok {
		sub = now
	}
	if sub.StopWantedAt == nil {
		sub.StopWantedAt, sub.StopAskedIn, sub.Told = new(time.Now().UTC()), askedIn, false
	}
	if err := m.putElsewhereLocked(sub); err != nil {
		log.Printf("note that subagent %s is to stop: %v", sub.Ref(), err)
	}
	m.elsewhere.mu.Unlock()
	m.sendStop(sub.Ref())
}

// goOnStopping sends the stops that an earlier daemon did not get through.
func (m *Manager) goOnStopping() {
	m.elsewhere.mu.Lock()
	var refs []string
	for ref, sub := range m.elsewhere.subs {
		if sub.StopWantedAt != nil {
			refs = append(refs, ref)
		}
	}
	m.elsewhere.mu.Unlock()
	for _, ref := range refs {
		m.sendStop(ref)
	}
}

// sendStop asks the host of a subagent to stop it until the host has confirmed it.
func (m *Manager) sendStop(ref string) {
	e := &m.elsewhere
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sending[ref] {
		return
	}
	if e.sending == nil {
		e.sending = map[string]bool{}
	}
	e.sending[ref] = true
	go func() {
		late := time.AfterFunc(cmp.Or(e.tellAfter, stopTellAfter), func() { m.tellStillRunning(ref) })
		defer late.Stop()
		for !m.closing.Load() {
			up := e.nextUp()
			sub, ok := e.wanted(ref)
			if !ok {
				break
			}
			state, err := m.askToStop(context.Background(), sub)
			if err == nil {
				m.stoppedElsewhere(ref, state)
				break
			}
			m.tellStillRunning(ref)
			select {
			case <-up:
			case <-time.After(cmp.Or(e.retry, stopRetryInterval)):
			}
		}
		e.mu.Lock()
		delete(e.sending, ref)
		again := e.subs[ref].StopWantedAt != nil && !m.closing.Load()
		e.mu.Unlock()
		if again {
			// It was stopped once more at this moment.
			m.sendStop(ref)
		}
	}()
}

// askToStop has the host stop a subagent, unless somebody else goes on with it there, and returns the state it is in then.
func (m *Manager) askToStop(ctx context.Context, sub store.RemoteSubagent) (state string, err error) {
	hosts := m.remoteSessions()
	if hosts == nil {
		return "", errors.New("the links to other hosts are not up yet")
	}
	ctx, cancel := context.WithTimeout(ctx, remoteWait)
	defer cancel()
	var res protocol.StopStartedResponse
	err = hosts.Call(ctx, sub.ServerID, protocol.MsgStopStartedReq, protocol.StopStartedRequest{SessionID: sub.SessionID, StartedBy: m.SelfRef(sub.LeadSessionID)}, &res)
	if protocol.IsUnsupportedRPCError(err) {
		// An older Kaji stops a session for anybody, so it is asked first who wrote to this one last.
		var snap protocol.SessionSnapshot
		if err = hosts.Call(ctx, sub.ServerID, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sub.SessionID}, &snap); err == nil {
			if res.Left = snap.LastUserText != sub.LastPrompt; !res.Left {
				err = hosts.Call(ctx, sub.ServerID, protocol.MsgAbortSessionReq, protocol.SessionAbortRequest{SessionID: sub.SessionID}, nil)
			}
		}
	}
	switch {
	case err != nil && (strings.Contains(err.Error(), fmt.Sprintf("session %q not found", sub.SessionID)) || strings.Contains(err.Error(), "session not found")):
		// It was deleted there.
		return protocol.RemoteStopDone, nil
	case err != nil:
		return "", err
	case res.Left:
		return protocol.RemoteStopLeft, nil
	}
	return protocol.RemoteStopDone, nil
}

// stoppedElsewhere ends the wish to stop a subagent, whose host answered.
func (m *Manager) stoppedElsewhere(ref, state string) {
	m.elsewhere.tellMu.Lock()
	defer m.elsewhere.tellMu.Unlock()
	m.elsewhere.mu.Lock()
	sub, ok := m.elsewhere.subs[ref]
	if !ok || sub.StopWantedAt == nil {
		m.elsewhere.mu.Unlock()
		return
	}
	was := sub
	sub.StopWantedAt, sub.StopAskedIn, sub.Told = nil, "", false
	var err error
	if m.Gone(sub.LeadSessionID) {
		m.dropElsewhereLocked(ref)
	} else {
		err = m.putElsewhereLocked(sub)
	}
	m.elsewhere.mu.Unlock()
	if err != nil {
		log.Printf("note the stop of subagent %s: %v", ref, err)
	}
	if was.Told {
		m.tellRemoteStop(was, state)
	}
}

// tellStillRunning says once in the conversation the user stopped that a subagent goes on, since its host has not confirmed the stop.
func (m *Manager) tellStillRunning(ref string) {
	m.elsewhere.tellMu.Lock()
	defer m.elsewhere.tellMu.Unlock()
	sub, ok := m.elsewhere.wanted(ref)
	if !ok || sub.Told || m.endedElsewhere(sub) {
		return
	}
	m.tellRemoteStop(sub, protocol.RemoteStopWaiting)
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	if now, ok := m.elsewhere.subs[ref]; ok {
		now.Told = true
		if err := m.putElsewhereLocked(now); err != nil {
			log.Printf("note the notice about subagent %s: %v", ref, err)
		}
	}
}

func (m *Manager) tellRemoteStop(sub store.RemoteSubagent, state string) {
	r := protocol.RemoteStop{ServerID: sub.ServerID, HostName: sub.HostName, SessionID: sub.SessionID, Title: sub.Title, State: state}
	severity := "info"
	if state == protocol.RemoteStopWaiting {
		severity = "warning"
	}
	if _, err := m.appendLiveTimelineItem(sub.StopAskedIn, protocol.TimelineItem{Type: protocol.TimelineNotification, ID: "stop-" + uuid.NewString()[:8], Severity: severity, Text: r.Text(), RemoteStop: &r}); err != nil {
		log.Printf("say in session %s what became of subagent %s: %v", sub.StopAskedIn, sub.Ref(), err)
	}
}

// stillElsewhere tells the model which of the subagents that were stopped with a session still run.
func (m *Manager) stillElsewhere(sessionID string) string {
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	var still []string
	for ref, sub := range m.elsewhere.subs {
		if sub.StopWantedAt != nil && (sub.LeadSessionID == sessionID || sub.StopAskedIn == sessionID) {
			still = append(still, ref+" on "+sub.HostName)
		}
	}
	if len(still) == 0 {
		return ""
	}
	slices.Sort(still)
	return " These could not be reached yet and may still run; Kaji stops them as soon as their computer answers: " + strings.Join(still, ", ") + "."
}

// StopStarted is Stop on behalf of the session on another host that started this one, by its reference. left reports that the session works for somebody else by now and goes on.
func (m *Manager) StopStarted(sessionID, startedBy string) (left bool, err error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return false, fmt.Errorf("session %q not found", sessionID)
	}
	if startedBy == "" || snap.Labels[startedByLabel] != startedBy {
		return true, nil
	}
	return false, m.Stop(sessionID)
}
