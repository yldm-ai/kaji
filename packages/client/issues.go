package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListForgeIssues lists issues of cwd's forge repository (GitHub, GitLab, Gitea, Forgejo, or Codeberg).
func (c *Client) ListForgeIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgForgeIssueListReq, protocol.ForgeIssueListRequest{
		Cwd:   cwd,
		State: state,
		Limit: limit,
	}, &out)
	return out, err
}

// ListLinearIssues returns open Linear issues for the configured Linear account.
func (c *Client) ListLinearIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgLinearIssueListReq, map[string]any{"state": state, "limit": limit}, &out)
	return out, err
}

// ListJiraIssues returns issues from the configured Jira instance.
func (c *Client) ListJiraIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	var out []protocol.ForgeIssue
	err := c.Call(ctx, protocol.MsgJiraIssueListReq, map[string]any{"state": state, "limit": limit}, &out)
	return out, err
}
