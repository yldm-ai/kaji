package placement

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskTier is the tier of protocol.TaskTier. An answer of the classifier below only advises on it.
type TaskTier = protocol.TaskTier

const (
	TaskTierLight    = protocol.TaskTierLight
	TaskTierStandard = protocol.TaskTierStandard
	TaskTierHeavy    = protocol.TaskTierHeavy
)

// The words that RuleTier goes by. Those of building are wide, as light work that turns out to build suffers most.
var (
	heavyWords = regexp.MustCompile(`(?i)\b(full|entire|whole|complete) (\w+ )?(test suite|build|rebuild)\b|\b(clean|release|production) build\b|\brebuild (everything|all|from scratch)\b|\bbuild from (scratch|source)\b|\bcross-?compil|\bbenchmarks?\b|\b(end-to-end|e2e) tests?\b|\bload tests?\b|\b(android|ios) emulator\b|\btinydroid\b|\bbuild (the |an? )?(\w+ )?(images?|installers?|kernel|apk|ipa|dmg)\b`)
	lightWords = regexp.MustCompile(`(?i)\b(typos?|spelling|grammar|wording|proofread|readme|docs|documentation|translat(e|ion|ions)|summari[sz]e|summary|release notes)\b`)
	buildWords = regexp.MustCompile(`(?i)\b(build|builds|compil\w*|tests?|implement\w*|refactor\w*|debug\w*|fix(es)? (the |an? )?(\w+ )?(bug|crash|error|failure)s?|bugs?|crash\w*|migrat\w*|deploy\w*|upgrade|feature)\b`)
)

// lightPrompt is the longest prompt, in bytes, that counts as light: a long one asks for more than its words show.
const lightPrompt = 1000

// RuleTier is the tier of work by fixed rules, with what decided. said is what the request asks for and project what the repository says in kaji.yaml; without them the words of the prompt count. In doubt work is standard.
func RuleTier(said, project TaskTier, prompt string) (tier TaskTier, because string) {
	tier, because, _ = ruleTierDetail(said, project, prompt)
	return tier, because
}

// ruleTierDetail classifies a task by deterministic rules and reports whether the result is ambiguous (no explicit tier, no decisive rule matched, and a non-empty prompt is present). Returned reasons never include prompt text.
func ruleTierDetail(said, project TaskTier, prompt string) (tier TaskTier, because string, ambiguous bool) {
	switch {
	case said != "":
		return said, "the request says so", false
	case project != "":
		return project, "kaji.yaml says so", false
	}
	if heavyWords.MatchString(prompt) {
		return TaskTierHeavy, "a heavy-work rule matched", false
	}
	if lightWords.MatchString(prompt) && len(prompt) <= lightPrompt && !buildWords.MatchString(prompt) {
		return TaskTierLight, "a light-work rule matched", false
	}
	if strings.TrimSpace(prompt) == "" {
		return TaskTierStandard, "nothing says otherwise", false
	}
	return TaskTierStandard, "nothing says otherwise", true
}

// OrderFor puts the hosts of order that suit work of a tier first, and otherwise keeps their order: large ones for heavy work, and small ones for light work, so that the others stay free. Hosts for overflow come after all others that are large enough. fit is how many of them suit it; the rest are too small.
func OrderFor(tier TaskTier, order []Candidate) (fit int) {
	slices.SortStableFunc(order, func(a, b Candidate) int {
		fa, fb := FitOf(tier, &a.Load), FitOf(tier, &b.Load)
		if a.Overflow != b.Overflow && (fa == FitTooSmall) == (fb == FitTooSmall) {
			return overflowLast(a.Overflow)
		}
		return cmp.Compare(fa, fb)
	})
	for _, c := range order {
		if FitOf(tier, &c.Load) != FitTooSmall {
			fit++
		}
	}
	return fit
}

// Fit is how well the size of a host suits work of a tier; a lower one goes first.
type Fit int

const (
	FitRight    Fit = iota
	FitLarge        // light work leaves it to other work while a small host has room
	FitTooSmall     // it has too few cores
)

// FitOf is how well a host suits work of a tier.
func FitOf(tier TaskTier, l *protocol.HostLoad) Fit {
	switch {
	case l.Caps.BuildsElsewhere:
		// Its size is no matter for work that only thinks here.
		return FitRight
	case !tier.Suits(l.Cores):
		return FitTooSmall
	case tier == TaskTierLight && !small(l):
		return FitLarge
	}
	return FitRight
}

const (
	// JevTargetLatency is the target for a cached/remote Jev classification.
	JevTargetLatency = 70 * time.Millisecond
	// JevDecisionTimeout is the hard upper bound for the selected Jev route.
	// Placement must use rules after this deadline and must never wait for an
	// agent session or another model.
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
