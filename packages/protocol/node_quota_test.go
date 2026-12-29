package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestNodeQuotaStates(t *testing.T) {
	for left, want := range map[float64]NodeQuotaState{50: "", 12.6: "", 12.5: NodeQuotaLow, 5.1: NodeQuotaLow, 5: NodeQuotaNearlyUsed, 0.01: NodeQuotaNearlyUsed, 0: NodeQuotaUsed, -1: NodeQuotaUsed} {
		if got := NodeQuotaOf(left, 50); got != want {
			t.Errorf("%v of 50 is %q, want %q", left, got, want)
		}
	}
	if !NodeQuotaWorse("", NodeQuotaLow) || NodeQuotaWorse(NodeQuotaUsed, NodeQuotaLow) || NodeQuotaWorse(NodeQuotaLow, NodeQuotaLow) {
		t.Error("the steps are in another order")
	}
}

func TestQuotaEventsSayWhatHappens(t *testing.T) {
	for left, want := range map[float64]string{
		12.5: "host: the token has 12.50 of its 50 USD left.",
		4:    "host: the token has 4.00 of its 50 USD left. The computer gets no new work.",
	} {
		if got := (&HookAuth{Name: "the token", LimitUSD: 50, LeftUSD: &left}).describe(HookAuthQuotaLow, time.Time{}, "host"); got != want {
			t.Errorf("%v left: %s", left, got)
		}
	}
	if got := (&HookAuth{Name: "the token", LimitUSD: 50}).describe(HookAuthQuotaUsed, time.Time{}, "host"); !strings.Contains(got, "has spent its 50 USD") {
		t.Error(got)
	}
	if got := (&HookAuth{Name: "the token", LimitUSD: UnlimitedEveryAPIQuotaUSD}).describe(HookAuthQuotaUsed, time.Time{}, "host"); strings.Contains(got, "-1") || !strings.Contains(got, "has spent the quota") {
		t.Error(got)
	}
}
