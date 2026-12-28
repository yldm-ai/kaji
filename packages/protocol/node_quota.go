package protocol

import "slices"

const (
	// MsgNodeCredentialsQuotaReq tells a node whether the quota of its EveryAPI token is used up. EveryAPI refuses such a token in the words it has for one that expired, so the node cannot tell.
	MsgNodeCredentialsQuotaReq  = "node.credentials.quota.request"
	MsgNodeCredentialsQuotaResp = "node.credentials.quota.response"
)

// NodeQuotaRequest is the state of a node's quota. It holds no credential.
type NodeQuotaRequest struct {
	Issuer   string  `json:"issuer"`
	UsedUp   bool    `json:"usedUp"`
	LimitUSD float64 `json:"limitUsd,omitempty"`
}

// NodeQuotaState says how much of its quota a token has left; it is empty while that is enough.
type NodeQuotaState string

const (
	// NodeQuotaLow is a quarter or less.
	NodeQuotaLow NodeQuotaState = "low"
	// NodeQuotaNearlyUsed is a tenth or less. Placement chooses the node no more.
	NodeQuotaNearlyUsed NodeQuotaState = "nearly_used"
	// NodeQuotaUsed is nothing. EveryAPI refuses every request.
	NodeQuotaUsed NodeQuotaState = "used_up"
)

// NodeQuotaOf returns the state of a token that has left of limit US dollars.
func NodeQuotaOf(left, limit float64) NodeQuotaState {
	switch {
	case left <= 0:
		return NodeQuotaUsed
	case left <= limit/10:
		return NodeQuotaNearlyUsed
	case left <= limit/4:
		return NodeQuotaLow
	}
	return ""
}

// NodeQuotaWorse reports whether next is a step further down than before.
func NodeQuotaWorse(before, next NodeQuotaState) bool {
	steps := []NodeQuotaState{"", NodeQuotaLow, NodeQuotaNearlyUsed, NodeQuotaUsed}
	return slices.Index(steps, next) > slices.Index(steps, before)
}
