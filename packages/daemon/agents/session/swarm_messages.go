//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// LabelSwarmRelay marks a worker whose swarm is on another host that asks this one for the messages the worker sends.
	LabelSwarmRelay = "kaji.swarm_relay"
	// maxSwarmMessage bounds a message in characters, and swarmMessageShown what clients see of it.
	maxSwarmMessage   = 8000
	swarmMessageShown = 1000
	// swarmMessagesKept is how many messages clients see of a swarm. The swarm log has the earlier ones.
	swarmMessagesKept = 30
	// swarmRelayKept bounds the messages of one worker that its swarm has not fetched.
	swarmRelayKept = 50
	// swarmRelayTimeout bounds handing one message to a worker on another host.
	swarmRelayTimeout = 30 * time.Second
)

// swarmRelay holds what workers of this host say in swarms of other hosts, until those hosts fetch it.
type swarmRelay struct {
	mu     sync.Mutex
	last   int64
	said   map[string][]protocol.SwarmMessage
	listen map[string]chan struct{} // closed by the next message of the session
}

func (r *swarmRelay) add(sessionID string, to []string, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.said[sessionID]) >= swarmRelayKept {
		return errors.New("the computer of the lead has not fetched your earlier messages, so it takes no more now")
	}
	if r.said == nil {
		r.said = map[string][]protocol.SwarmMessage{}
	}
	now := time.Now().UTC()
	// The numbers also grow over a restart, after which the swarm still names the last one it got.
	r.last = max(r.last+1, now.UnixNano())
	r.said[sessionID] = append(r.said[sessionID], protocol.SwarmMessage{ID: r.last, At: now, To: to, Text: text})
	if ch := r.listen[sessionID]; ch != nil {
		close(ch)
		delete(r.listen, sessionID)
	}
	return nil
}

// after returns what sessionID said after the message with this ID, which the swarm has, and a channel that the next message closes.
func (r *swarmRelay) after(sessionID string, id int64) ([]protocol.SwarmMessage, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	left := slices.DeleteFunc(r.said[sessionID], func(s protocol.SwarmMessage) bool { return s.ID <= id })
	if len(left) == 0 {
		delete(r.said, sessionID)
	} else {
		r.said[sessionID] = left
	}
	if r.listen == nil {
		r.listen = map[string]chan struct{}{}
	}
	ch := r.listen[sessionID]
	if ch == nil {
		ch = make(chan struct{})
		r.listen[sessionID] = ch
	}
	return slices.Clone(left), ch
}

// WaitForWorker is WaitForFinish for the host whose swarm the session works in. It returns early with what the session says to the swarm after the message with the ID heard.
func (m *Manager) WaitForWorker(ctx context.Context, sessionID string, heard int64) (protocol.WaitForFinishResponse, error) {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	said, more := m.relay.after(sessionID, heard)
	if len(said) > 0 {
		cancel()
	} else {
		go func() {
			select {
			case <-more:
				cancel()
			case <-wctx.Done():
			}
		}()
	}
	res, err := m.WaitForFinish(wctx, sessionID)
	if err == nil {
		res.SwarmMessages, _ = m.relay.after(sessionID, heard)
	}
	return res, err
}

// SwarmDelivery says what became of a message in a swarm.
type SwarmDelivery struct {
	// Told have it, or get it with their next step.
	Told []string `json:"told,omitempty"`
	// Later get it when they begin or go on.
	Later []string `json:"later,omitempty"`
	// Missed did not get it, each with the reason.
	Missed []string `json:"missed,omitempty"`
	// Relayed means that the host of the lead delivers it.
	Relayed bool `json:"relayed,omitempty"`
}

// swarmSpeaker is who sends a message in a swarm.
type swarmSpeaker struct {
	// name is what the others call it: protocol.SwarmLead, protocol.SwarmUser or the title of its task.
	name string
	// taskID is empty for the lead and the user.
	taskID string
	// src is nil for the user.
	src *protocol.SessionMessageSource
}

// TellSwarm gives the workers of a swarm a message of the user, those with one of the titles in to, or all.
func (m *Manager) TellSwarm(ctx context.Context, swarmID string, to []string, text string) (SwarmDelivery, error) {
	return m.speakInSwarm(ctx, swarmID, swarmSpeaker{name: protocol.SwarmUser}, to, text)
}

