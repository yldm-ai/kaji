package placement

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/singleflight"
)

const (
	defaultTierCacheSize = 1024
	defaultTierCacheTTL  = 30 * time.Minute
	maxJevTaskBytes      = 2000
)

// TierDecider asks Jev for an advisory task tier. JevClient implements it.
type TierDecider interface {
	Decide(ctx context.Context, task string, fallback TaskTier) (JevResult, error)
}

// PlacementDecider asks TypeSafe Jev to evaluate task constraints, host choice
// (with real-time CPU/memory/free slots), and compute tier. JevClient implements it.
type PlacementDecider interface {
	DecidePlacement(ctx context.Context, in PlacementInput) (PlacementClientResult, error)
}

// TierClassifierOptions configures a TierClassifier. Zero values use safe production defaults.
type TierClassifierOptions struct {
	// Client is the EveryAPI Jev client used when Decider is nil.
	Client JevClient
	// Decider overrides Client for tier-only tests.
	Decider TierDecider
	// PlacementDecider overrides Client for full placement tests.
	PlacementDecider PlacementDecider
	// Model names the classifier model for cache partitioning (defaults to jev-latest).
	Model string
	// Timeout bounds each Jev lookup and is clamped to JevDecisionTimeout (2s).
	Timeout time.Duration
	// CacheSize is the max number of accepted Jev decisions kept in memory (0 uses default; negative disables caching).
	CacheSize int
	// CacheTTL is how long an accepted Jev decision stays cached (0 uses default).
	CacheTTL time.Duration
}

// TierClassification is the complete, secret-free result of classifying a task's tier.
type TierClassification struct {
	Tier       TaskTier
	RuleTier   TaskTier
	Source     string // "jev" or "rules"
	Confidence float64
	Latency    time.Duration
	Cached     bool
	Ambiguous  bool
	RuleReason string
	Fallback   string
}

// PlainReason formats a plain-language, secret-free placement tier clause.
// It always includes source ("jev" or "rules"), tier, latency, and confidence when available,
// and never includes prompt text or credentials.
func (c TierClassification) PlainReason() string {
	ms := c.Latency.Milliseconds()
	if c.Source == "jev" {
		relation := fmt.Sprintf("confirmed rules %s", c.RuleTier)
		if c.Tier != c.RuleTier {
			relation = fmt.Sprintf("changed from rules %s", c.RuleTier)
		}
		cached := ""
		if c.Cached {
			cached = ", cached"
		}
		return fmt.Sprintf("tier %s (source jev%s, confidence %.2f, latency %dms, %s)", c.Tier, cached, c.Confidence, ms, relation)
	}
	if c.Fallback != "" {
		if c.Confidence > 0 {
			return fmt.Sprintf("tier %s (source rules, fallback %s, confidence %.2f, latency %dms)", c.Tier, c.Fallback, c.Confidence, ms)
		}
		return fmt.Sprintf("tier %s (source rules, fallback %s, latency %dms)", c.Tier, c.Fallback, ms)
	}
	if c.Tier == TaskTierLight || c.Tier == TaskTierHeavy {
		if c.RuleReason != "" {
			return fmt.Sprintf("this is %s work, as %s (source rules, tier %s, latency %dms)", c.Tier, c.RuleReason, c.Tier, ms)
		}
		return fmt.Sprintf("this is %s work (source rules, tier %s, latency %dms)", c.Tier, c.Tier, ms)
	}
	if c.RuleReason != "" && c.RuleReason != "nothing says otherwise" {
		return fmt.Sprintf("tier %s (source rules, %s, latency %dms)", c.Tier, c.RuleReason, ms)
	}
	return fmt.Sprintf("tier %s (source rules, latency %dms)", c.Tier, ms)
}

// Telemetry converts c into the wire-safe telemetry payload.
func (c TierClassification) Telemetry() *protocol.PlacementTierTelemetry {
	return &protocol.PlacementTierTelemetry{
		Tier:       c.Tier,
		RuleTier:   c.RuleTier,
		Source:     c.Source,
		Confidence: c.Confidence,
		LatencyMs:  c.Latency.Milliseconds(),
		Cached:     c.Cached,
		Ambiguous:  c.Ambiguous,
		Fallback:   c.Fallback,
		Reason:     c.PlainReason(),
	}
}

