package protocol

import "time"

const (
	MsgUsageSnapshotReq  = "usage.snapshot.request"
	MsgUsageSnapshotResp = "usage.snapshot.response"
)

type UsageMetric struct {
	Label       string  `json:"label"`
	Used        float64 `json:"used,omitempty"`
	Limit       float64 `json:"limit,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	UsedPercent float64 `json:"usedPercent,omitempty"`
	ResetAt     string  `json:"resetAt,omitempty"`
	// ID is the stable window or balance identity ("five_hour", "weekly", "credits") used to merge live observations and to pin windows.
	ID string `json:"id,omitempty"`
	// ShortLabel names the window where space is tight ("5h", "wk").
	ShortLabel string `json:"shortLabel,omitempty"`
	// DurationSeconds is the full length of the quota window when known; the app forecasts pace from it.
	DurationSeconds int64 `json:"durationSeconds,omitempty"`
	// Model names the model family a window counts alone ("opus"), empty for a window that holds for every model.
	Model string `json:"model,omitempty"`
	// Scope is what the provider calls the model or feature that a window counts alone ("Opus"). Label has it too: a client that names the window in the user's language puts Scope before its own words.
	Scope string `json:"scope,omitempty"`
	// Summary marks windows shown in the sidebar usage summary until the user pins windows of their own.
	Summary bool `json:"summary,omitempty"`
	// CostUnknown says of a recorded cost that nobody knows what some of it cost, which Used leaves out.
	CostUnknown bool `json:"costUnknown,omitempty"`
}

type UsageSnapshot struct {
	Provider    string        `json:"provider"`
	Label       string        `json:"label"`
	Status      string        `json:"status"` // "ok" | "unavailable" | "error"; an error can still carry the windows read before it, as of FetchedAt
	Plan        string        `json:"plan,omitempty"`
	UsedPercent float64       `json:"usedPercent,omitempty"`
	CostUSD     float64       `json:"costUsd,omitempty"`
	InputTokens int64         `json:"inputTokens,omitempty"`
	OutputToken int64         `json:"outputTokens,omitempty"`
	Sessions    int           `json:"sessions,omitempty"`
	ResetAt     string        `json:"resetAt,omitempty"`
	Metrics     []UsageMetric `json:"metrics,omitempty"`
	Error       string        `json:"error,omitempty"`
	// ErrorCode names a known reason for Error, so a client can say it in the user's language.
	ErrorCode string `json:"errorCode,omitempty"`
	// CostUnknown says that nobody knows what some turns cost, which CostUSD leaves out.
	CostUnknown bool `json:"costUnknown,omitempty"`
	// AccountCost says that CostUSD is what the provider charged the whole account, which the other computers signed in to it report too.
	AccountCost bool      `json:"accountCost,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt"`
}

// Usage snapshot error codes.
const (
	UsageErrorNoCredentials = "no_credentials"
	UsageErrorNotInstalled  = "not_installed"
	UsageErrorNoQuota       = "no_quota"
	// UsageErrorExpired means the provider no longer accepts the sign-in.
	UsageErrorExpired = "expired"
	// UsageErrorRateLimited means the provider refused to say because it was asked too often.
	UsageErrorRateLimited = "rate_limited"
	// UsageErrorUnreachable means the provider could not be asked, or did not answer with usage.
	UsageErrorUnreachable = "unreachable"
)

// UsagePlanLocalHistory is the plan of a snapshot built from the daemon's own session history.
const UsagePlanLocalHistory = "Local history"
