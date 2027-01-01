//go:build !js

package usage

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// agentEvery is how often an agent is started for its quota without the user asking for it.
	agentEvery = 15 * time.Minute
	// agentInUse is how recently Antigravity must have been used to be asked for its quota by itself for the first time.
	agentInUse = 24 * time.Hour
)

// claudeWindows are the limits in Claude Code's usage answer and in the note it keeps of the last one, under the name each has there. A limit of one model counts beside the ones for all models.
var claudeWindows = []struct {
	name   string
	metric protocol.UsageMetric
}{
	{"five_hour", protocol.UsageMetric{ID: "five_hour", Label: "5-hour window", ShortLabel: "5h", DurationSeconds: 5 * 3600, Summary: true}},
	{"seven_day", protocol.UsageMetric{ID: "weekly", Label: "7-day window", ShortLabel: "wk", DurationSeconds: 7 * 86400, Summary: true}},
	{"seven_day_opus", protocol.UsageMetric{ID: "weekly_opus", Label: "7-day window · Opus", ShortLabel: "Opus wk", DurationSeconds: 7 * 86400, Model: "opus", Scope: "Opus"}},
	{"seven_day_sonnet", protocol.UsageMetric{ID: "weekly_sonnet", Label: "7-day window · Sonnet", ShortLabel: "Sonnet wk", DurationSeconds: 7 * 86400, Model: "sonnet", Scope: "Sonnet"}},
}

type claudeWindowUsage struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

// UnmarshalJSON leaves a window empty that is not in the form Kaji knows, so that the others are still read.
func (w *claudeWindowUsage) UnmarshalJSON(b []byte) error {
	type plain claudeWindowUsage
	var v plain
	if jsonv2.Unmarshal(b, &v) != nil {
		v = plain{}
	}
	*w = claudeWindowUsage(v)
	return nil
}

type claudeUsagePayload struct {
	FiveHour       *claudeWindowUsage `json:"five_hour"`
	SevenDay       *claudeWindowUsage `json:"seven_day"`
	SevenDayOpus   *claudeWindowUsage `json:"seven_day_opus"`
	SevenDaySonnet *claudeWindowUsage `json:"seven_day_sonnet"`
}

// claudeMetrics reads the known limits of payload. A plan without a limit has null in its place.
func claudeMetrics(p claudeUsagePayload) []protocol.UsageMetric {
	vals := [4]*claudeWindowUsage{p.FiveHour, p.SevenDay, p.SevenDayOpus, p.SevenDaySonnet}
	var out []protocol.UsageMetric
	for i, w := range claudeWindows {
		v := vals[i]
		if v == nil || v.Utilization == nil {
			continue
		}
		m := w.metric
		m.UsedPercent, m.ResetAt = *v.Utilization, v.ResetsAt
		out = append(out, m)
	}
	return out
}

type claudeNoteCacheEntry struct {
	size        int64
	modNano     int64
	valid       bool
	fetchedAtMs int64
	metrics     []protocol.UsageMetric
}

var (
	claudeNoteCacheMu sync.RWMutex
	claudeNoteCache   = make(map[string]claudeNoteCacheEntry, 8)
)

func readClaudeNoteCached(path string) (int64, []protocol.UsageMetric, bool) {
	size, modNano, isDir, ok := statFileMeta(path)
	if !ok || isDir {
		return 0, nil, false
	}
	claudeNoteCacheMu.RLock()
	cached, hit := claudeNoteCache[path]
	claudeNoteCacheMu.RUnlock()
	if hit && cached.size == size && cached.modNano == modNano {
		if !cached.valid {
			return 0, nil, false
		}
		return cached.fetchedAtMs, slices.Clone(cached.metrics), true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, nil, false
	}
	entry := claudeNoteCacheEntry{size: size, modNano: modNano}
	if gjson.ValidBytes(b) {
		res := gjson.GetManyBytes(b, "oauthAccount", "cachedUsageUtilization.fetchedAtMs", "cachedUsageUtilization.utilization")
		if res[0].Type == gjson.JSON && res[1].Int() > 0 && res[2].Type == gjson.JSON {
			var payload claudeUsagePayload
			if jsonv2.Unmarshal([]byte(res[2].Raw), &payload) == nil {
				entry.valid = true
				entry.fetchedAtMs = res[1].Int()
				entry.metrics = claudeMetrics(payload)
			}
		}
	}
	claudeNoteCacheMu.Lock()
	if len(claudeNoteCache) >= 32 {
		clear(claudeNoteCache)
	}
	claudeNoteCache[path] = entry
	claudeNoteCacheMu.Unlock()
	if !entry.valid {
		return 0, nil, false
	}
	return entry.fetchedAtMs, slices.Clone(entry.metrics), true
}

