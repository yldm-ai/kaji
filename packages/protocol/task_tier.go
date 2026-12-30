package protocol

import (
	"fmt"
	"slices"
	"strings"
)

// TaskTier is how large a machine a piece of work needs. It chooses the machine of a new cloud node and which hosts are preferred. It never changes the caps of a host, a budget or who may use what. Empty means that nobody said it, and the daemon goes by its rules.
type TaskTier string

const (
	// TaskTierLight is work that hardly builds: texts, translations, summaries.
	TaskTierLight TaskTier = "light"
	// TaskTierStandard is everything else.
	TaskTierStandard TaskTier = "standard"
	// TaskTierHeavy is a build or test run that keeps many cores busy for long.
	TaskTierHeavy TaskTier = "heavy"
)

// TaskTiers lists the tiers from small to large.
var TaskTiers = []TaskTier{TaskTierLight, TaskTierStandard, TaskTierHeavy}

// HeavyHostCores is the fewest cores of a machine for heavy work.
const HeavyHostCores = 8

// Validate accepts the tiers and an empty one.
func (t TaskTier) Validate() error {
	if t == "" || slices.Contains(TaskTiers, t) {
		return nil
	}
	names := make([]string, len(TaskTiers))
	for i, tier := range TaskTiers {
		names[i] = string(tier)
	}
	return fmt.Errorf("unknown tier %q; use %s", string(t), strings.Join(names, ", "))
}

// MinCores is the fewest cores of a machine that suits the tier, 0 when any does.
func (t TaskTier) MinCores() int {
	switch t {
	case TaskTierLight:
		return 0
	case TaskTierHeavy:
		return HeavyHostCores
	}
	return SmallHostCores + 1
}

// Suits reports whether a machine with that many cores is large enough for the tier. One whose cores are unknown is.
func (t TaskTier) Suits(cores int) bool { return cores <= 0 || cores >= t.MinCores() }

// TierOfCores is the tier that a machine is made for, standard when its cores are unknown.
func TierOfCores(cores int) TaskTier {
	switch {
	case cores <= 0:
		return TaskTierStandard
	case cores <= SmallHostCores:
		return TaskTierLight
	case cores >= HeavyHostCores:
		return TaskTierHeavy
	}
	return TaskTierStandard
}
