//go:build !js

package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A worker on another host is heard once in the swarm, learns when a message did not arrive, and gets messages of the others.
func TestAWorkerOnAnotherHostSpeaksInItsSwarm(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	host := &farWorker{}
	host.set(protocol.SessionStatusRunning, "", nil)
	m.SetRemoteSessions(host)
	lead := createChild(t, m, "", "Lead")
	swarmID, id := oneWorker(t, m, lead.ID, "kaji-far/se-far", &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "a"})
	say := func(id int64, to, text string) {
		host.mu.Lock()
		defer host.mu.Unlock()
		host.res.SwarmMessages = []protocol.SwarmMessage{{ID: id, To: []string{to}, Text: text}}
	}

	say(7, protocol.SwarmLead, "the port is 7000")
	waitFor(t, "the lead to hear it", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "the port is 7000") || !strings.Contains(got, `source-session-id="kaji-far/se-far"`) {
		t.Fatalf("the lead heard %s", got)
	}
	time.Sleep(20 * time.Millisecond)
	if n := len(sp.requestsFor(lead.ID)); n != 1 || m.taskNow(id).SwarmHeard != 7 {
		t.Fatalf("heard %d times, up to %d", n, m.taskNow(id).SwarmHeard)
	}

	say(8, "nobody", "hello?")
	waitFor(t, "the worker to learn of it", func() bool { return len(host.messages()) == 1 })
	if got := host.messages()[0].Text; !strings.Contains(got, `no task is called "nobody"; the others are "b"`) {
		t.Fatalf("the worker heard %s", got)
	}
	host.set(protocol.SessionStatusRunning, "", nil)

	res, err := m.TellSwarm(context.Background(), swarmID, []string{"A", "b"}, " use tabs ")
	if err != nil || strings.Join(res.Told, " ") != "a" || strings.Join(res.Later, " ") != "b" {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := host.messages()[1].Text; got != "Message from the user:\n\nuse tabs" {
		t.Fatalf("the worker heard %q", got)
	}
	info := m.SwarmStatus()[0]
	if len(info.Messages) != 2 || info.Messages[0].From != "a" || info.Messages[1].From != protocol.SwarmUser || info.Messages[1].Text != "use tabs" {
		t.Fatalf("messages: %+v", info.Messages)
	}
	if got := eventKinds(t, st, "a"); got != "queued started message" {
		t.Fatalf("log: %s", got)
	}
	host.set(protocol.SessionStatusRunning, "", context.DeadlineExceeded)
	if _, err := m.TellSwarm(context.Background(), swarmID, []string{"a"}, "again"); err == nil {
		t.Fatal("a message to a host that is gone is no error")
	}
	if _, err := m.TellSwarm(context.Background(), "fg-gone", []string{protocol.SwarmAll}, "x"); err == nil {
		t.Fatal("a swarm that is over takes messages")
	}
}

// The app names a task by its ID. What the user reads about one that is done has its title.
func TestAMessageForADoneTaskSaysWhichOne(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	host := &farWorker{}
	host.set(protocol.SessionStatusRunning, "", nil)
	m.SetRemoteSessions(host)
	lead := createChild(t, m, "", "Lead")
	swarmID, id := oneWorker(t, m, lead.ID, "kaji-far/se-far", &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "a"})
	host.set(protocol.SessionStatusIdle, "painted", nil)
	waitFor(t, "the task to be done", func() bool { return m.taskNow(id).Done })
	for _, name := range []string{id, "A"} {
		_, err := m.TellSwarm(context.Background(), swarmID, []string{name}, "drop your branch")
		if err == nil || !strings.HasPrefix(err.Error(), `"a" is done already`) {
			t.Errorf("a message to %q: %v", name, err)
		}
	}
}

// The host of a worker keeps what it says until the host of the swarm has fetched it.
func TestWhatAWorkerSaysWaitsForItsSwarm(t *testing.T) {
	m, sp, _ := newOrchestrationManager(t)
	w, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: sp.ID(), Labels: map[string]string{LabelSwarm: "se-elsewhere", LabelSwarmRelay: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(w.ID)
	deliver(t, m, w.ID, "work")
	waitFor(t, "it to work", func() bool { s, _ := m.Get(w.ID); return s.Status == protocol.SessionStatusRunning })
	say := func(text string) {
		t.Helper()
		if res, err := m.SpeakInSwarm(context.Background(), w.ID, []string{"b"}, text); err != nil || !res.Relayed {
			t.Fatalf("%+v, %v", res, err)
		}
	}
	wait := func(heard int64, limit time.Duration) protocol.WaitForFinishResponse {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		res, err := m.WaitForWorker(ctx, w.ID, heard)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	say("one")
	first := wait(0, time.Minute)
	if len(first.SwarmMessages) != 1 || first.SwarmMessages[0].Text != "one" || !first.TimedOut {
		t.Fatalf("%+v", first)
	}
	if again := wait(0, time.Minute); len(again.SwarmMessages) != 1 {
		t.Fatal("a message is gone before the swarm said it has it")
	}
	go func() { time.Sleep(20 * time.Millisecond); say("two") }()
	second := wait(first.SwarmMessages[0].ID, time.Minute)
	if len(second.SwarmMessages) != 1 || second.SwarmMessages[0].Text != "two" {
		t.Fatalf("%+v", second)
	}
	if rest := wait(second.SwarmMessages[0].ID, 20*time.Millisecond); len(rest.SwarmMessages) != 0 {
		t.Fatalf("%+v", rest)
	}
	say("three")
	sp.release(w.ID)
	waitSettled(t, m, w.ID)
	if end := wait(second.SwarmMessages[0].ID, time.Minute); len(end.SwarmMessages) != 1 || end.TimedOut {
		t.Fatalf("the last words of a worker are lost: %+v", end)
	}
}
