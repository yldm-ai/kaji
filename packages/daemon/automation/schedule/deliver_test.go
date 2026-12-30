//go:build !js

package schedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeChats knows one chat.
type fakeChats struct {
	got  []string
	fail error
}

func (c *fakeChats) CheckChat(address string) error {
	if address != "conn-1:7" {
		return errors.New("unknown chat")
	}
	return nil
}

func (c *fakeChats) DeliverRun(_ context.Context, address string, run protocol.SessionSnapshot, answer string) error {
	c.got = append(c.got, address+" "+run.Cwd+" "+answer)
	return c.fail
}

// runAndSettle fires one manual run and waits until it has finished.
func (f *fixture) runAndSettle(t *testing.T, scheduleID string) protocol.ScheduleRun {
	t.Helper()
	started, err := f.runner.RunOnce(scheduleID)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		run, ok, err := f.st.GetScheduleRun(started.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ok && run.Status != protocol.ScheduleRunRunning {
			// finish saves the run and settles the schedule under one lock; wait for the schedule too.
			f.waitSchedule(t, scheduleID, func(sc protocol.Schedule) bool { return sc.LastStatus == run.Status })
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s did not finish: %+v", started.ID, run)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestScheduleDeliversItsAnswer(t *testing.T) {
	f := newFixture(t)
	chats := &fakeChats{}
	f.runner.SetChats(chats)
	dir := t.TempDir()
	sc := protocol.Schedule{Name: "report", Cron: "0 0 1 1 *", Prompt: "look", Provider: "demo", Cwd: dir, DeliverTo: "conn-1:8"}
	if _, err := f.runner.Create(sc); err == nil {
		t.Fatal("a schedule takes a chat that nobody allowed")
	}
	sc.DeliverTo = " conn-1:7 "
	sc, err := f.runner.Create(sc)
	if err != nil || sc.DeliverTo != "conn-1:7" {
		t.Fatalf("schedule = %+v, %v", sc, err)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunCompleted || run.DeliveryError != "" || len(chats.got) != 1 || !strings.HasSuffix(chats.got[0], run.Summary) || run.Summary == "" {
		t.Fatalf("run = %+v, delivered = %q", run, chats.got)
	}
	chats.fail = errors.New("the chat is closed")
	if run := f.runAndSettle(t, sc.ID); run.Status != protocol.ScheduleRunCompleted || run.DeliveryError != "the chat is closed" {
		t.Fatalf("run = %+v", run)
	}

	// An app that does not know the field keeps it, and only the word for none removes it.
	older := sc
	older.DeliverTo = ""
	if sc, err = f.runner.Update(older); err != nil || sc.DeliverTo != "conn-1:7" {
		t.Fatalf("after the edit of an older app: %+v, %v", sc, err)
	}
	sc.Silent = true
	if sc, err = f.runner.Update(sc); err != nil {
		t.Fatal(err)
	}
	before := len(chats.got)
	f.runAndSettle(t, sc.ID)
	if len(chats.got) != before {
		t.Errorf("a quiet round was delivered: %q", chats.got[before:])
	}
	sc.Silent, sc.DeliverTo = false, protocol.ScheduleDeliverNone
	if sc, err = f.runner.Update(sc); err != nil || sc.DeliverTo != "" {
		t.Fatalf("schedule = %+v, %v", sc, err)
	}
	f.runAndSettle(t, sc.ID)
	if len(chats.got) != before {
		t.Errorf("delivered to nobody: %q", chats.got[before:])
	}
}

func TestDeliveryIsToldToTheRun(t *testing.T) {
	run := protocol.ScheduleRun{ID: "r"}
	if p := runPrompt(protocol.Schedule{Prompt: "look", DeliverTo: "conn-1:7"}, run); !strings.Contains(p, "outbox/") {
		t.Errorf("prompt = %q", p)
	}
	if p := runPrompt(protocol.Schedule{Prompt: "look"}, run); p != "look" {
		t.Errorf("prompt = %q", p)
	}
}
