package protocol

import "time"

// Session skill proposal requests: the user installs or declines the skill a session offers. The response is the updated SessionSnapshot.
const (
	MsgSessionSkillProposalResolveReq  = "session.skill_proposal.resolve.request"
	MsgSessionSkillProposalResolveResp = "session.skill_proposal.resolve.response"
)

// These bound a proposed skill, which the user is to read in full.
const (
	MaxSkillProposalDescriptionChars  = 500
	MaxSkillProposalInstructionsChars = 8000
	MaxSkillProposalReasonChars       = 300
)

// SkillProposal is a way of working a session found out and offers as a skill for later sessions of every agent on its host. Nothing is installed until the user agrees.
type SkillProposal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Description says when to use the skill; agents choose by it.
	Description  string    `json:"description"`
	Instructions string    `json:"instructions"`
	Reason       string    `json:"reason"`
	CreatedAt    time.Time `json:"createdAt"`
}

// SessionSkillProposalResolveRequest answers a proposal. With Install the host installs a skill of the given name, description and instructions, which are what the user saw and may have changed.
type SessionSkillProposalResolveRequest struct {
	SessionID    string `json:"sessionId"`
	ProposalID   string `json:"proposalId"`
	Install      bool   `json:"install,omitempty"`
	Name         string `json:"name,omitempty"`
	Description  string `json:"description,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}
