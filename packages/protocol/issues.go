package protocol

import "time"

const (
	MsgForgeIssueListReq   = "checkout.forge.issues.list.request"
	MsgForgeIssueListResp  = "checkout.forge.issues.list.response"
	MsgLinearIssueListReq  = "checkout.linear.issues.list.request"
	MsgLinearIssueListResp = "checkout.linear.issues.list.response"
	MsgJiraIssueListReq    = "checkout.jira.issues.list.request"
	MsgJiraIssueListResp   = "checkout.jira.issues.list.response"
)

type ForgeIssue struct {
	Provider   string    `json:"provider,omitempty"`
	Identifier string    `json:"identifier,omitempty"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	Body       string    `json:"body,omitempty"`
	State      string    `json:"state"`
	URL        string    `json:"url"`
	Author     string    `json:"author,omitempty"`
	Labels     []string  `json:"labels,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type ForgeIssueListRequest struct {
	Cwd   string `json:"cwd"`
	State string `json:"state,omitempty"` // "open" | "closed" | "all"
	Limit int    `json:"limit,omitempty"`
}