// TierClassifier combines deterministic rules first with bounded, cached Jev
// classification for ambiguous prompts, falling back to rules on any failure.
// Jev only advises on task tier and never decides host, budget, cap, provider,
// or spending.
type TierClassifier struct {
	decider          TierDecider
	placementDecider PlacementDecider
	model            string
	timeout          time.Duration
	cache            *expirable.LRU[[32]byte, JevDecision]
	flight           singleflight.Group
	placementFlight  singleflight.Group

	mu                     sync.Mutex
	stats                  protocol.PlacementTierStats
	fallbacksByReason      map[string]int64
	placementStats         protocol.PlacementJevStats
	placementFallbacks     map[string]int64
	placementByConstraint  map[string]int64
}

// NewTierClassifier creates a production TierClassifier with bounded TTL caching.
func NewTierClassifier(opts TierClassifierOptions) *TierClassifier {
	client := opts.Client
	if client.HTTP == nil && opts.Decider == nil && opts.PlacementDecider == nil {
		client.HTTP = &http.Client{}
	}
	model := strings.TrimSpace(cmp.Or(opts.Model, client.Model, jevDefaultModel))
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = client.effectiveTimeout()
	}
	if timeout > JevDecisionTimeout {
		timeout = JevDecisionTimeout
	}
	client.Model = model
	client.Timeout = timeout

	decider := opts.Decider
	if decider == nil {
		decider = client
	}
	placementDecider := opts.PlacementDecider
	if placementDecider == nil {
		if pd, ok := decider.(PlacementDecider); ok {
			placementDecider = pd
		} else if opts.Decider == nil {
			placementDecider = client
		}
	}

	var cache *expirable.LRU[[32]byte, JevDecision]
	if opts.CacheSize >= 0 {
		size := opts.CacheSize
		if size == 0 {
			size = defaultTierCacheSize
		}
		ttl := opts.CacheTTL
		if ttl <= 0 {
			ttl = defaultTierCacheTTL
		}
		cache = expirable.NewLRU[[32]byte, JevDecision](size, nil, ttl)
	}

	return &TierClassifier{
		decider:               decider,
		placementDecider:      placementDecider,
		model:                 model,
		timeout:               timeout,
		cache:                 cache,
		fallbacksByReason:     map[string]int64{},
		placementFallbacks:    map[string]int64{},
		placementByConstraint: map[string]int64{},
	}
}

// Classify runs deterministic rules first. Only when rules are ambiguous does
// it consult the cache and Jev within a hard timeout, always falling back to
// the rule tier on any error, timeout, or low-confidence result.
func (c *TierClassifier) Classify(ctx context.Context, said, project TaskTier, prompt string) TierClassification {
	ruleTier, ruleWhy, ambiguous := ruleTierDetail(said, project, prompt)
	if !ambiguous {
		res := TierClassification{
			Tier:       ruleTier,
			RuleTier:   ruleTier,
			Source:     "rules",
			Ambiguous:  false,
			RuleReason: ruleWhy,
		}
		c.record(res)
		return res
	}

	start := time.Now()
	normalized := normalizeJevTask(prompt)
	key := sha256.Sum256([]byte(c.model + "\x00" + normalized))

	if c.cache != nil {
		if cached, ok := c.cache.Get(key); ok && AcceptJevDecision(cached) {
			res := TierClassification{
				Tier:       cached.Tier,
				RuleTier:   ruleTier,
				Source:     "jev",
				Confidence: cached.Confidence,
				Latency:    time.Since(start),
				Cached:     true,
				Ambiguous:  true,
				RuleReason: ruleWhy,
			}
			c.record(res)
			return res
		}
	}

	res := c.decideUncached(ctx, key, normalized, ruleTier, ruleWhy, start)
	c.record(res)
	return res
}