// SpeakInSwarm gives a message of a session to others in its swarm: to workers by the titles of their tasks, to the lead, or to all other workers. The lead's swarm is the one it started last.
func (m *Manager) SpeakInSwarm(ctx context.Context, callerID string, to []string, text string) (SwarmDelivery, error) {
	caller, ok := m.Get(callerID)
	if !ok {
		return SwarmDelivery{}, fmt.Errorf("session %q not found", callerID)
	}
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: caller.ID, Title: caller.Title}
	if sub, ok := m.workerTask(callerID); ok {
		return m.speakInSwarm(ctx, sub.GroupID, swarmSpeaker{name: swarmTaskTitle(sub), taskID: sub.ID, src: src}, to, text)
	}
	if sw, ok := m.SwarmOf(callerID); ok {
		return m.speakInSwarm(ctx, sw.ID, swarmSpeaker{name: protocol.SwarmLead, src: src}, to, text)
	}
	if caller.Labels[LabelSwarmRelay] == "" {
		return SwarmDelivery{}, ErrSwarmOver
	}
	to, text, err := checkSwarmMessage(to, text)
	if err != nil {
		return SwarmDelivery{}, err
	}
	return SwarmDelivery{Relayed: true}, m.relay.add(callerID, to, text)
}

// workerTask is the task that a session works on in a swarm of this host.
func (m *Manager) workerTask(sessionID string) (store.FinishSubscription, bool) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	for _, sub := range m.orch.subs {
		if _, ok := m.orch.swarms[sub.GroupID]; ok && sub.ChildSessionID == sessionID && !sub.Done {
			return sub, true
		}
	}
	return store.FinishSubscription{}, false
}

func swarmTaskTitle(sub store.FinishSubscription) string {
	if t := cmp.Or(sub.Queued, sub.Task); t != nil && t.Title != "" {
		return t.Title
	}
	if sub.Remote != nil && sub.Remote.Title != "" {
		return sub.Remote.Title
	}
	return sub.ChildSessionID
}

