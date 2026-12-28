package protocol

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDigestSummarySaysWhatEachSessionWaitsFor(t *testing.T) {
	now := time.Now()
	d := &ControlDigest{}
	for i := range 40 {
		id := fmt.Sprintf("se-%02d", i)
		d.NeedsInput = append(d.NeedsInput, ControlNeedsInput{
			Session: HookSession{ID: id, Title: "Work " + id}, HostName: "alpha", Since: now.Add(-time.Duration(i) * time.Minute), AgeSeconds: int64(i * 60),
			Needs: []ControlNeed{{SessionNeed: SessionNeed{Kind: NeedDecision, Text: "Should " + id + " drop the old table?"}}},
		})
	}
	d.NeedsInput = append(d.NeedsInput, ControlNeedsInput{Session: HookSession{ID: "se-old"}, HostName: "beta", Since: now.Add(-3 * time.Hour), AgeSeconds: 3 * 3600})
	got := (&HookEvent{Type: HookControlDigest, Digest: d}).Describe()
	for i := range 40 {
		if want := fmt.Sprintf(`"Work se-%02d" (se-%02d) on alpha has waited %s: a decision: Should se-%02d drop the old table?.`, i, i, PlainAge(time.Duration(i)*time.Minute), i); !strings.Contains(got, want) {
			t.Errorf("the summary lacks %q: %s", want, got)
		}
	}
	if old, first := strings.Index(got, `"se-old" on beta has waited 3h`), strings.Index(got, `"Work se-39"`); old < 0 || old > first {
		t.Errorf("the longest wait has to come first: %s", got)
	}
}

func TestDigestSummarySaysWhySessionsFailed(t *testing.T) {
	now := time.Now()
	at := func(ago time.Duration) *time.Time { return new(now.Add(-ago)) }
	d := &ControlDigest{Sessions: []ControlSessionReport{
		{SessionID: "se-1", Title: "Oldest", State: HookStateFailed, Error: "first", UpdatedAt: at(4 * time.Hour)},
		{SessionID: "se-2", Title: "Codex", HostName: "alpha", State: HookStateFailed, Error: "prepare codex:\nexit status 1", UpdatedAt: at(time.Minute)},
		{SessionID: "se-3", State: HookStateFailed, Error: "no credit.", UpdatedAt: at(time.Hour)},
		{SessionID: "se-4", Title: "Works", State: HookStateRunning, Error: "stale"},
		{SessionID: "se-5", Title: "Offline", State: HookStateFailed, Error: "no login", ProgressAt: at(2 * time.Hour)},
	}}
	got := (&HookEvent{Type: HookControlDigest, Digest: d}).Describe()
	if want := ` "Codex" on alpha failed: prepare codex: exit status 1. "se-3" failed: no credit. "Offline" failed: no login.`; !strings.HasSuffix(got, want) {
		t.Errorf("summary = %q, want it to end with %q", got, want)
	}
}
