package protocol

import (
	"strings"
	"testing"
	"time"
)

func BenchmarkPass9RoutineAsk_Simple(b *testing.B) {
	msg := "All tests pass and the branch feat/add-auth is ready. Should I push and open a pull request against main?"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !RoutineAsk(msg) {
			b.Fatal("expected routine ask")
		}
	}
}

func BenchmarkPass9RoutineAsk_NonRoutine(b *testing.B) {
	msg := "The migration will drop the legacy table in production. Should I proceed and delete the backup rows?"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if RoutineAsk(msg) {
			b.Fatal("expected non-routine ask")
		}
	}
}

func BenchmarkPass9TrailingAsk_LongReply(b *testing.B) {
	reply := strings.Repeat("Implemented the handler and updated the unit tests for edge cases.\n\n", 12) +
		"```go\nfunc foo() error {\n\treturn nil\n}\n```\n\n" +
		"Everything is green and committed locally. Let me know if you want anything adjusted."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = TrailingAsk(reply)
	}
}

func BenchmarkPass9TrailingAsk_Routine(b *testing.B) {
	reply := strings.Repeat("Updated packages/daemon/server and verified race tests.\n\n", 8) +
		"Should I push the branch and open a pull request?"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ask, ok := TrailingAsk(reply)
		if ask == "" || !ok {
			b.Fatalf("expected routine trailing ask, got ask=%q ok=%v", ask, ok)
		}
	}
}

func BenchmarkPass9BoardPauseEnd_Active(b *testing.B) {
	ar := BoardAutoRun{Enabled: true, Pause: "00:00-06:00, 12:00-13:30, 22:30-02:00"}
	at := time.Date(2026, 12, 27, 23, 15, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ar.PauseEnd(at).IsZero() {
			b.Fatal("expected non-zero pause end")
		}
	}
}

func BenchmarkPass9BoardPauseEnd_Outside(b *testing.B) {
	ar := BoardAutoRun{Enabled: true, Pause: "00:00-06:00, 12:00-13:30, 22:30-02:00"}
	at := time.Date(2026, 12, 27, 15, 30, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !ar.PauseEnd(at).IsZero() {
			b.Fatal("expected zero pause end")
		}
	}
}

func BenchmarkPass9NormalizePauseHours(b *testing.B) {
	raw := "14-18, 22:30 - 6, 08:00-09:15"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := NormalizePauseHours(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass9HookBacklogAdd(b *testing.B) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	events := []*HookEvent{
		{ID: "e1", Type: HookSessionFinished, Time: now},
		{ID: "e2", Type: HookSessionProgress, Time: now.Add(time.Minute)},
		{ID: "e3", Type: HookSessionIdle, Time: now.Add(2 * time.Minute)},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var bl HookBacklog
		for j := 0; j < 20; j++ {
			bl.Add(events[j%len(events)])
		}
	}
}

func BenchmarkPass9NewEventLatency(b *testing.B) {
	took := make([]time.Duration, 200)
	for i := range took {
		took[i] = time.Duration((i*37)%500+10) * time.Millisecond
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if NewEventLatency(took) == nil {
			b.Fatal("nil latency")
		}
	}
}

func TestPass9HookBacklogAddParity(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	var b HookBacklog
	b.Add(&HookEvent{Type: HookSessionFinished, Time: t0.Add(time.Minute)})
	b.Add(&HookEvent{Type: HookSessionIdle, Time: t0})
	b.Add(&HookEvent{
		Type: HookEventsBacklog,
		Time: t0.Add(5 * time.Minute),
		Backlog: &HookBacklog{
			Count: 3,
			Types: map[string]int{HookSessionFinished: 2, HookSessionProgress: 1},
			From:  t0.Add(-time.Minute),
			To:    t0.Add(3 * time.Minute),
		},
	})
	if b.Count != 5 || !b.From.Equal(t0.Add(-time.Minute)) || !b.To.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("unexpected backlog: %+v", b)
	}
	if b.Types[HookSessionFinished] != 3 || b.Types[HookSessionIdle] != 1 || b.Types[HookSessionProgress] != 1 {
		t.Fatalf("unexpected types: %+v", b.Types)
	}
}