// headline gives r the windows of metrics, and the five-hour one as its own percentage.
func (r *reading) headline(metrics []protocol.UsageMetric) {
	r.Metrics = metrics
	if len(metrics) > 0 && metrics[0].ID == "five_hour" {
		r.UsedPercent, r.ResetAt = metrics[0].UsedPercent, metrics[0].ResetAt
	}
}

// noteOfClaude completes r, a reading without the quota, with the last one Claude Code itself has seen for the account in dir and noted in its settings. Its time stays with it, and a note whose windows have all reset says nothing.
func (r reading) noteOfClaude(dir string, now time.Time) reading {
	dir = cmp.Or(dir, os.Getenv("CLAUDE_CONFIG_DIR"))
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	fetchedAtMs, metrics, ok := readClaudeNoteCached(filepath.Join(dir, ".claude.json"))
	if !ok {
		return r
	}
	if !current(metrics, now) {
		return r
	}
	r.headline(metrics)
	r.FetchedAt = time.UnixMilli(fetchedAtMs).UTC()
	if r.Status == "error" {
		return r
	}
	// The sign-in is out of Kaji's reach, such as in a keychain that asks first, but the agent uses it. An older note counts as a reading that is not newer, so it shows its time.
	r.Status, r.Error, r.ErrorCode = "ok", "", ""
	if r.Plan == protocol.UsagePlanLocalHistory {
		r.Plan = ""
	}
	if now.Sub(r.FetchedAt) > agentEvery {
		r.Status, r.ErrorCode, r.Error = "error", protocol.UsageErrorUnreachable, "Kaji cannot read the sign-in of Claude Code"
	}
	return r
}

// current reports whether one of the windows has not reset yet.
func current(metrics []protocol.UsageMetric, now time.Time) bool {
	for _, m := range metrics {
		if at, ok := parseRFC3339Fast(m.ResetAt); ok && at.After(now) {
			return true
		}
	}
	return false
}

// SetCodexUsage installs what asks Codex itself for the quota of the account a provider uses.
func (s *Service) SetCodexUsage(fn func(ctx context.Context, provider string) (Observation, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codexUsage = fn
}

// askCodex completes failed, a reading for which Kaji has no sign-in that works: Codex may keep it in the system's keychain, and renews one that has expired. Codex is started for it, so between two times the last answer stays.
func (s *Service) askCodex(ctx context.Context, failed reading, agg localAgg, force bool) reading {
	s.mu.RLock()
	ask := s.codexUsage
	s.mu.RUnlock()
	if ask == nil {
		return failed
	}
	if !force && !s.agentDue(failed.Provider) {
		return s.lastOf(failed, agg)
	}
	obs, err := ask(ctx, failed.Provider)
	s.agentAsked(failed.Provider)
	if err != nil || len(obs.Windows) == 0 {
		return failed
	}
	r := baseSnap(failed.Provider, failed.Label, agg)
	r.account, r.Status, r.Plan = failed.account, "ok", obs.Plan
	if r.Plan == "" {
		r.Plan = "Codex"
	}
	r.UsedPercent, r.ResetAt = obs.Windows[0].UsedPercent, obs.Windows[0].ResetAt
	r.Metrics = obs.Windows
	for _, b := range obs.Balances {
		if b.Used > 0 {
			r.Metrics = append(r.Metrics, b)
		}
	}
	return r
}

// lastOf is the cached quota of the provider with the totals of now, or r where there is none or all of it has reset.
func (s *Service) lastOf(r reading, agg localAgg) reading {
	prev, ok := s.cachedSnapshot(r.Provider)
	if !ok || !hasQuota(prev) || !current(prev.Metrics, time.Now()) && slices.ContainsFunc(prev.Metrics, func(m protocol.UsageMetric) bool { return m.ResetAt != "" }) {
		return r
	}
	prev.InputTokens, prev.OutputToken, prev.CostUSD, prev.CostUnknown, prev.Sessions = agg.inTok, agg.outTok, agg.cost, agg.costUnknown, agg.sessions
	return reading{UsageSnapshot: prev, account: r.account}
}

// agentDue reports whether the agent of a provider was not asked for its quota for agentEvery.
func (s *Service) agentDue(provider string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return time.Since(s.askedAt[provider]) >= agentEvery
}

func (s *Service) agentAsked(provider string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.askedAt[provider] = time.Now()
}

// antigravityUsed reports whether a conversation of Antigravity went on since it was last asked for its quota. Without one its quota has not changed, and an agent that was used is signed in, so asking opens no login.
func (s *Service) antigravityUsed(a Account) bool {
	s.mu.RLock()
	since := s.askedAt[a.Provider]
	s.mu.RUnlock()
	if since.IsZero() {
		since = time.Now().Add(-agentInUse)
	}
	baseDir := a.Dir
	if baseDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		baseDir = filepath.Join(home, ".gemini")
	}
	entries, _ := os.ReadDir(filepath.Join(baseDir, "antigravity-cli", "conversations"))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(since) {
			return true
		}
	}
	return false
}
