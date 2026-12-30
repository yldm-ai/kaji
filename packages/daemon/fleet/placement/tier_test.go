package placement

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAcceptJevDecisionRequiresTypedConfidentFastResult(t *testing.T) {
	good := JevDecision{Tier: TaskTierStandard, Confidence: .9, Latency: 120 * time.Millisecond}
	if !AcceptJevDecision(good) {
		t.Fatal("accepted Jev decision was rejected")
	}
	for name, d := range map[string]JevDecision{
		"unknown tier":       {Tier: "turbo", Confidence: .99, Latency: 100 * time.Millisecond},
		"low confidence":     {Tier: TaskTierHeavy, Confidence: .74, Latency: 100 * time.Millisecond},
		"over deadline":      {Tier: TaskTierLight, Confidence: .99, Latency: JevDecisionTimeout + time.Millisecond},
		"negative latency":   {Tier: TaskTierLight, Confidence: .99, Latency: -time.Millisecond},
		"invalid confidence": {Tier: TaskTierLight, Confidence: 1.01, Latency: 100 * time.Millisecond},
	} {
		if AcceptJevDecision(d) {
			t.Errorf("%s: accepted invalid decision %+v", name, d)
		}
	}
}

func TestRuleTier(t *testing.T) {
	for prompt, want := range map[string]TaskTier{
		"":                       TaskTierStandard,
		"Fix the login redirect": TaskTierStandard,
		"Add a test for the parser and run all tests": TaskTierStandard,
		"Update the docs and fix the failing test":    TaskTierStandard,
		"Implement the documentation search":          TaskTierStandard,
		"Fix a typo in the README":                    TaskTierLight,
		"Translate the settings page into German":     TaskTierLight,
		"Summarize yesterday's pull requests":         TaskTierLight,
		"README " + strings.Repeat("and more ", 200):  TaskTierStandard,
		"Run the full test suite and fix what fails":  TaskTierHeavy,
		"Do a release build for all platforms":        TaskTierHeavy,
		"Build the docker image":                      TaskTierHeavy,
		"Check the page in the Android emulator":      TaskTierHeavy,
		"Cross-compile the daemon":                    TaskTierHeavy,
	} {
		if got, why := RuleTier("", "", prompt); got != want {
			t.Errorf("%.60q is %s, as %s; want %s", prompt, got, why, want)
		}
	}
	if got, _ := RuleTier("", TaskTierHeavy, "Fix a typo"); got != TaskTierHeavy {
		t.Errorf("kaji.yaml is ignored: %s", got)
	}
	if got, _ := RuleTier(TaskTierLight, TaskTierHeavy, "Run the full test suite"); got != TaskTierLight {
		t.Errorf("the request is ignored: %s", got)
	}
}

func TestOrderForATier(t *testing.T) {
	host := func(id string, cores int) Candidate {
		return Candidate{Host: Host{ID: id}, Load: protocol.HostLoad{Cores: cores}}
	}
	for tier, want := range map[TaskTier]struct {
		order string
		fit   int
	}{
		"":               {"four eight unknown two", 3},
		TaskTierStandard: {"four eight unknown two", 3},
		TaskTierLight:    {"two four eight unknown", 4},
		TaskTierHeavy:    {"eight unknown four two", 2},
	} {
		order := []Candidate{host("four", 4), host("eight", 8), host("unknown", 0), host("two", 2)}
		fit := OrderFor(tier, order)
		ids := make([]string, len(order))
		for i, c := range order {
			ids[i] = c.ID
		}
		if got := strings.Join(ids, " "); got != want.order || fit != want.fit {
			t.Errorf("%q: %s with %d that fit, want %+v", tier, got, fit, want)
		}
	}
}
