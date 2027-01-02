//go:build !js

package server

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nonSubscriptionProfile reports whether a session's provider runs through EveryAPI, Magpie, or an explicit API key/base URL rather than the personal CLI subscription account.
func nonSubscriptionProfile(providerID string, conf protocol.ProviderUserConf) bool {
	if strings.HasPrefix(providerID, "everyapi-") || strings.HasPrefix(providerID, "magpie-") {
		return true
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "XAI_API_KEY"} {
		if strings.TrimSpace(conf.Env[k]) != "" {
			return true
		}
	}
	return false
}

// wireLiveUsage points the usage sources that start local CLIs (Muse, Antigravity, Grok) at the configured executables, and merges account usage that running sessions observe into the usage cache and pushes the updated snapshot to every client, so the Usage view and sidebar summary refresh without polling the vendor endpoints. The session manager reads the cached windows back to find when a usage limit resets, and the auto-compact setting to decide when a session compacts its context.
func (d *Daemon) wireLiveUsage() {
	providerByCommand := map[string]string{"muse": "muse", "agy": "antigravity", "grok": "grok"}
	d.usage.SetBinaryLookup(func(name string) string {
		return d.cfgMgr.Config().Providers[providerByCommand[name]].BinaryPath
	})
	d.usage.SetAccounts(func() []usage.Account {
		var out []usage.Account
		for id, conf := range d.cfgMgr.Config().Providers {
			if dir := providers.AccountDir(conf); dir != "" && !conf.Disabled {
				out = append(out, usage.Account{Provider: id, Agent: conf.Extends, Label: cmp.Or(conf.Label, id), Dir: dir})
			}
		}
		slices.SortFunc(out, func(a, b usage.Account) int { return cmp.Compare(a.Provider, b.Provider) })
		return out
	})
	d.usage.SetCodexUsage(func(ctx context.Context, provider string) (usage.Observation, error) {
		return d.providers().CodexUsage(ctx, provider)
	})
	d.sessions.SetUsageObserver(func(sessionID string, obs usage.Observation) {
		// An agent reports the usage of the account it is signed in to; sessions on EveryAPI/Magpie or API-key profiles must not contaminate personal subscription usage.
		if s, ok := d.sessions.Get(sessionID); ok {
			conf := d.cfgMgr.Config().Providers[s.Provider]
			if nonSubscriptionProfile(s.Provider, conf) {
				return
			}
			if providers.AccountDir(conf) != "" {
				obs.Provider = s.Provider
			}
		}
		if snap, ok := d.usage.Observe(obs); ok {
			d.sessions.NotifyAccountQuota(obs.Provider, snap.Metrics)
			d.broadcastSessionEvent(protocol.MsgUsageUpdateEvent, snap)
		}
	})
	d.sessions.SetUsageWindows(func(provider string) []protocol.UsageMetric {
		if w := d.usage.Windows(provider); len(w) > 0 {
			return w
		}
		conf := d.cfgMgr.Config().Providers[provider]
		if providers.AccountDir(conf) == "" && conf.Extends != "" && !nonSubscriptionProfile(provider, conf) {
			return d.usage.Windows(conf.Extends)
		}
		return nil
	})
	d.sessions.SetUsageLimitAutoResume(func() bool { return d.cfgMgr.Config().UsageLimitAutoResume })
	d.sessions.SetAutoCompactDefault(func() protocol.AutoCompactConfig { return d.cfgMgr.Config().AutoCompact })
}
