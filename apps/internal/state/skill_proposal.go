package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SkillProposal is the skill session sessionID offers as proposalID (tracked), or an empty one once it is settled.
func (s *AppState) SkillProposal(sessionID, proposalID string) protocol.SkillProposal {
	if a := s.Session(sessionID); a != nil && a.SkillProposal != nil && a.SkillProposal.ID == proposalID {
		return *a.SkillProposal
	}
	return protocol.SkillProposal{}
}

// ResolveSkillProposal installs or declines the skill a session offers, and calls done with what the host said.
func (s *AppState) ResolveSkillProposal(req protocol.SessionSkillProposalResolveRequest, done func(error)) {
	cl := s.Client()
	if cl == nil {
		done(s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		a, err := cl.ResolveSkillProposal(ctx, req)
		s.Scope.Post(func() {
			if err == nil {
				s.upsertSession(a)
			}
			done(err)
		})
	}()
}
