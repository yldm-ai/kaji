package company

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSessionsStandWhereTheDigestHasThem checks the section in which the control room lists a session.
func TestSessionsStandWhereTheDigestHasThem(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for name, tc := range map[string]struct {
		session protocol.SessionSnapshot
		state   string
		section ControlSection
		reason  string
	}{
		"runs again after an unread finish": {protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}, protocol.HookStateRunning, SectionWorking, ""},
		"runs again after an error":         {protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, LastError: "exit status 1"}, protocol.HookStateRunning, SectionWorking, ""},
		"said what it needs":                {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, LastSequence: 3, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, Progress: &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: "approval", Text: "May I merge?", Since: time.Now()}}}}, protocol.HookStateNeedsInput, SectionNeeds, "May I merge?"},
		"waits for the usage limit":         {protocol.SessionSnapshot{Status: protocol.SessionStatusError, LastSequence: 3, LastError: "usage limit", UsageLimit: &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &reset}}, protocol.HookStateWaitingReset, SectionIdle, ""},
		"failed":                            {protocol.SessionSnapshot{Status: protocol.SessionStatusError, LastSequence: 3, LastError: "exit status 1"}, protocol.HookStateFailed, SectionFailed, "exit status 1"},
		"finished, unread":                  {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, LastSequence: 3, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}, protocol.HookStateDone, SectionReady, protocol.AttentionFinished},
		"finished":                          {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, LastSequence: 3}, protocol.HookStateDone, SectionIdle, ""},
	} {
		if got := protocol.SessionHookState(tc.session); got != tc.state {
			t.Errorf("%s: the digest has it as %s, want %s", name, got, tc.state)
		}
		st, reason := classifySessionStatus(&tc.session)
		if section := ControlSectionOf(ControlEmployee{Status: st, WaitReason: reason}); section != tc.section || reason != tc.reason {
			t.Errorf("%s: section %v, reason %q, want %v, %q", name, section, reason, tc.section, tc.reason)
		}
	}
}
