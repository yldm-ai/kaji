//go:build !js

package placement

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// PlacementDecisionInput holds the task details and live candidate hosts for a
// single automatic placement (--on auto) evaluation.
type PlacementDecisionInput struct {
	Prompt            string
	SaidTier          TaskTier
	ProjectTier       TaskTier
	Provider          string
	RequiredTools     []string
	RequireKubeconfig bool
	ControlServerID   string
	AskingServerID    string
	Candidates        []Candidate
	// Known is the constraint that an earlier look accepted for the same task, and
	// KnownConfidence how sure it was. It is about the task and not about the hosts,
	// so neither a later answer nor a failure takes it back.
	Known           TaskConstraint
	KnownConfidence float64
}

// PlacementDecisionResult is the complete, secret-free outcome of evaluating
// automatic placement via TypeSafe Jev (or falling back to deterministic rules).
type PlacementDecisionResult struct {
	// Source is "jev" when TypeSafe Jev decided placement, or "rules" on fallback.
	Source string
	Model  string

	// Ordered is the final candidate order to attempt reservations against.
	// Excluded holds candidates filtered out by a Jev-identified locality
	// constraint, keyed by Candidate.ID, with a human-readable reason.
	Ordered  []Candidate
	Excluded map[string]string

	// ChosenHost is the name of the top host selected by Jev (empty on pure rules fallback).
	ChosenHost           string
	HostConfidence       float64
	Constraint           TaskConstraint
	ConstraintConfidence float64
	ConstraintAccepted   bool

	// Tier is the resolved compute tier and its classification details.
	Tier           TaskTier
	TierConfidence float64
	TierSource     string
	TierClass      TierClassification

	Latency        time.Duration
	Fallback       string
	FallbackDetail string
}

// AllowsCloudGrow reports whether the cloud pool may spin up a new Linux cloud
// node for this placement. Local-constrained tasks must never grow cloud nodes.
func (r PlacementDecisionResult) AllowsCloudGrow() bool {
	if !r.ConstraintAccepted {
		return true
	}
	return r.Constraint.AllowsCloud()
}

// PlainReason formats a secret-free explanation of why Jev chose this host and
// constraint, or why placement fell back to deterministic rules.
func (r PlacementDecisionResult) PlainReason() string {
	ms := r.Latency.Milliseconds()
	model := cmp.Or(r.Model, jevDefaultModel)
	if r.Source == "jev" {
		parts := []string{"model " + model}
		if r.ChosenHost != "" {
			if r.HostConfidence > 0 {
				parts = append(parts, fmt.Sprintf("host %s conf %.2f", r.ChosenHost, r.HostConfidence))
			} else {
				parts = append(parts, "host "+r.ChosenHost)
			}
		}
		if r.ConstraintAccepted && r.Constraint != "" {
			parts = append(parts, fmt.Sprintf("constraint %s conf %.2f", r.Constraint, r.ConstraintConfidence))
		}
		if summary := constraintDecisionSummary(r.Constraint, r.ConstraintAccepted, r.Ordered); summary != "" {
			parts = append(parts, summary)
		}
		parts = append(parts, fmt.Sprintf("latency %dms", ms))
		return "placement by jev (" + strings.Join(parts, ", ") + ")"
	}
	fb := cmp.Or(r.Fallback, JevFallbackRequestError)
	if r.FallbackDetail != "" {
		return fmt.Sprintf("placement by rules (fallback %s: %s, latency %dms)", fb, r.FallbackDetail, ms)
	}
	return fmt.Sprintf("placement by rules (fallback %s, latency %dms)", fb, ms)
}

// Telemetry converts r into the wire-safe PlacementJevTelemetry payload.
func (r PlacementDecisionResult) Telemetry() *protocol.PlacementJevTelemetry {
	return &protocol.PlacementJevTelemetry{
		Source:               r.Source,
		Model:                r.Model,
		ChosenHost:           r.ChosenHost,
		HostConfidence:       r.HostConfidence,
		Constraint:           r.Constraint,
		ConstraintConfidence: r.ConstraintConfidence,
		Tier:                 r.Tier,
		TierConfidence:       r.TierConfidence,
		LatencyMs:            r.Latency.Milliseconds(),
		Fallback:             r.Fallback,
		FallbackDetail:       r.FallbackDetail,
		Reason:               r.PlainReason(),
	}
}

