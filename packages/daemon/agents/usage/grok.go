//go:build !js

package usage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errGrokNoQuota = errors.New("Grok reports no quota for this account")

// grokAccount returns a name of the account that the folder dir is signed in to, "" for none. Grok keeps one entry for each service it signed in to.
func grokAccount(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		return ""
	}
	var entries map[string]struct {
		Key    string `json:"key"`
		UserID string `json:"user_id"`
	}
	if json.Unmarshal(b, &entries) != nil {
		return ""
	}
	// In a fixed order, or a folder with several entries would seem to change its account between two readings.
	for _, service := range slices.Sorted(maps.Keys(entries)) {
		if e := entries[service]; e.Key != "" {
			// The key is renewed every few hours; the user stays.
			return cmp.Or(e.UserID, e.Key)
		}
	}
	return ""
}

// probeGrok asks Grok itself, which renews the sign-in when it has expired. A program is started for it, so between two times the last answer stays.
func (s *Service) probeGrok(ctx context.Context, a Account, agg localAgg, force bool) reading {
	snap := baseSnap(a.Provider, a.Label, agg)
	dir := cmp.Or(a.Dir, strings.TrimSpace(os.Getenv("GROK_HOME")))
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".grok")
	}
	account := grokAccount(dir)
	if account == "" {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoCredentials, "No Grok credentials found")
	}
	snap.account = accountOf(account)
	bin, err := exec.LookPath(s.binary("grok"))
	if err != nil {
		return fallbackLocal(snap, agg, protocol.UsageErrorNotInstalled, "Grok is not installed")
	}
	if !force && !s.agentDue(a.Provider) {
		return s.lastOf(snap, agg)
	}
	window, err := askGrok(ctx, bin, dir)
	s.agentAsked(a.Provider)
	if errors.Is(err, errGrokNoQuota) {
		return fallbackLocal(snap, agg, protocol.UsageErrorNoQuota, err.Error())
	}
	if err != nil {
		snap.Status, snap.Error = "error", err.Error()
		return snap
	}
	snap.Status = "ok"
	snap.Metrics = []protocol.UsageMetric{window}
	snap.UsedPercent, snap.ResetAt = window.UsedPercent, window.ResetAt
	return snap
}

// askGrok starts `grok agent stdio` for the account in dir and reads what its own /usage shows. No session is opened and nothing goes to a model.
func askGrok(ctx context.Context, bin, dir string) (protocol.UsageMetric, error) {
	cmd := exec.CommandContext(ctx, bin, "agent", "stdio")
	// An API key in the environment would be used instead of the account.
	env := slices.DeleteFunc(slices.Clone(childenv.Environ()), func(kv string) bool { return strings.HasPrefix(kv, "XAI_API_KEY=") })
	env = setEnvVar(env, "GROK_HOME", dir)
	cmd.Env = setEnvVar(env, "GROK_DISABLE_AUTOUPDATER", "1")
	cmd.Dir = os.TempDir()
	procgroup.KillOnCancel(cmd)
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return protocol.UsageMetric{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return protocol.UsageMetric{}, err
	}
	if err := cmd.Start(); err != nil {
		return protocol.UsageMetric{}, err
	}
	conn := stdiorpc.New(in, out, stdiorpc.Options{Name: "grok"})
	defer func() {
		_ = conn.Close()
		_ = cmd.Cancel()
		_ = cmd.Wait()
	}()
	if _, err := conn.Call(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}); err != nil {
		return protocol.UsageMetric{}, err
	}
	raw, err := conn.Call(ctx, "_x.ai/billing", map[string]any{})
	if err != nil {
		return protocol.UsageMetric{}, err
	}
	return parseGrokBilling(raw)
}

// parseGrokBilling reads the one window of a Grok plan: a week, or a month for plans that are counted by it.
func parseGrokBilling(raw []byte) (protocol.UsageMetric, error) {
	var answer struct {
		Config struct {
			UsedPercent *float64 `json:"creditUsagePercent"`
			Period      struct {
				Type string `json:"type"`
				End  string `json:"end"`
			} `json:"currentPeriod"`
		} `json:"config"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return protocol.UsageMetric{}, err
	}
	if answer.Config.UsedPercent == nil {
		return protocol.UsageMetric{}, errGrokNoQuota
	}
	m := protocol.UsageMetric{ID: "period", Label: "Current period", UsedPercent: clampPct(*answer.Config.UsedPercent), Summary: true}
	switch answer.Config.Period.Type {
	case "USAGE_PERIOD_TYPE_WEEKLY":
		m.ID, m.Label, m.ShortLabel, m.DurationSeconds = "weekly", "Weekly", "wk", 7*86400
	case "USAGE_PERIOD_TYPE_MONTHLY":
		m.ID, m.Label, m.ShortLabel = "monthly", "Monthly", "mo"
	}
	if end, err := time.Parse(time.RFC3339, answer.Config.Period.End); err == nil && end.Unix() > 0 {
		m.ResetAt = end.UTC().Format(time.RFC3339)
	}
	return m, nil
}
