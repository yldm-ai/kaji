//go:build !js

package bots

import (
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot that looks around waits up to 45 seconds for its session, and every bot does so after the other. The queue of the studio is served meanwhile.
func TestLookAroundDoesNotHoldUpTheQueue(t *testing.T) {
	svc, _ := newTestBotsService(t)
	if _, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout", LookAroundEnabled: new(true), LookAroundHours: 4}); err != nil {
		t.Fatal(err)
	}
	looking, goOn := make(chan struct{}), make(chan struct{})
	begun := sync.OnceFunc(func() { close(looking) })
	svc.deps.OnBotChanged = func(ev protocol.BotChangedEvent) {
		if ev.Bot != nil && ev.Bot.LastLookAroundAt != nil {
			begun()
			<-goOn
		}
	}
	checks := make(chan time.Time)
	go svc.backgroundLoop(checks)
	checks <- time.Date(2026, 6, 3, 12, 0, 0, 0, cronwake.Zone())
	select {
	case <-looking:
	case <-time.After(20 * time.Second):
		t.Fatal("the bot does not look around")
	}
	svc.wakeQueue()
	for deadline := time.Now().Add(10 * time.Second); len(svc.queueWake) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the queue waits for the bot that looks around")
			break
		}
	}
	// The end of the service still waits for the check, which writes into the store.
	closed := make(chan struct{})
	go func() {
		svc.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Error("the service closed during a check")
	case <-time.After(200 * time.Millisecond):
	}
	close(goOn)
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("the service does not close")
	}
}