func constraintDecisionSummary(c TaskConstraint, accepted bool, ordered []Candidate) string {
	if !accepted {
		return ""
	}
	switch c {
	case TaskConstraintNone:
		if len(ordered) > 0 && ordered[0].Cloud {
			return "pure-code task routed to cloud node using live CPU/memory/slots"
		}
		return "pure-code task routed by live CPU/memory/slots"
	case TaskConstraintBWCredentials:
		return "pinned off cloud to local credential host"
	case TaskConstraintLocalFiles:
		return "pinned off cloud to local host for local files"
	case TaskConstraintWindows:
		return "pinned off cloud to Windows physical host"
	case TaskConstraintIOSSimulator:
		return "pinned off cloud to macOS host for iOS simulator"
	case TaskConstraintGiteaIntranet:
		return "pinned off cloud to local host for Gitea intranet"
	default:
		return ""
	}
}

// HostMatchesConstraint reports whether candidate host h with live load satisfies
// a Jev-identified TaskConstraint. Any non-none constraint excludes cloud nodes.
func HostMatchesConstraint(h Host, load protocol.HostLoad, constraint TaskConstraint, askingServerID string) (bool, string) {
	switch constraint {
	case "", TaskConstraintNone:
		return true, ""
	case TaskConstraintBWCredentials:
		if h.Cloud {
			return false, "cloud node cannot access local bw credentials"
		}
		return true, ""
	case TaskConstraintLocalFiles:
		if h.Cloud {
			return false, "cloud node cannot access local files"
		}
		if askingServerID != "" && h.ServerID != "" && h.ServerID != askingServerID {
			return false, "local files reside on the requesting host"
		}
		return true, ""
	case TaskConstraintWindows:
		if h.Cloud {
			return false, "cloud node is not a Windows physical machine"
		}
		if osLabel := strings.ToLower(load.Caps.Labels[protocol.HostLabelOS]); osLabel != "" && osLabel != "windows" && !hasTrueLabel(load.Caps.Labels, "windows") {
			return false, "requires a Windows physical host (host os is " + osLabel + ")"
		}
		return true, ""
	case TaskConstraintIOSSimulator:
		if h.Cloud {
			return false, "cloud node cannot run iOS simulator"
		}
		if osLabel := strings.ToLower(load.Caps.Labels[protocol.HostLabelOS]); osLabel != "" && osLabel != "darwin" && !hasTrueLabel(load.Caps.Labels, "ios") && !hasTrueLabel(load.Caps.Labels, "ios-simulator") {
			return false, "requires a macOS host for iOS simulator (host os is " + osLabel + ")"
		}
		return true, ""
	case TaskConstraintGiteaIntranet:
		if h.Cloud {
			return false, "cloud node cannot reach Gitea intranet"
		}
		return true, ""
	default:
		return true, ""
	}
}