func (c *TierClassifier) decideUncached(ctx context.Context, key [32]byte, normalized string, ruleTier TaskTier, ruleWhy string, start time.Time) TierClassification {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		fb := JevFallbackCanceled
		if errors.Is(err, context.DeadlineExceeded) {
			fb = JevFallbackTimeout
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

	waitCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	flightKey := hex.EncodeToString(key[:])
	ch := c.flight.DoChan(flightKey, func() (any, error) {
		callCtx, callCancel := context.WithTimeout(context.Background(), c.timeout)
		defer callCancel()
		jevRes, err := c.decider.Decide(callCtx, normalized, ruleTier)
		if err == nil && jevRes.Source == "jev" && AcceptJevDecision(jevRes.Decision) && c.cache != nil {
			c.cache.Add(key, jevRes.Decision)
		}
		return jevRes, err
	})

	select {
	case <-waitCtx.Done():
		fb := JevFallbackTimeout
		if errors.Is(ctx.Err(), context.Canceled) {
			fb = JevFallbackCanceled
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
	case out := <-ch:
		jevRes, _ := out.Val.(JevResult)
		elapsed := time.Since(start)
		if out.Err == nil && jevRes.Source == "jev" && AcceptJevDecision(jevRes.Decision) {
			lat := jevRes.Decision.Latency
			if lat <= 0 {
				lat = elapsed
			}
			return TierClassification{
				Tier:       jevRes.Decision.Tier,
				RuleTier:   ruleTier,
				Source:     "jev",
				Confidence: jevRes.Decision.Confidence,
				Latency:    lat,
				Cached:     false,
				Ambiguous:  true,
				RuleReason: ruleWhy,
			}
		}
		fb := cmp.Or(jevRes.FallbackReason, JevFallbackRequestError)
		if out.Err == nil && jevRes.Source == "jev" {
			fb = classifyRejection(jevRes.Decision)
		}
		lat := max(jevRes.Decision.Latency, elapsed)
		conf := 0.0
		if jevRes.Decision.Confidence >= 0 && jevRes.Decision.Confidence <= 1 {
			conf = jevRes.Decision.Confidence
		}
		return TierClassification{
			Tier:       ruleTier,
			RuleTier:   ruleTier,
			Source:     "rules",
			Confidence: conf,
			Latency:    lat,
			Ambiguous:  true,
			RuleReason: ruleWhy,
			Fallback:   fb,
		}
	}
}

func (c *TierClassifier) record(res TierClassification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.Total++
	switch {
	case !res.Ambiguous:
		c.stats.RulesDirect++
	case res.Source == "jev":
		c.stats.JevAccepted++
		if res.Cached {
			c.stats.JevCacheHits++
		}
		if res.Tier != res.RuleTier {
			c.stats.JevChangedTier++
		} else {
			c.stats.JevConfirmedTier++
		}
	default:
		c.stats.JevFallbacks++
		fb := cmp.Or(res.Fallback, JevFallbackRequestError)
		c.fallbacksByReason[fb]++
	}
}

// RecordObserved counts a tier classification produced by a peer daemon and
// forwarded to the control computer so cluster-level telemetry reflects it.
func (c *TierClassifier) RecordObserved(t *protocol.PlacementTierTelemetry) {
	if t == nil {
		return
	}
	c.record(TierClassification{
		Tier:      t.Tier,
		RuleTier:  cmp.Or(t.RuleTier, TaskTierStandard),
		Source:    t.Source,
		Cached:    t.Cached,
		Ambiguous: t.Ambiguous,
		Fallback:  t.Fallback,
	})
}

// Stats returns a snapshot of tier classification counts since startup.
func (c *TierClassifier) Stats() protocol.PlacementTierStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.stats
	if len(c.fallbacksByReason) > 0 {
		out.FallbacksByReason = maps.Clone(c.fallbacksByReason)
	}
	return out
}

// normalizeJevTask trims and collapses whitespace and bounds the payload size
// on a valid UTF-8 boundary so cache keys are stable and huge prompts stay fast.
func normalizeJevTask(prompt string) string {
	s := strings.Join(strings.Fields(prompt), " ")
	if len(s) <= maxJevTaskBytes {
		return s
	}
	cut := maxJevTaskBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