func checkSwarmMessage(to []string, text string) ([]string, string, error) {
	var names []string
	for _, name := range to {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	text = strings.TrimSpace(text)
	switch {
	case len(names) == 0:
		return nil, "", fmt.Errorf("name who gets the message: titles of tasks, %q or %q", protocol.SwarmLead, protocol.SwarmAll)
	case text == "":
		return nil, "", errors.New("the message is empty")
	case len([]rune(text)) > maxSwarmMessage:
		return nil, "", fmt.Errorf("the message is longer than %d characters; commit the rest to a file and name it", maxSwarmMessage)
	}
	return names, text, nil
}

func (m *Manager) speakInSwarm(ctx context.Context, swarmID string, from swarmSpeaker, to []string, text string) (SwarmDelivery, error) {
	var out SwarmDelivery
	to, text, err := checkSwarmMessage(to, text)
	if err != nil {
		return out, err
	}
	sw, lead, tasks, err := m.swarmListeners(swarmID, from, to)
	if err != nil {
		return out, err
	}
	tell := func(name string, send func() error) {
		if err := send(); err != nil {
			out.Missed = append(out.Missed, name+": "+err.Error())
			return
		}
		out.Told = append(out.Told, name)
	}
	if lead {
		tell(protocol.SwarmLead, func() error { return m.tellInSwarm(sw.CallerSessionID, text, from.src) })
	}
	for _, sub := range tasks {
		name := swarmTaskTitle(sub)
		if m.addToSwarmTask(sub.ID, from, text) {
			out.Later = append(out.Later, name)
			continue
		}
		tell(name, func() error {
			sub, ok := m.stillFollowed(sub)
			switch {
			case !ok:
				return errors.New("its work has just ended")
			case sub.Queued != nil:
				return errors.New("its worker is just being started; try again in a moment")
			case sub.Remote != nil:
				return m.tellRemoteWorker(ctx, sw, sub, from, text)
			}
			return m.tellInSwarm(sub.ChildSessionID, text, from.src)
		})
	}
	if len(out.Told)+len(out.Later) == 0 {
		return out, errors.New(strings.Join(out.Missed, "; "))
	}
	m.noteSwarmMessage(sw, from, slices.Concat(out.Told, out.Later), text)
	return out, nil
}

// swarmListeners finds whom the names mean, before anybody gets the message.
func (m *Manager) swarmListeners(swarmID string, from swarmSpeaker, to []string) (sw store.Swarm, lead bool, tasks []store.FinishSubscription, err error) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sw, ok := m.orch.swarms[swarmID]
	if !ok || !m.swarmAtWorkLocked(swarmID) {
		return sw, false, nil, ErrSwarmOver
	}
	if sw.Stop != nil {
		return sw, false, nil, errors.New(sw.Stop.Text())
	}
	var others []store.FinishSubscription
	for _, sub := range m.orch.subs {
		if sub.GroupID == swarmID && sub.ID != from.taskID {
			others = append(others, sub)
		}
	}
	slices.SortFunc(others, func(a, b store.FinishSubscription) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	add := func(sub store.FinishSubscription) {
		if !slices.ContainsFunc(tasks, func(t store.FinishSubscription) bool { return t.ID == sub.ID }) {
			tasks = append(tasks, sub)
		}
	}
	for _, name := range to {
		if strings.EqualFold(name, protocol.SwarmLead) && from.name != protocol.SwarmLead {
			lead = true
			continue
		}
		all := strings.EqualFold(name, protocol.SwarmAll)
		found, done := false, ""
		for _, sub := range others {
			switch {
			case !all && !strings.EqualFold(name, swarmTaskTitle(sub)) && name != sub.ID:
			case sub.Done:
				// The app names a task by its ID, which says nothing to the user.
				done = cmp.Or(swarmTaskTitle(sub), name)
			default:
				found = true
				add(sub)
			}
		}
		switch {
		case found:
		case all:
			return sw, false, nil, errors.New("no other worker is at work or waits")
		case done != "":
			return sw, false, nil, fmt.Errorf("%q is done already, so nobody works on it any more", done)
		default:
			names := make([]string, len(others))
			for i, sub := range others {
				names[i] = fmt.Sprintf("%q", swarmTaskTitle(sub))
			}
			return sw, false, nil, fmt.Errorf("no task is called %q; the others are %s", name, strings.Join(names, ", "))
		}
	}
	return sw, lead, tasks, nil
}

// addToSwarmTask puts a message into the assignment of a task whose worker has not begun or is paused. It returns false for one that is at work or starting.
func (m *Manager) addToSwarmTask(subID string, from swarmSpeaker, text string) bool {
	return m.editSwarmTask(subID, func(sub *store.FinishSubscription) bool {
		if sub.Queued == nil || sub.Queued.Starting {
			return false
		}
		t := *sub.Queued
		t.Prompt += "\n\n" + from.introduce("while you were waiting", text)
		sub.Queued = &t
		return true
	})
}

// SwarmPrompt is the assignment of a task as its worker is started, with the messages that came while it waited.
func (m *Manager) SwarmPrompt(sub store.FinishSubscription) string {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	if cur, ok := m.orch.subs[sub.ID]; ok && cur.Queued != nil {
		return cur.Queued.Prompt
	}
	return sub.Queued.Prompt
}

// SwarmParts are the quoted titles of the tasks of a swarm that are not done, in the order they were given.
func (m *Manager) SwarmParts(swarmID string) []string {
	_, queued, running, _ := m.SwarmState(swarmID)
	subs := slices.Concat(running, queued)
	slices.SortFunc(subs, func(a, b store.FinishSubscription) int { return a.CreatedAt.Compare(b.CreatedAt) })
	out := make([]string, len(subs))
	for i, sub := range subs {
		out[i] = fmt.Sprintf("%q", swarmTaskTitle(sub))
	}
	return out
}

// introduce says in the text who speaks, where the message has no other sign of it.
func (s swarmSpeaker) introduce(when, text string) string {
	who := fmt.Sprintf("the worker of %q", s.name)
	switch s.name {
	case protocol.SwarmLead:
		who = "the lead of the swarm"
	case protocol.SwarmUser:
		who = "the user"
	}
	if when != "" {
		who += " " + when
	}
	return "Message from " + who + ":\n\n" + text
}

// tellInSwarm gives a session of this host a message. A running turn takes it in where the provider can do that; elsewhere it follows the turn, which is never interrupted.
func (m *Manager) tellInSwarm(sessionID, text string, src *protocol.SessionMessageSource) error {
	target, ok := m.Get(sessionID)
	if !ok || target.Archived {
		return errors.New("its session is closed")
	}
	req := protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text}
	if src == nil {
		// The user speaks to the swarm and takes over none of its sessions, which still stop with the lead.
		req.SentFor = protocol.SentForSwarm
	}
	_, err := m.withReceipt(req, func(messageID string) (protocol.SessionSnapshot, error) {
		if target.Status == protocol.SessionStatusRunning && m.providerCanSteer(target.Provider) {
			return m.steer(req, messageID, src)
		}
		return m.deliverMessage(req, messageID, src)
	})
	return err
}

