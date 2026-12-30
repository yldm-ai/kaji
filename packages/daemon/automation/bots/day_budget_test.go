//go:build !js

package bots

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// useUpDay lets automations have spent their budget of today, and returns what gives them a higher one.
func useUpDay(t *testing.T, f *groupFixture) (raise func()) {
	t.Helper()
	today := time.Now().In(cronwake.Zone()).Format(time.DateOnly)
	if err := f.store.SaveAutomationDay(today, map[string]any{"by": map[string]float64{protocol.AutomationBySchedule: 5}}); err != nil {
		t.Fatal(err)
	}
	var limit atomic.Int64
	limit.Store(5)
	f.sessions.SetLimitConfig(func() protocol.DaemonConfig {
		return protocol.DaemonConfig{AutomationDailyMaxCostUSD: float64(limit.Load())}
	})
	return func() {
		limit.Store(50)
		f.sessions.AutomationLimitChanged()
	}
}

func heldForDay(a protocol.SessionSnapshot) bool {
	return a.Limits != nil && a.Limits.Stop != nil && a.Limits.Stop.Kind == protocol.LimitDay && len(a.QueuedMessages) == 1
}

// What reaches a bot from outside and what bots ask each other waits for the budget of the day, and what the user asks does not.
func TestBotsWaitForTheBudgetOfTheDay(t *testing.T) {
	f := newGroupFixture(t, func(_ context.Context, prompt string) string {
		if strings.Contains(prompt, "take turns") && !strings.Contains(prompt, "@bob") {
			return "@bob your turn"
		}
		return "ok"
	})
	raise := useUpDay(t, f)
	g, bots := f.group(t, "Ann", "Bob")

	hook, err := f.svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bots[0].ID, Prompt: "an event", Source: "webhook:x", UntrustedInput: true})
	if err != nil {
		t.Fatal(err)
	}
	if !heldForDay(hook.Session) {
		t.Fatalf("an event over the budget: status %s, limits %+v", hook.Session.Status, hook.Session.Limits)
	}
	mine, err := f.svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bots[0].ID, Prompt: "from the user"})
	if err != nil {
		t.Fatal(err)
	}
	if p := receive(t, f.provider.started, "turn for the user"); !strings.Contains(p, "from the user") {
		t.Fatalf("the first turn is %q", p)
	}
	if mine.Session.Labels[protocol.LabelAutomation] != "" {
		t.Fatalf("a chat of the user is an automation: %v", mine.Session.Labels)
	}

	// Ann answers the user, and Bob, whom only Ann asks, waits.
	f.send(t, g.ID, "@ann take turns")
	receive(t, f.provider.started, "turn of Ann")
	var bob string
	for deadline := time.Now().Add(10 * time.Second); bob == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Bob was not asked")
		}
		if cur, _, _ := f.store.GetBotGroup(g.ID); cur.MemberSessions[bots[1].ID] != "" {
			if a, _ := f.sessions.Get(cur.MemberSessions[bots[1].ID]); heldForDay(a) {
				bob = a.ID
			}
		}
	}
	if n := len(f.provider.started); n != 0 {
		t.Fatalf("%d more turns began over the budget", n)
	}

	raise()
	for range 2 {
		receive(t, f.provider.started, "turn that waited")
	}
}

// Who writes to a bot in a chat hears that it answers tomorrow, and nothing that the owner asks meanwhile.
func TestAChatHearsThatTheBudgetIsUsedUp(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, func(p string) string {
		if strings.Contains(p, "from Kaji") {
			return "for the owner"
		}
		return "answer"
	}, protocol.BotConnector{})
	raise := useUpDay(t, f)
	allowTelegram(t, f, b, "@User7")
	tg.write(7, 7, "hello")
	if m := tg.answer(t); !strings.Contains(m["text"], "tomorrow") {
		t.Fatalf("answer = %v", m)
	}
	id := f.sessions.List("", false)[0].ID
	if _, err := f.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "from Kaji"}); err != nil {
		t.Fatal(err)
	}
	tg.silent(t)
	raise()
	if m := tg.answer(t); m["text"] != "answer" {
		t.Fatalf("answer on the next day = %v", m)
	}
}
