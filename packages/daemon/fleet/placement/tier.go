package placement

import "time"

// TaskTier is an advisory workload class. It may tune the session estimate,
// but it never changes host safety limits, cloud budgets, or provider order.
type TaskTier string

const (
	TaskTierLight    TaskTier = "light"
	TaskTierStandard TaskTier = "standard"
	TaskTierHeavy    TaskTier = "heavy"
)

const (
	// JevTargetLatency is the target for a cached/remote Jev classification.
	JevTargetLatency = 70 * time.Millisecond
	// JevDecisionTimeout is the hard upper bound for the selected Jev preview
	// route. Placement must use rules after this deadline and must never wait
	// for an agent session or another model.
	JevDecisionTimeout = 2 * time.Second
	// JevMinimumConfidence rejects an ambiguous classification in favor of rules.
	JevMinimumConfidence = 0.75
)

// JevDecision is the only model output placement may consume. It is deliberately
// small and closed over the supported tiers so arbitrary model text cannot enter
// the sizing path.
type JevDecision struct {
	Tier       TaskTier
	Confidence float64
	Latency    time.Duration
}

// AcceptJevDecision validates a Jev result. A false result means the caller
// must immediately use its deterministic rule classification.
func AcceptJevDecision(d JevDecision) bool {
	if d.Latency < 0 || d.Latency > JevDecisionTimeout || d.Confidence < JevMinimumConfidence || d.Confidence > 1 {
		return false
	}
	switch d.Tier {
	case TaskTierLight, TaskTierStandard, TaskTierHeavy:
		return true
	default:
		return false
	}
}
