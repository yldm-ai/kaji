//go:build !js

package agentworker

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
)

func TestWorkerKnowsWhereTheCostCounterStands(t *testing.T) {
	raw, err := json.Marshal(requestToWire(providers.TurnRequest{CostSoFar: 1.25}))
	if err != nil {
		t.Fatal(err)
	}
	var w wireRequest
	if err := json.Unmarshal(raw, &w); err != nil || w.request().CostSoFar != 1.25 {
		t.Fatalf("the worker gets %v, %v", w.request().CostSoFar, err)
	}
}
