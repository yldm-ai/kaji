package protocol

import "time"

const (
	MsgGitHubTokenListReq    = "github.token.list.request"
	MsgGitHubTokenListResp   = "github.token.list.response"
	MsgGitHubTokenAddReq     = "github.token.add.request"
	MsgGitHubTokenAddResp    = "github.token.add.response"
	MsgGitHubTokenRemoveReq  = "github.token.remove.request"
	MsgGitHubTokenRemoveResp = "github.token.remove.response"
)

type GitHubTokenInfo struct {
	ID           string     `json:"id"`
	Label        string     `json:"label,omitempty"`
	Remaining    *int       `json:"remaining,omitempty"`
	ResetAt      *time.Time `json:"resetAt,omitempty"`
	LimitedUntil *time.Time `json:"limitedUntil,omitempty"`
}

type GitHubTokenListResponse struct {
	Tokens []GitHubTokenInfo `json:"tokens"`
}
type GitHubTokenAddRequest struct {
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}
type GitHubTokenAddResponse struct {
	Token GitHubTokenInfo `json:"token"`
}
type GitHubTokenRemoveRequest struct {
	ID string `json:"id"`
}
type GitHubTokenRemoveResponse struct {
	Removed bool `json:"removed"`
}