// DecidePlacement evaluates automatic placement (--on auto) through TypeSafe Jev
// (jev-latest) by default, sending task constraints and live host CPU/memory/slots.
// On any error, timeout, missing credential, or low-confidence decision it falls
// back immediately to deterministic rules and records the exact fallback reason.
func (c *TierClassifier) DecidePlacement(ctx context.Context, in PlacementDecisionInput) PlacementDecisionResult {
	start := time.Now()
	ruleTier, ruleWhy, ambiguous := ruleTierDetail(in.SaidTier, in.ProjectTier, in.Prompt)
	known := in.Known != ""
	var excluded map[string]string
	if known {
		in.Candidates, excluded = filterCandidatesByConstraint(in.Candidates, in.Known, in.AskingServerID)
	}
	baseOrder := slices.Clone(in.Candidates)
	OrderFor(ruleTier, baseOrder)

	fallbackResult := func(reason, detail string, conf float64, tierClass TierClassification) PlacementDecisionResult {
		res := PlacementDecisionResult{
			Source:         "rules",
			Model:          c.model,
			Ordered:        baseOrder,
			Tier:           tierClass.Tier,
			TierConfidence: tierClass.Confidence,
			TierSource:     tierClass.Source,
			TierClass:      tierClass,
			HostConfidence: conf,
			Latency:        time.Since(start),
			Fallback:       reason,
			FallbackDetail: detail,
		}
		if known {
			res.Excluded, res.Constraint, res.ConstraintConfidence, res.ConstraintAccepted = excluded, in.Known, in.KnownConfidence, true
		}
		c.recordPlacement(res)
		c.record(tierClass)
		return res
	}

	if known && in.Known != TaskConstraintNone && len(baseOrder) < 2 {
		// The constraint leaves no choice, so there is nothing to ask. The tier stays what the earlier look found.
		res := PlacementDecisionResult{
			Source:               "jev",
			Model:                c.model,
			Ordered:              baseOrder,
			Excluded:             excluded,
			Constraint:           in.Known,
			ConstraintConfidence: in.KnownConfidence,
			ConstraintAccepted:   true,
			Latency:              time.Since(start),
		}
		if len(baseOrder) == 1 {
			res.ChosenHost, res.HostConfidence = baseOrder[0].Name, in.KnownConfidence
		}
		return res
	}

	defaultTierClass := func(fb string) TierClassification {
		if !ambiguous {
			return TierClassification{
				Tier:       ruleTier,
				RuleTier:   ruleTier,
				Source:     "rules",
				Ambiguous:  false,
				RuleReason: ruleWhy,
			}
		}
		return TierClassification{
			Tier:       ruleTier,
			RuleTier:   ruleTier,
			Source:     "rules",
			Latency:    time.Since(start),
			Ambiguous:  true,
			RuleReason: ruleWhy,
			Fallback:   fb,
		}
	}

	if c.placementDecider == nil {
		tc := c.Classify(ctx, in.SaidTier, in.ProjectTier, in.Prompt)
		OrderFor(tc.Tier, baseOrder)
		res := PlacementDecisionResult{
			Source:         "rules",
			Model:          c.model,
			Ordered:        baseOrder,
			Tier:           tc.Tier,
			TierConfidence: tc.Confidence,
			TierSource:     tc.Source,
			TierClass:      tc,
			Latency:        time.Since(start),
			Fallback:       JevFallbackRequestError,
			FallbackDetail: "placement decider is not configured",
		}
		c.recordPlacement(res)
		return res
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		fb, detail := JevFallbackCanceled, "caller context was canceled"
		if errors.Is(err, context.DeadlineExceeded) {
			fb, detail = JevFallbackTimeout, "caller deadline exceeded"
		}
		return fallbackResult(fb, detail, 0, defaultTierClass(fb))
	}

	hostInputs, keyToIndex := buildPlacementHostInputs(baseOrder, in.ControlServerID, in.AskingServerID)
	normalizedTask := normalizeJevTask(in.Prompt)
	askTier := in.SaidTier == "" && in.ProjectTier == ""

	jevIn := PlacementInput{
		Task:              normalizedTask,
		ExplicitTier:      cmp.Or(in.SaidTier, in.ProjectTier),
		Provider:          in.Provider,
		RequiredTools:     in.RequiredTools,
		RequireKubeconfig: in.RequireKubeconfig,
		Hosts:             hostInputs,
		AskTier:           askTier,
	}

	flightKey := placementFlightKey(c.model, jevIn)
	waitCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	ch := c.placementFlight.DoChan(flightKey, func() (any, error) {
		callCtx, callCancel := context.WithTimeout(context.Background(), c.timeout)
		defer callCancel()
		return c.placementDecider.DecidePlacement(callCtx, jevIn)
	})

	var clientRes PlacementClientResult
	var callErr error
	select {
	case <-waitCtx.Done():
		fb, detail := JevFallbackTimeout, fmt.Sprintf("placement decision timed out after %s", c.timeout)
		if errors.Is(ctx.Err(), context.Canceled) {
			fb, detail = JevFallbackCanceled, "caller context was canceled"
		}
		return fallbackResult(fb, detail, 0, defaultTierClass(fb))
	case out := <-ch:
		clientRes, _ = out.Val.(PlacementClientResult)
		callErr = out.Err
	}

	elapsed := max(clientRes.Latency, time.Since(start))
	if callErr != nil {
		fb := cmp.Or(clientRes.FallbackReason, JevFallbackRequestError)
		detail := cmp.Or(clientRes.FallbackDetail, "EveryAPI placement request failed")
		return fallbackResult(fb, detail, 0, defaultTierClass(fb))
	}

	// 1. Resolve compute tier (explicit rules always win; otherwise Jev tier if confident, else rule tier).
	tierClass := resolveTierFromPlacement(ruleTier, ruleWhy, ambiguous, clientRes.Tier, elapsed)
	tierOrder := slices.Clone(in.Candidates)
	OrderFor(tierClass.Tier, tierOrder)

	// 2. Validate task locality constraint.
	var constraint TaskConstraint
	var constraintConf float64
	constraintAccepted := false
	constraintFallback, constraintDetail := "", ""
	if known {
		constraint, constraintConf, constraintAccepted = in.Known, in.KnownConfidence, true
	} else if clientRes.Constraint.Present {
		tc := TaskConstraint(strings.TrimSpace(clientRes.Constraint.Choice))
		switch {
		case tc == "" || tc.Validate() != nil:
			constraintFallback = JevFallbackInvalidConstraint
			constraintDetail = fmt.Sprintf("Jev returned unknown constraint %q", clientRes.Constraint.Choice)
		case clientRes.Constraint.Confidence < JevMinimumConfidence || clientRes.Constraint.Confidence > 1:
			constraintFallback = JevFallbackLowConfidence
			constraintDetail = fmt.Sprintf("constraint confidence %.2f below %.2f", clientRes.Constraint.Confidence, JevMinimumConfidence)
		default:
			constraint = tc
			constraintConf = clientRes.Constraint.Confidence
			constraintAccepted = true
		}
	}

	// 3. Filter eligible candidates by any accepted locality constraint (hard guardrail: constrained tasks never touch cloud).
	compatible := tierOrder
	if !known && constraintAccepted && constraint != TaskConstraintNone {
		compatible, excluded = filterCandidatesByConstraint(tierOrder, constraint, in.AskingServerID)
	}

	// 4. Apply Jev's host selection among compatible candidates.
	res := PlacementDecisionResult{
		Model:                cmp.Or(clientRes.Model, c.model),
		Ordered:              compatible,
		Excluded:             excluded,
		Constraint:           constraint,
		ConstraintConfidence: constraintConf,
		ConstraintAccepted:   constraintAccepted,
		Tier:                 tierClass.Tier,
		TierConfidence:       tierClass.Confidence,
		TierSource:           tierClass.Source,
		TierClass:            tierClass,
		Latency:              elapsed,
	}

	switch {
	case len(compatible) == 0:
		if constraintAccepted {
			res.Source = "jev"
		} else {
			res.Source = "rules"
			res.Fallback = cmp.Or(constraintFallback, JevFallbackInvalidResponse)
			res.FallbackDetail = cmp.Or(constraintDetail, "no eligible hosts to evaluate")
		}
	case len(in.Candidates) < 2:
		if constraintAccepted {
			res.Source = "jev"
			res.ChosenHost = compatible[0].Name
			res.HostConfidence = constraintConf
		} else {
			res.Source = "rules"
			res.Fallback = cmp.Or(constraintFallback, JevFallbackInvalidResponse)
			res.FallbackDetail = cmp.Or(constraintDetail, "response omitted constraint decision")
		}
	case len(compatible) == 1 && constraintAccepted:
		// The accepted locality constraint narrowed the fleet to a single valid host (e.g. pc-win11 for windows).
		res.Source = "jev"
		res.ChosenHost = compatible[0].Name
		res.HostConfidence = constraintConf
		if clientRes.Host.Present && clientRes.Host.Confidence >= JevMinimumConfidence && clientRes.Host.Confidence <= 1 {
			if idx, ok := keyToIndex[clientRes.Host.Choice]; ok && baseOrder[idx].ID == compatible[0].ID {
				res.HostConfidence = clientRes.Host.Confidence
			}
		}
	default:
		applyJevHostChoice(&res, compatible, baseOrder, keyToIndex, clientRes.Host, constraintFallback, constraintDetail)
	}

	c.recordPlacement(res)
	c.record(tierClass)
	return res
}