func (m *Manager) tellRemoteWorker(ctx context.Context, sw store.Swarm, sub store.FinishSubscription, from swarmSpeaker, text string) error {
	hosts := m.remoteSessions()
	if hosts == nil {
		return errors.New(sub.Remote.HostName + " is not connected")
	}
	ctx, cancel := context.WithTimeout(ctx, swarmRelayTimeout)
	defer cancel()
	text = from.introduce("", text)
	return m.SpeakElsewhere(ctx, sw.CallerSessionID, sub.ChildSessionID, text, func(ctx context.Context, sentFor string) error {
		req := protocol.SendSessionMessageRequest{SessionID: sub.Remote.SessionID, Text: text, SentFor: sentFor}
		if m.providerCanSteer(sw.Config.Provider) {
			req.ActiveTurnBehavior = protocol.ActiveTurnSteer
		}
		return hosts.Call(ctx, sub.Remote.ServerID, protocol.MsgSendSessionMsgReq, req, nil)
	})
}

// relayFromWorker delivers what a worker on another host said since the last look and notes that it was heard. A worker that is still at work learns of a message that did not arrive.
func (m *Manager) relayFromWorker(sub store.FinishSubscription, said []protocol.SwarmMessage, working bool) {
	sw, ok := m.swarm(sub.GroupID)
	if !ok {
		return
	}
	from := swarmSpeaker{name: swarmTaskTitle(sub), taskID: sub.ID, src: &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindMessage, SessionID: sub.ChildSessionID, Title: swarmTaskTitle(sub)}}
	for _, msg := range said {
		if msg.ID <= sub.SwarmHeard {
			continue
		}
		// Noted first: a message that comes twice costs more than one that is lost with the daemon.
		sub.SwarmHeard = msg.ID
		m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
			s.SwarmHeard = msg.ID
			return true
		})
		out, err := m.speakInSwarm(context.Background(), sw.ID, from, msg.To, msg.Text)
		problem := strings.Join(out.Missed, "; ")
		if err != nil {
			problem = err.Error()
		}
		if problem == "" || !working || sw.Stop != nil {
			continue
		}
		back := fmt.Sprintf("Your message to %s did not reach everybody: %s.\n\nIt was: %s", strings.Join(msg.To, ", "), strings.TrimSuffix(problem, "."), clip(msg.Text, 200))
		if err := m.tellRemoteWorker(context.Background(), sw, sub, swarmSpeaker{name: protocol.SwarmLead}, back); err != nil {
			slog.Warn("a swarm worker was not told that its message was lost", "err", err)
		}
	}
}

func (m *Manager) swarm(id string) (store.Swarm, bool) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sw, ok := m.orch.swarms[id]
	return sw, ok
}

// noteSwarmMessage shows a message to the clients and writes it into the swarm log.
func (m *Manager) noteSwarmMessage(sw store.Swarm, from swarmSpeaker, to []string, text string) {
	msg := protocol.SwarmMessage{At: time.Now().UTC(), From: from.name, To: to, Text: clip(text, swarmMessageShown)}
	m.orch.mu.Lock()
	if cur, ok := m.orch.swarms[sw.ID]; ok {
		msg.ID = 1
		if n := len(cur.Messages); n > 0 {
			msg.ID = cur.Messages[n-1].ID + 1
		}
		// A new slice, since copies of the swarm share the old one.
		cur.Messages = append(slices.Clone(cur.Messages[max(0, len(cur.Messages)-swarmMessagesKept+1):]), msg)
		m.orch.swarms[sw.ID] = cur
		if err := m.store.SaveSwarm(cur); err != nil {
			slog.Warn("a swarm message was not saved", "err", err)
		}
	}
	m.orch.mu.Unlock()
	ev := protocol.SwarmEvent{At: msg.At, SwarmID: sw.ID, CallerSessionID: sw.CallerSessionID, TaskID: from.taskID, Title: from.name, Kind: protocol.SwarmTaskMessage, Detail: "To " + strings.Join(to, ", ") + ": " + msg.Text}
	if from.src != nil {
		ev.SessionID = from.src.SessionID
	}
	if err := m.store.AddSwarmEvent(ev); err != nil {
		slog.Warn("a swarm event was not saved", "err", err)
	}
	m.broadcastSwarm(ev, nil)
}
