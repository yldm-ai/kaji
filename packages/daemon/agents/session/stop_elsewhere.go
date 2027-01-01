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

// A subagent on another host is written down here, whether or not its lead wants to hear of its end, so that Stop reaches it as well, also when its host is away at that moment. The lead hears of the end through a finish subscription (follow_elsewhere.go).

const (
	// stopRetryInterval is the pause before a host is asked again to stop a subagent. A host whose link comes up is asked at once.
	stopRetryInterval = 30 * time.Second
	// stopTellAfter is how long a host has to confirm a stop before the conversation says that the subagent still runs.
	stopTellAfter = 3 * time.Second
	// speakWait is how long a host has to accept a message, with the time to connect to it. A stop of the recipient waits meanwhile.
	speakWait = remoteWait + 15*time.Second
)

type elsewhere struct {
	// mu may be taken by whoever holds the lock of a session. Under it nobody asks the manager for sessions, which would take the locks the other way round.
	mu     sync.Mutex
	hostID string
	// subs holds the subagents on other hosts by reference, and sending those whose host is being asked to stop them.
	subs    map[string]store.RemoteSubagent
	sending map[string]bool
	// online holds the hosts whose link is up; up is closed when another one joins them.
	online map[string]bool
	up     chan struct{}
	// turns holds for each reference a channel of one place, which whoever writes to the subagent or has it stopped occupies meanwhile.
	turns sync.Map
	// tellMu is held while a conversation is told about a stop, so that what it says comes in order.
	tellMu sync.Mutex
	// retry, tellAfter and speak are the constants stopRetryInterval, stopTellAfter and speakWait, shorter in tests.
	retry, tellAfter, speak time.Duration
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

// turn waits until nobody else writes to a subagent or has it stopped, so that its host gets both in the order in which they count here.
func (e *elsewhere) turn(ctx context.Context, ref string) (done func(), err error) {
	v, _ := e.turns.LoadOrStore(ref, make(chan struct{}, 1))
	place := v.(chan struct{})
	select {
	case place <- struct{}{}:
		return func() { <-place }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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
	m.elsewhere.turns.Delete(ref)
	if err := m.store.DeleteRemoteSubagent(ref); err != nil {
		log.Printf("forget subagent %s: %v", ref, err)
	}
}

func (m *Manager) loadElsewhere() error {
	subs, err := m.store.ListRemoteSubagents()
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	for _, sub := range subs {
		gone[sub.LeadSessionID] = m.Gone(sub.LeadSessionID)
	}
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	m.elsewhere.subs = make(map[string]store.RemoteSubagent, len(subs))
	for _, sub := range subs {
		if sub.StopWantedAt == nil && gone[sub.LeadSessionID] {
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

// AnswerLost reports whether a host may have done what it was asked for although err came back.
func AnswerLost(err error) bool {
	return errors.Is(err, client.ErrConnectionLost) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// StartedElsewhere takes the host's answer to its creation. serverID is what the host calls itself, which is known only after the first connection to it. The subagent of a session that was stopped meanwhile is stopped too.
func (m *Manager) StartedElsewhere(sub store.RemoteSubagent, serverID string, err error) error {
	if serverID != sub.ServerID {
		sub = m.renameElsewhere(sub, serverID)
	}
	if err != nil && !AnswerLost(err) {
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

// renameElsewhere files a subagent under the serverId that its host turned out to have.
func (m *Manager) renameElsewhere(sub store.RemoteSubagent, serverID string) store.RemoteSubagent {
	m.elsewhere.mu.Lock()
	was, known := m.elsewhere.subs[sub.Ref()]
	if known {
		sub = was
		m.dropElsewhereLocked(sub.Ref())
	}
	sub.ServerID = serverID
	if known {
		if err := m.putElsewhereLocked(sub); err != nil {
			log.Printf("note that subagent %s has another host: %v", sub.Ref(), err)
		}
	}
	m.elsewhere.mu.Unlock()
	if sub.StopWantedAt != nil {
		m.sendStop(sub.Ref())
	}
	return sub
}

// SpeakElsewhere lets a session send text to one on another host. send does so with the SentFor it is given. A stop from before that the recipient has not heard of yet reaches it first, so that it does not end the new work, and one that comes meanwhile reaches it afterwards, so that nothing starts it again.
func (m *Manager) SpeakElsewhere(ctx context.Context, leadID, ref, text string, send func(ctx context.Context, sentFor string) error) error {
	if leadID == "" {
		return send(ctx, "")
	}
	done, err := m.elsewhere.turn(ctx, ref)
	if err != nil {
		return err
	}
	defer done()
	operation := m.OperationOf(leadID)
	if m.starterStopped(leadID, operation) {
		return errSenderStopped
	}
	if sub, ok := m.elsewhere.wanted(ref); ok {
		state, err := m.askToStop(ctx, sub)
		if err != nil {
			return fmt.Errorf("%s was to be stopped and has not been yet: %w", ref, err)
		}
		m.stoppedElsewhere(ref, state)
	}
	// A stop of the lead ends its tool calls. The message may be on its way by then, so its answer is still waited for.
	sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(m.elsewhere.speak, speakWait))
	defer cancel()
	err = send(sending, m.SelfRef(leadID))
	if err != nil && !AnswerLost(err) {
		return err
	}
	sub, ok := m.spokeElsewhere(leadID, operation, ref, text)
	if ok && sub.LeadSessionID == leadID && m.starterStopped(leadID, operation) {
		m.stopElsewhere(sub, leadID)
		return cmp.Or(err, errSenderStopped)
	}
	return err
}

// spokeElsewhere notes what a session sent to its subagent on another host.
func (m *Manager) spokeElsewhere(leadID, operation, ref, text string) (sub store.RemoteSubagent, ok bool) {
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	if sub, ok = m.elsewhere.subs[ref]; !ok {
		return sub, false
	}
	sub.LastPrompt, sub.EndedBefore, sub.Outcome = protocol.PreviewText(text), nil, ""
	if sub.LeadSessionID == leadID {
		sub.Operation = operation
	}
	if rec, ok := m.recordElsewhere(sub); ok {
		sub.EndedBefore = rec.FinishedAt
	}
	if err := m.putElsewhereLocked(sub); err != nil {
		log.Printf("note what subagent %s was sent: %v", ref, err)
	}
	return sub, true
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
		late := time.AfterFunc(cmp.Or(e.tellAfter, stopTellAfter), func() { m.tellStillRunning(ref, protocol.RemoteStopWaiting) })
		defer late.Stop()
		for !m.closing.Load() {
			up := e.nextUp()
			waits := m.tryToStop(ref)
			if waits == "" {
				break
			}
			m.tellStillRunning(ref, waits)
			// A host that is turned off is not called either: this only looks whether it is on again.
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

// tryToStop has the host of a subagent stop it, if that is still wanted, and returns why the wish has to wait, "" when it does not.
func (m *Manager) tryToStop(ref string) (waits string) {
	done, _ := m.elsewhere.turn(context.Background(), ref)
	defer done()
	sub, ok := m.elsewhere.wanted(ref)
	if !ok {
		return ""
	}
	state, err := m.askToStop(context.Background(), sub)
	switch {
	case errors.Is(err, protocol.ErrHostDisabled):
		return protocol.RemoteStopOff
	case err != nil:
		return protocol.RemoteStopWaiting
	}
	m.stoppedElsewhere(ref, state)
	return ""
}

// denied reports whether a host refuses this one a request for lack of rights.
func denied(err error, msgType string) bool {
	return err != nil && strings.Contains(err.Error(), "permission denied: "+msgType+" ")
}

// askToStop has the host stop a subagent, unless somebody else goes on with it there, and returns the state it is in then. An error means that it is worth another try.
func (m *Manager) askToStop(ctx context.Context, sub store.RemoteSubagent) (state string, err error) {
	hosts := m.remoteSessions()
	if hosts == nil {
		return "", errors.New("the links to other hosts are not up yet")
	}
	ctx, cancel := context.WithTimeout(ctx, remoteWait)
	defer cancel()
	var res protocol.StopStartedResponse
	err = hosts.Call(ctx, sub.ServerID, protocol.MsgStopStartedReq, protocol.StopStartedRequest{SessionID: sub.SessionID, StartedBy: m.SelfRef(sub.LeadSessionID)}, &res)
	if protocol.IsUnsupportedRPCError(err) || denied(err, protocol.MsgStopStartedReq) {
		// An older Kaji does not know the request, which it calls a lack of rights when the link does not have all of them. It stops a session for anybody, so it is asked first who wrote to this one last.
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
	case denied(err, protocol.MsgFetchSessionReq), denied(err, protocol.MsgAbortSessionReq):
		return protocol.RemoteStopRefused, nil
	case errors.Is(err, protocol.ErrHostNotFound):
		return protocol.RemoteStopGone, nil
	case err != nil:
		return "", err
	case res.Left:
		return protocol.RemoteStopLeft, nil
	}
	return protocol.RemoteStopDone, nil
}

// stoppedElsewhere ends the wish to stop a subagent. state is what became of it.
func (m *Manager) stoppedElsewhere(ref, state string) {
	m.elsewhere.tellMu.Lock()
	defer m.elsewhere.tellMu.Unlock()
	sub, _ := m.elsewhere.wanted(ref)
	gone := m.Gone(sub.LeadSessionID)
	m.elsewhere.mu.Lock()
	sub, ok := m.elsewhere.subs[ref]
	if !ok || sub.StopWantedAt == nil {
		m.elsewhere.mu.Unlock()
		return
	}
	was := sub
	sub.StopWantedAt, sub.StopAskedIn, sub.Told, sub.Outcome = nil, "", false, state
	var err error
	if gone {
		m.dropElsewhereLocked(ref)
	} else {
		err = m.putElsewhereLocked(sub)
	}
	m.elsewhere.mu.Unlock()
	if err != nil {
		log.Printf("note the stop of subagent %s: %v", ref, err)
	}
	if was.Told || state != protocol.RemoteStopDone && state != was.Outcome && !m.endedElsewhere(was) {
		m.tellRemoteStop(was, state)
	}
}

// tellStillRunning says once in the conversation the user stopped that a subagent goes on, since its host has not confirmed the stop. state is RemoteStopWaiting or RemoteStopOff.
func (m *Manager) tellStillRunning(ref, state string) {
	m.elsewhere.tellMu.Lock()
	defer m.elsewhere.tellMu.Unlock()
	sub, ok := m.elsewhere.wanted(ref)
	if !ok || sub.Told || m.endedElsewhere(sub) {
		return
	}
	m.tellRemoteStop(sub, state)
	m.elsewhere.mu.Lock()
	defer m.elsewhere.mu.Unlock()
	if now, ok := m.elsewhere.subs[ref]; ok {
		now.Told = true
		if err := m.putElsewhereLocked(now); err != nil {
			log.Printf("note the notice about subagent %s: %v", ref, err)
		}
	}
}

// tellRemoteStop writes a notice about a subagent. state is one of protocol.RemoteStop.
func (m *Manager) tellRemoteStop(sub store.RemoteSubagent, state string) {
	r := protocol.RemoteStop{ServerID: sub.ServerID, HostName: sub.HostName, SessionID: sub.SessionID, Title: sub.Title, State: state}
	item := protocol.TimelineItem{Type: protocol.TimelineNotification, ID: "stop-" + uuid.NewString()[:8], Severity: "info", Text: r.Text()}
	if r.GoesOn() {
		item.Severity = "warning"
	}
	if r.GoesOn() && state != protocol.RemoteStopWaiting {
		item.RemoteRuns = &r
	} else {
		item.RemoteStop = &r
	}
	if _, err := m.appendLiveTimelineItem(sub.StopAskedIn, item); err != nil {
		log.Printf("say in session %s what became of subagent %s: %v", sub.StopAskedIn, sub.Ref(), err)
	}
}

// stoppedWithNote tells the model which of the sessions it had started were stopped with it, and which subagents on other hosts go on.
func (m *Manager) stoppedWithNote(sessionID string, with []string) string {
	m.elsewhere.mu.Lock()
	var subs []store.RemoteSubagent
	for ref, sub := range m.elsewhere.subs {
		if sub.StopWantedAt != nil && (sub.LeadSessionID == sessionID || sub.StopAskedIn == sessionID) || sub.Outcome != "" && sub.Outcome != protocol.RemoteStopDone && slices.Contains(with, ref) {
			subs = append(subs, sub)
		}
	}
	m.elsewhere.mu.Unlock()
	var waiting, going []string
	for _, sub := range subs {
		if m.endedElsewhere(sub) {
			continue
		}
		ref := sub.Ref()
		with = slices.DeleteFunc(slices.Clone(with), func(id string) bool { return id == ref })
		switch {
		case sub.StopWantedAt != nil:
			waiting = append(waiting, ref+" on "+sub.HostName)
		case sub.Outcome == protocol.RemoteStopLeft:
			going = append(going, ref+" on "+sub.HostName+" (it has been given other work there)")
		default:
			going = append(going, ref+" on "+sub.HostName+" (Kaji cannot stop it there)")
		}
	}
	note := "Your last turn was stopped."
	if len(with) > 0 {
		note = "Your last turn was stopped, and with it these sessions you had started: " + strings.Join(with, ", ") + ". Their work so far is kept as they left it."
	}
	note += " Do not go on with that work, by yourself or through them, unless you are asked to."
	slices.Sort(waiting)
	slices.Sort(going)
	if len(waiting) > 0 {
		note += " These could not be reached yet and may still run; Kaji stops them as soon as it reaches their computer: " + strings.Join(waiting, ", ") + "."
	}
	if len(going) > 0 {
		note += " These were not stopped and may still run: " + strings.Join(going, ", ") + "."
	}
	return note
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