func resolveTierFromPlacement(ruleTier TaskTier, ruleWhy string, ambiguous bool, ans PlacementChoice, latency time.Duration) TierClassification {
	if !ambiguous {
		return TierClassification{
			Tier:       ruleTier,
			RuleTier:   ruleTier,
			Source:     "rules",
			Ambiguous:  false,
			RuleReason: ruleWhy,
		}
	}
	if !ans.Present {
		return TierClassification{
			Tier:       ruleTier,
			RuleTier:   ruleTier,
			Source:     "rules",
			Latency:    latency,
			Ambiguous:  true,
			RuleReason: ruleWhy,
			Fallback:   JevFallbackInvalidResponse,
		}
	}
	d := JevDecision{Tier: TaskTier(ans.Choice), Confidence: ans.Confidence, Latency: latency}
	if AcceptJevDecision(d) {
		return TierClassification{
			Tier:       d.Tier,
			RuleTier:   ruleTier,
			Source:     "jev",
			Confidence: d.Confidence,
			Latency:    latency,
			Ambiguous:  true,
			RuleReason: ruleWhy,
		}
	}
	conf := 0.0
	if d.Confidence >= 0 && d.Confidence <= 1 {
		conf = d.Confidence
	}
	return TierClassification{
		Tier:       ruleTier,
		RuleTier:   ruleTier,
		Source:     "rules",
		Confidence: conf,
		Latency:    latency,
		Ambiguous:  true,
		RuleReason: ruleWhy,
		Fallback:   classifyRejection(d),
	}
}

