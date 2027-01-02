package protocol

import (
	"testing"
	"time"
)

func TestApprovalCode(t *testing.T) {
	for text, want := range map[string]string{
		"Open https://github.com/login/device and enter the code 7F3A-91BC": "7F3A-91BC",
		"! First copy your one-time code: WDJB-MJHT":                        "WDJB-MJHT",
		"Your device code is 48213377.":                                     "48213377",
		"Confirm the code `BCDF-GHJK-2345` on the page":                     "BCDF-GHJK-2345",
		"请打开 https://example.com/device 并输入验证码 ABCD-1234":                   "ABCD-1234",
		"Which bucket is the right one?":                                    "",
		"Ticket ABC-1234 is open":                                           "",
		"The code is in https://example.com/ABCD-1234":                      "",
		"Should the verification code EXPIRES setting be longer?":           "",
	} {
		if got := ApprovalCode(text); got != want {
			t.Errorf("%q: code = %q, want %q", text, got, want)
		}
	}
}

func TestPendingApproval(t *testing.T) {
	ask, code := PendingApproval("I started the sign-in.\n\nOpen https://github.com/login/device and enter **7F3A-91BC** as the code. I wait for it.")
	if code != "7F3A-91BC" || ask == "" {
		t.Fatalf("ask = %q, code = %q", ask, code)
	}
	for _, reply := range []string{
		"The sign-in page is https://github.com/login/device.",
		"The code review of ABCD-1234 is finished.",
		"",
	} {
		if ask, code := PendingApproval(reply); ask != "" || code != "" {
			t.Errorf("%q: ask = %q, code = %q", reply, ask, code)
		}
	}
}

func TestNeedsKeepTheirCode(t *testing.T) {
	now := time.Now()
	report := func(p *SessionProgress, n SessionNeed, at time.Time) *SessionProgress {
		t.Helper()
		next, err := p.Apply(SessionProgressReport{Phase: PhaseBlocked, Needs: []SessionNeed{n}}, at)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	p := report(nil, SessionNeed{Kind: NeedApproval, Text: "Open https://github.com/login/device and enter code AAAA-1111"}, now)
	if p.PendingCode() != "AAAA-1111" {
		t.Fatalf("needs = %+v", p.Needs)
	}
	p = report(p, SessionNeed{Kind: NeedApproval, Text: "Confirm the sign-in", Code: "BBBB-2222"}, now)
	later := now.Add(time.Minute)
	if same := report(p, SessionNeed{Kind: NeedApproval, Text: "Confirm the sign-in", Code: "BBBB-2222"}, later); !same.Needs[0].Since.Equal(now) {
		t.Errorf("a repeated need is from %v, want %v", same.Needs[0].Since, now)
	}
	// A new code is a new request.
	if other := report(p, SessionNeed{Kind: NeedApproval, Text: "Confirm the sign-in", Code: "CCCC-3333"}, later); !other.Needs[0].Since.Equal(later) {
		t.Errorf("another code is from %v, want %v", other.Needs[0].Since, later)
	}
}

// A code that was confirmed or ran out is asked for no more, and what else the session needs stays.
func TestCodesAreOverWithTheirSignIn(t *testing.T) {
	now := time.Now()
	var none *SessionProgress
	if none.CodesOver(now) != nil || none.HeardOfSignIn() != nil {
		t.Error("a session without progress got some")
	}
	p := none.AwaitsApproval("Enter the code AAAA-1111", "AAAA-1111", now)
	if p.CodesOver(now.Add(-time.Second)).PendingCode() == "" {
		t.Error("a code that was asked for later is gone")
	}
	over := p.SignInOver(now)
	if p.PendingCode() == "" || over.PendingCode() != "" || len(over.Needs) != 1 || over.Needs[0].Kind != NeedInput || over.Needs[0].Routine || ApprovalCode(over.Needs[0].Text) != "" {
		t.Errorf("after the sign-in: %+v", over)
	}
	if left := over.HeardOfSignIn(); left != nil {
		t.Errorf("after the agent went on: %+v", left)
	}
	if left := p.HeardOfSignIn(); left.PendingCode() != "AAAA-1111" {
		t.Errorf("a code that still waits is gone: %+v", left)
	}
	both := &SessionProgress{Phase: PhaseBlocked, Needs: []SessionNeed{{Kind: NeedApproval, Text: "the code", Code: "AAAA-1111", Since: now}, {Kind: NeedDecision, Text: "Which region?", Since: now}}}
	if left := both.SignInOver(now); len(left.Needs) != 1 || left.Needs[0].Text != "Which region?" || left.Phase != PhaseBlocked {
		t.Errorf("the other need: %+v", left)
	}
}
