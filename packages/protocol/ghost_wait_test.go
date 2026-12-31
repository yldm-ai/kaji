package protocol

import (
	"testing"
	"time"
)

// The mark of a request that is gone keeps no session waiting, whatever it did when the request went.
func TestAMarkWithoutARequestIsNoWait(t *testing.T) {
	at := time.Now()
	for status, want := range map[SessionStatus]string{
		SessionStatusIdle: HookStateDone, SessionStatusRunning: HookStateRunning, SessionStatusError: HookStateFailed, SessionStatusClosed: HookStateClosed,
	} {
		for _, reason := range []string{"permission:Bash", "question:form"} {
			a := SessionSnapshot{Status: status, LastSequence: 4, AttentionRequired: true, AttentionReason: reason, AttentionTimestamp: &at}
			if got := SessionHookState(a); got != want || SessionHookNeedsInputSince(a) != nil {
				t.Errorf("%s with %s: %s since %v, want %s", status, reason, got, SessionHookNeedsInputSince(a), want)
			}
		}
	}
}
