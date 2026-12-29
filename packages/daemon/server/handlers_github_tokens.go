//go:build !js

package server

import (
	"encoding/json"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maskGitHubTokens hides the tokens of the pool wherever secrets are hidden. One that was removed stays hidden until the daemon ends, since processes that got it may still run.
func (d *Daemon) maskGitHubTokens() {
	values, err := d.githubTokens.Values()
	if err != nil {
		d.logger().Warn("the GitHub tokens are not in use", "err", err)
		return
	}
	for id, value := range values {
		d.secrets.Mask("GITHUB_TOKEN_"+strings.TrimPrefix(id, "gh-"), value)
	}
}

func (d *Daemon) handleGitHubTokenRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgGitHubTokenListReq:
		list, err := d.githubTokens.List()
		out := make([]protocol.GitHubTokenInfo, 0, len(list))
		for _, t := range list {
			out = append(out, protocol.GitHubTokenInfo{ID: t.ID, Label: t.Label, Remaining: t.Remaining, ResetAt: t.ResetAt, LimitedUntil: t.LimitedUntil})
		}
		d.sendSessionReply(client, protocol.MsgGitHubTokenListResp, sm.RequestID, protocol.GitHubTokenListResponse{Tokens: out}, err)
	case protocol.MsgGitHubTokenAddReq:
		var req protocol.GitHubTokenAddRequest
		err := json.Unmarshal(sm.Data, &req)
		var token protocol.GitHubTokenInfo
		if err == nil {
			added, e := d.githubTokens.Add(req.Label, req.Value)
			err = e
			token = protocol.GitHubTokenInfo{ID: added.ID, Label: added.Label, Remaining: added.Remaining, ResetAt: added.ResetAt, LimitedUntil: added.LimitedUntil}
		}
		if err == nil {
			d.maskGitHubTokens()
		}
		d.sendSessionReply(client, protocol.MsgGitHubTokenAddResp, sm.RequestID, protocol.GitHubTokenAddResponse{Token: token}, err)
	case protocol.MsgGitHubTokenRemoveReq:
		var req protocol.GitHubTokenRemoveRequest
		err := json.Unmarshal(sm.Data, &req)
		var ok bool
		if err == nil {
			ok, err = d.githubTokens.Remove(req.ID)
		}
		d.sendSessionReply(client, protocol.MsgGitHubTokenRemoveResp, sm.RequestID, protocol.GitHubTokenRemoveResponse{Removed: ok}, err)
	default:
		return false
	}
	return true
}
