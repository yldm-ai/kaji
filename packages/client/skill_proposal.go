package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ResolveSkillProposal installs or declines the skill that a session offers.
func (c *Client) ResolveSkillProposal(ctx context.Context, req protocol.SessionSkillProposalResolveRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionSkillProposalResolveReq, req, &out)
	return out, err
}
