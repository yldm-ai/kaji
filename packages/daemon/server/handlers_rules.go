//go:build !js

package server

import (
	"encoding/json"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleRuleProposalRPC takes the rules a session proposed off it once the user decided about them. The rules themselves live with the client.
func (d *Daemon) handleRuleProposalRPC(client *wsClient, sm protocol.SessionMessage) bool {
	var req protocol.SessionRuleProposalResolveRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		d.sendSessionReply(client, protocol.MsgSessionRuleProposalResolveResp, sm.RequestID, nil, err)
		return true
	}
	ag, err := d.sessions.ResolveRuleProposal(req.SessionID, req.ProposalID)
	d.sendSessionReply(client, protocol.MsgSessionRuleProposalResolveResp, sm.RequestID, ag, err)
	return true
}

// handleSkillProposalRPC installs or declines the skill a session proposed. A skill reaches every later session of the host, so installing one asks for the permission to manage it.
func (d *Daemon) handleSkillProposalRPC(client *wsClient, sm protocol.SessionMessage) bool {
	var req protocol.SessionSkillProposalResolveRequest
	err := json.Unmarshal(sm.Data, &req)
	if err == nil && req.Install && !client.permissions().has(protocol.PermDaemonManage) {
		err = fmt.Errorf("permission denied: installing a skill requires %s", protocol.PermDaemonManage)
	}
	var ag protocol.SessionSnapshot
	if err == nil {
		var install func() error
		if req.Install {
			install = func() error {
				err := d.skills.AddProposed(req.Name, req.Description, req.Instructions)
				if err == nil {
					d.logger().Info("a skill that a session proposed was installed", "session", req.SessionID, "skill", req.Name)
				}
				return err
			}
		}
		ag, err = d.sessions.ResolveSkillProposal(req.SessionID, req.ProposalID, install)
	}
	d.sendSessionReply(client, protocol.MsgSessionSkillProposalResolveResp, sm.RequestID, ag, err)
	return true
}
