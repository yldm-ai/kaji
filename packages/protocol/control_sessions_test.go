package protocol

import "testing"

// The IDs come from other computers and the command lines are run as they are, so an ID stays one argument.
func TestCommandsTakeIDsAsOneArgument(t *testing.T) {
	need := func(request string) []ControlNeed {
		return []ControlNeed{{SessionNeed: SessionNeed{Kind: NeedApproval}, RequestID: request, Request: &ControlRequest{Tool: "Bash"}}}
	}
	for _, tt := range []struct{ session, request, want string }{
		{"se-1", "toolu_01:2", "kaji permit allow se-1 toolu_01:2 --on box"},
		{"se-1", "call_1|fc_2", "kaji permit allow se-1 'call_1|fc_2' --on box"},
		{"se-1; echo x", "p", "kaji permit allow 'se-1; echo x' p --on box"},
		{"se-1", "--all", ""},
		{"--all", "p", ""},
		{"", "p", ""},
	} {
		needs := need(tt.request)
		got := ""
		if c := WithCommands(needs, tt.session, " --on box")[0].Commands; c != nil {
			got = c.Approve
		}
		if got != tt.want {
			t.Errorf("session %q, request %q: %q, want %q", tt.session, tt.request, got, tt.want)
		}
		if out := WithCommands(needs, tt.session, "")[0]; out.RequestID != tt.request || needs[0].Commands != nil {
			t.Errorf("session %q, request %q: the need itself changed: %+v", tt.session, tt.request, out)
		}
	}
	if c := WithCommands([]ControlNeed{{SessionNeed: SessionNeed{Kind: NeedDecision}}}, "se-1", "")[0].Commands; c == nil || c.Answer != "kaji send se-1 --no-wait ANSWER" {
		t.Errorf("a need without a request: %+v", c)
	}
}