func filterCandidatesByConstraint(candidates []Candidate, constraint TaskConstraint, askingServerID string) (kept []Candidate, excluded map[string]string) {
	kept = make([]Candidate, 0, len(candidates))
	for _, cand := range candidates {
		ok, why := HostMatchesConstraint(cand.Host, cand.Load, constraint, askingServerID)
		if !ok {
			if excluded == nil {
				excluded = map[string]string{}
			}
			excluded[cand.ID] = fmt.Sprintf("excluded by Jev constraint %s: %s", constraint, why)
			continue
		}
		kept = append(kept, cand)
	}
	// If any surviving non-cloud host explicitly advertises the matching capability label, prefer those.
	if labelKeys := preferredLabelKeysForConstraint(constraint); len(labelKeys) > 0 && len(kept) > 1 {
		var labeled []Candidate
		for _, cand := range kept {
			for _, k := range labelKeys {
				if hasTrueLabel(cand.Load.Caps.Labels, k) {
					labeled = append(labeled, cand)
					break
				}
			}
		}
		if len(labeled) > 0 && len(labeled) < len(kept) {
			inLabeled := map[string]bool{}
			for _, cand := range labeled {
				inLabeled[cand.ID] = true
			}
			for _, cand := range kept {
				if !inLabeled[cand.ID] {
					if excluded == nil {
						excluded = map[string]string{}
					}
					excluded[cand.ID] = fmt.Sprintf("excluded by Jev constraint %s: lacks explicit capability label", constraint)
				}
			}
			kept = labeled
		}
	}
	return kept, excluded
}

