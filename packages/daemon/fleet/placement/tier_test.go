package placement

import (
	"testing"
	"time"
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
