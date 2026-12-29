package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestRecheckNeedsDelay(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 2 * time.Hour, "off": 0, "0": 0, "90m": 90 * time.Minute, "1d": 24 * time.Hour} {
		if got, err := (DaemonConfig{RecheckNeedsAfter: raw}).RecheckNeedsDelay(); err != nil || got != want {
			t.Errorf("%q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"soon", "-1h", "1m"} {
		if _, err := (DaemonConfig{RecheckNeedsAfter: raw}).RecheckNeedsDelay(); err == nil || !strings.Contains(err.Error(), "recheck_needs_after") {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

// The pause doubles each time, and after the last recheck only an answer ends the wait.
func TestRecheckDue(t *testing.T) {
	start := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	p, err := (*SessionProgress)(nil).Apply(SessionProgressReport{Phase: PhaseBlocked, Needs: []SessionNeed{{Kind: NeedApproval, Text: "May I run the deploy again?"}}}, start)
	if err != nil {
		t.Fatal(err)
	}
	at := start
	for _, pause := range []time.Duration{2 * time.Hour, 4 * time.Hour, 8 * time.Hour} {
		if p.RecheckDue(start, at.Add(pause-time.Minute), 2*time.Hour) || !p.RecheckDue(start, at.Add(pause), 2*time.Hour) {
			t.Fatalf("after %+v the next recheck is not due after %s", p.Recheck, pause)
		}
		at = at.Add(pause)
		p = p.Rechecked(false, at)
		// The session says that it still needs the same.
		if p, err = p.Apply(SessionProgressReport{Phase: PhaseBlocked, Needs: []SessionNeed{{Kind: NeedApproval, Text: "May I run the deploy again?"}}}, at); err != nil || !p.NeedsSince().Equal(start) {
			t.Fatalf("needs since %v, %v", p.NeedsSince(), err)
		}
	}
	if p.Recheck.Times != MaxSessionRechecks || p.RecheckDue(start, at.Add(1000*time.Hour), 2*time.Hour) {
		t.Errorf("rechecked without an end: %+v", p.Recheck)
	}
	if p.RecheckDue(start, at, 0) {
		t.Error("rechecked although it is off")
	}
	if got := p.Resumed(true); got != nil {
		t.Errorf("an answer left %+v", got)
	}
	if done, err := p.Apply(SessionProgressReport{Phase: PhaseDone}, at); err != nil || done.Recheck != nil || done.Needs != nil {
		t.Errorf("done left %+v, %v", done, err)
	}
}

func TestRecheckPromptApprovesNothing(t *testing.T) {
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	p := &SessionProgress{Needs: []SessionNeed{{Kind: NeedCredentials, Text: "write access to acme/app", Since: now.Add(-3 * time.Hour)}}}
	got := RecheckPrompt(p, now.Add(-3*time.Hour), now, false, true, []string{"https://github.com/acme/app/pull/7"})
	for _, want := range []string{"credentials: write access to acme/app", "restarted your agent", "pull/7", "approves nothing", "phase done"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in:\n%s", want, got)
		}
	}
	if got := RecheckPrompt(nil, now, now, true, true, nil); !strings.Contains(got, "sign-in was refused") {
		t.Errorf("sign-in: %s", got)
	}
}