func preferredLabelKeysForConstraint(c TaskConstraint) []string {
	switch c {
	case TaskConstraintBWCredentials:
		return []string{"bw", "credentials"}
	case TaskConstraintGiteaIntranet:
		return []string{"gitea", "intranet"}
	default:
		return nil
	}
}

func applyJevHostChoice(res *PlacementDecisionResult, compatible, baseOrder []Candidate, keyToIndex map[string]int, hostAns PlacementChoice, constraintFB, constraintDetail string) {
	if !hostAns.Present {
		res.Source = "rules"
		res.Fallback = cmp.Or(constraintFB, JevFallbackInvalidResponse)
		res.FallbackDetail = cmp.Or(constraintDetail, "response omitted host decision")
		return
	}
	// Map compatible candidate IDs to their Jev choice key.
	idToKey := make(map[string]string, len(baseOrder))
	for key, idx := range keyToIndex {
		idToKey[baseOrder[idx].ID] = key
	}
	compatByID := make(map[string]int, len(compatible))
	for i, c := range compatible {
		compatByID[c.ID] = i
	}

	chosenCompatIdx := -1
	chosenConf := hostAns.Confidence
	if idx, ok := keyToIndex[hostAns.Choice]; ok {
		if ci, ok := compatByID[baseOrder[idx].ID]; ok {
			chosenCompatIdx = ci
		}
	} else {
		res.Source = "rules"
		res.Fallback = JevFallbackInvalidHost
		res.FallbackDetail = fmt.Sprintf("Jev returned unknown host %q", hostAns.Choice)
		return
	}

	accepted := chosenCompatIdx >= 0 && chosenConf >= JevMinimumConfidence && chosenConf <= 1
	// If an accepted constraint eliminated hosts that took probability mass, check
	// Jev's renormalized probability over the remaining compatible hosts.
	if !accepted && res.ConstraintAccepted && res.Constraint != TaskConstraintNone && len(hostAns.Probabilities) > 0 {
		var total, best float64
		bestIdx := -1
		for i, c := range compatible {
			p := hostAns.Probabilities[idToKey[c.ID]]
			total += p
			if p > best {
				best, bestIdx = p, i
			}
		}
		if total > 0 && bestIdx >= 0 && best/total >= JevMinimumConfidence {
			chosenCompatIdx = bestIdx
			chosenConf = best / total
			accepted = true
		}
	}

	if !accepted {
		res.Source = "rules"
		if chosenCompatIdx < 0 {
			res.Fallback = JevFallbackInvalidHost
			res.FallbackDetail = fmt.Sprintf("Jev host %q was excluded by constraint %s", hostAns.Choice, res.Constraint)
		} else {
			res.Fallback = JevFallbackLowConfidence
			res.FallbackDetail = fmt.Sprintf("host confidence %.2f below %.2f", chosenConf, JevMinimumConfidence)
			if chosenConf >= 0 && chosenConf <= 1 {
				res.HostConfidence = chosenConf
			}
		}
		return
	}

	// Reorder compatible hosts: keep non-overflow hosts ahead of overflow_only
	// cloud nodes when operator enabled overflow_only, then Jev's chosen host
	// first, then remaining hosts by Jev probability descending.
	ordered := slices.Clone(compatible)
	chosenID := compatible[chosenCompatIdx].ID
	slices.SortStableFunc(ordered, func(a, b Candidate) int {
		if a.Overflow != b.Overflow {
			return overflowLast(a.Overflow)
		}
		if (a.ID == chosenID) != (b.ID == chosenID) {
			if a.ID == chosenID {
				return -1
			}
			return 1
		}
		pa, pb := hostAns.Probabilities[idToKey[a.ID]], hostAns.Probabilities[idToKey[b.ID]]
		if pa != pb {
			return cmp.Compare(pb, pa)
		}
		return 0
	})
	res.Ordered = ordered
	res.Source = "jev"
	res.ChosenHost = ordered[0].Name
	res.HostConfidence = chosenConf
}

