package protocol

import (
	"slices"
	"time"
)

// Provider account pool inspection RPCs.
const (
	MsgProviderPoolStatusReq  = "provider.pool.status.request"
	MsgProviderPoolStatusResp = "provider.pool.status.response"
)

// AccountPoolKinds lists the local subscription provider families managed by the multi-account pool.
var AccountPoolKinds = []string{"claude", "codex", "antigravity", "grok"}

// IsAccountPoolKind reports whether kind is one of the local subscription provider families managed by the account pool.
func IsAccountPoolKind(kind string) bool {
	return slices.Contains(AccountPoolKinds, kind)
}

// ProviderPoolStatusRequest inspects the local multi-account subscription pool, optionally filtered to one provider kind.
type ProviderPoolStatusRequest struct {
	Kind    string `json:"kind,omitempty"`
	Refresh bool   `json:"refresh,omitempty"`
}

// ProviderPoolStatus reports the daemon's local multi-account pool state without exposing any credentials.
type ProviderPoolStatus struct {
	Enabled bool                 `json:"enabled"`
	Pools   []AccountPoolSummary `json:"pools"`
}

// AccountPoolSummary describes one subscription provider family's local account pool and EveryAPI overflow target.
type AccountPoolSummary struct {
	Kind           string               `json:"kind"`
	ActiveAccount  string               `json:"activeAccount,omitempty"`
	OverflowActive bool                 `json:"overflowActive,omitempty"`
	Accounts       []AccountPoolEntry   `json:"accounts"`
	Overflow       *AccountPoolOverflow `json:"overflow,omitempty"`
}

// AccountPoolEntry describes one local subscription account in a pool. Only metadata and quota status are reported; credentials stay strictly local.
type AccountPoolEntry struct {
	Provider      string     `json:"provider"`
	Label         string     `json:"label,omitempty"`
	AccountDir    string     `json:"accountDir,omitempty"`
	Ready         bool       `json:"ready"`
	SignedOut     bool       `json:"signedOut,omitempty"`
	Disabled      bool       `json:"disabled,omitempty"`
	Exhausted     bool       `json:"exhausted,omitempty"`
	HasQuota      bool       `json:"hasQuota,omitempty"`
	UsedPercent   float64    `json:"usedPercent,omitempty"`
	ResetAt       *time.Time `json:"resetAt,omitempty"`
	CooldownUntil *time.Time `json:"cooldownUntil,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	Selected      bool       `json:"selected,omitempty"`
}

// AccountPoolOverflow describes the EveryAPI fallback target used once every local subscription account in a pool is exhausted.
type AccountPoolOverflow struct {
	Provider string `json:"provider"`
	Ready    bool   `json:"ready"`
	Disabled bool   `json:"disabled,omitempty"`
}
