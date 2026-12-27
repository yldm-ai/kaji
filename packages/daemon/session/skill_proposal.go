//go:build !js

package session

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetSkillCheck sets what cleans up a skill that a session proposes, and refuses one that this host could not install.
func (m *Manager) SetSkillCheck(check func(protocol.SkillProposal) (protocol.SkillProposal, error)) {
	m.skillCheck = check
}

// ProposeSkill records a skill for later sessions that sessionID offers. Nothing is installed: the user reads it on a card and installs or declines it.
func (m *Manager) ProposeSkill(sessionID string, p protocol.SkillProposal) (protocol.SkillProposal, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SkillProposal{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	red := m.redactorFor(snap.WorkspaceID)
	p.ID, p.CreatedAt = "skill-"+uuid.NewString()[:8], time.Now().UTC()
	p.Name = strings.TrimSpace(p.Name)
	for _, text := range []*string{&p.Description, &p.Instructions, &p.Reason} {
		*text = red.Redact(strings.TrimSpace(*text))
	}
	if p.Name == "" || p.Description == "" || p.Instructions == "" || p.Reason == "" {
		return protocol.SkillProposal{}, errors.New("a skill needs its name, a description, its instructions and a reason")
	}
	for _, text := range []struct {
		what, text string
		most       int
	}{
		{"description", p.Description, protocol.MaxSkillProposalDescriptionChars},
		{"instructions", p.Instructions, protocol.MaxSkillProposalInstructionsChars},
		{"reason", p.Reason, protocol.MaxSkillProposalReasonChars},
	} {
		if utf8.RuneCountInString(text.text) > text.most {
			return protocol.SkillProposal{}, fmt.Errorf("the %s of the skill can have %d characters", text.what, text.most)
		}
	}
	if m.skillCheck != nil {
		var err error
		if p, err = m.skillCheck(p); err != nil {
			return protocol.SkillProposal{}, err
		}
	}
	// A session that was told no does not try another, and no session of the project tries this one again.
	for _, settled := range [][2]string{{m.ruleScope(snap), skillKey(p.Name)}, {sessionID, declinedSkill}} {
		if no, err := m.store.RuleSettled(settled[0], settled[1]); err != nil {
			return protocol.SkillProposal{}, err
		} else if no {
			return protocol.SkillProposal{}, errors.New("the user decided about this before; go on with your task")
		}
	}
	for _, a := range m.List("", true) {
		if a.ID != sessionID && a.SkillProposal != nil && skillKey(a.SkillProposal.Name) == skillKey(p.Name) {
			return protocol.SkillProposal{}, errors.New("a skill of this name waits for the user already; go on with your task")
		}
	}
	la.mu.Lock()
	if la.snap.SkillProposal != nil {
		la.mu.Unlock()
		return protocol.SkillProposal{}, errors.New("a skill of yours waits for the user already; go on with your task")
	}
	la.snap.SkillProposal = &p
	_, err := m.saveAndUnlock(la)
	return p, err
}

// declinedSkill is settled for a session whose skill the user declined.
const declinedSkill = "skill declined"

func skillKey(name string) string { return "skill " + strings.ToLower(name) }

// ResolveSkillProposal takes a proposed skill off its session, after install put it on this host or, with none, because the user declined it. One that is gone already, as when two devices answer, is no error.
func (m *Manager) ResolveSkillProposal(sessionID, proposalID string, install func() error) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	m.skillAnswers.Lock()
	defer m.skillAnswers.Unlock()
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	p := snap.SkillProposal
	if p == nil || p.ID != proposalID {
		return snap, nil
	}
	if install != nil {
		if err := install(); err != nil {
			return protocol.SessionSnapshot{}, err
		}
	} else if err := m.store.SettleRule(sessionID, declinedSkill); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	if err := m.store.SettleRule(m.ruleScope(snap), skillKey(p.Name)); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la.mu.Lock()
	la.snap.SkillProposal = nil
	return m.saveAndUnlock(la)
}