func buildPlacementHostInputs(candidates []Candidate, controlServerID, askingServerID string) ([]PlacementHostInput, map[string]int) {
	nameCount := make(map[string]int, len(candidates))
	for _, c := range candidates {
		nameCount[c.Name]++
	}
	inputs := make([]PlacementHostInput, len(candidates))
	keyToIndex := make(map[string]int, len(candidates))
	for i, c := range candidates {
		key := strings.TrimSpace(c.Name)
		if key == "" || nameCount[c.Name] > 1 {
			suffix := cmp.Or(c.ID, "self")
			if key == "" {
				key = suffix
			} else {
				key = key + "-" + suffix
			}
		}
		if _, dup := keyToIndex[key]; dup {
			key = fmt.Sprintf("%s-%d", key, i)
		}
		keyToIndex[key] = i

		var customLabels map[string]string
		if len(c.Load.Caps.Labels) > 0 {
			customLabels = maps.Clone(c.Load.Caps.Labels)
		}
		inputs[i] = PlacementHostInput{
			Key:              key,
			Name:             c.Name,
			OS:               c.Load.Caps.Labels[protocol.HostLabelOS],
			Arch:             c.Load.Caps.Labels[protocol.HostLabelArch],
			Cloud:            c.Cloud,
			Overflow:         c.Overflow,
			Control:          c.ID == "" || (controlServerID != "" && c.ServerID == controlServerID),
			AskingHost:       (askingServerID == "" && c.ID == "") || (askingServerID != "" && c.ServerID == askingServerID),
			Cores:            c.Load.Cores,
			CPUPercent:       c.Load.CPUPercent,
			MaxCPUPercent:    c.Load.Caps.MaxCPUPercent,
			MemoryPercent:    c.Load.MemoryPercent,
			MaxMemoryPercent: c.Load.Caps.MaxMemoryPercent,
			FreeSlots:        slots(&c.Load),
			RunningSessions:  c.Load.Running,
			ReservedSessions: c.Load.Reserved,
			Queued:           c.Load.Queued,
			MaxSessions:      c.Load.Caps.MaxSessions,
			LoadPercent:      int(math.Round(100 * c.Load.Score)),
			Labels:           customLabels,
		}
	}
	return inputs, keyToIndex
}

func placementFlightKey(model string, in PlacementInput) string {
	var b strings.Builder
	b.WriteString(model)
	b.WriteByte(0)
	b.WriteString(in.Task)
	b.WriteByte(0)
	b.WriteString(string(in.ExplicitTier))
	b.WriteByte(0)
	b.WriteString(in.Provider)
	for _, h := range in.Hosts {
		b.WriteByte('|')
		b.WriteString(h.Key)
		fmt.Fprintf(&b, ":%t:%t:%d:%d:%d", h.Cloud, h.Overflow, h.FreeSlots, h.LoadPercent, h.RunningSessions+h.ReservedSessions)
		if h.CPUPercent != nil {
			fmt.Fprintf(&b, ":c%.0f", math.Round(*h.CPUPercent))
		}
		if h.MemoryPercent != nil {
			fmt.Fprintf(&b, ":m%.0f", math.Round(*h.MemoryPercent))
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (c *TierClassifier) recordPlacement(res PlacementDecisionResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.placementStats.Total++
	if res.ConstraintAccepted && res.Constraint != "" {
		c.placementByConstraint[string(res.Constraint)]++
	}
	if res.Source == "jev" {
		c.placementStats.JevAccepted++
	} else {
		c.placementStats.RulesFallbacks++
		fb := cmp.Or(res.Fallback, JevFallbackRequestError)
		c.placementFallbacks[fb]++
	}
}

// PlacementStats returns a snapshot of TypeSafe Jev placement decisions and
// rule fallbacks since daemon startup.
func (c *TierClassifier) PlacementStats() protocol.PlacementJevStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.placementStats
	if len(c.placementFallbacks) > 0 {
		out.FallbacksByReason = maps.Clone(c.placementFallbacks)
	}
	if len(c.placementByConstraint) > 0 {
		out.ByConstraint = maps.Clone(c.placementByConstraint)
	}
	return out
}
