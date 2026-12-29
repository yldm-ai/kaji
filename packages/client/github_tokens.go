package client

import (
	"context"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (c *Client) GitHubTokens(ctx context.Context) ([]protocol.GitHubTokenInfo, error) {
	var out protocol.GitHubTokenListResponse
	err := c.Call(ctx, protocol.MsgGitHubTokenListReq, nil, &out)
	return out.Tokens, err
}
func (c *Client) AddGitHubToken(ctx context.Context, req protocol.GitHubTokenAddRequest) (protocol.GitHubTokenInfo, error) {
	var out protocol.GitHubTokenAddResponse
	err := c.Call(ctx, protocol.MsgGitHubTokenAddReq, req, &out)
	return out.Token, err
}
func (c *Client) RemoveGitHubToken(ctx context.Context, id string) (bool, error) {
	var out protocol.GitHubTokenRemoveResponse
	err := c.Call(ctx, protocol.MsgGitHubTokenRemoveReq, protocol.GitHubTokenRemoveRequest{ID: id}, &out)
	return out.Removed, err
}
