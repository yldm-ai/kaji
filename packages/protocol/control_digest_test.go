package protocol

import (
	"strings"
	"testing"
	"time"
)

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
