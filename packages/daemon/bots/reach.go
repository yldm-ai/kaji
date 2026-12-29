//go:build !js

package bots

import (
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// reachesAll reports whether the owner lets the person who wrote have the bot work in every project and read every conversation, when the two are alone.
//
// Note: why asking and reaching everything are two permissions, see .agents/notes/implemented/bug-fix/2026-12-29-who-a-bot-works-for-everywhere.md.
func (s *Service) reachesAll(conn protocol.BotConnector, who chatapp.Person) (bool, error) {
	rules, err := s.ListAccessRules(conn.BotID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rules, func(r protocol.BotAccessRule) bool {
		return r.Source == conn.Kind && r.Reach == protocol.BotReachAll && r.AloneWithBot() && ruleNames(r, who)
	}), nil
}

// settleReach decides how far a new rule goes when it does not say: a rule that is saved again keeps what it had, the first person of the bot is taken for its owner, and everybody after stays in their chat.
func (s *Service) settleReach(rule *protocol.BotAccessRule) error {
	if !rule.AloneWithBot() {
		if rule.Reach == protocol.BotReachAll {
			return errors.New("only a person who writes to the bot in a chat service can use all projects and conversations")
		}
		rule.Reach = ""
		return nil
	}
	switch rule.Reach {
	case protocol.BotReachAll, protocol.BotReachChat:
		return nil
	case "":
	default:
		return errors.New("the reach of a person is all or chat")
	}
	rules, err := s.deps.Store.ListBotAccessRules(rule.BotID)
	if err != nil {
		return err
	}
	rule.Reach = protocol.BotReachAll
	for _, r := range rules {
		if r.ID == rule.ID || r.Source == rule.Source && strings.EqualFold(strings.TrimSpace(r.Principal), strings.TrimSpace(rule.Principal)) {
			if r.Reach != "" {
				rule.Reach = r.Reach
				return nil
			}
		} else if r.AloneWithBot() {
			rule.Reach = protocol.BotReachChat
		}
	}
	return nil
}

// settleOldReach decides for the rules from before Kaji asked how far a person reaches. One that cannot be saved stays in its chat.
func (s *Service) settleOldReach() {
	list, err := s.deps.Store.ListBots()
	if err != nil {
		slog.Warn("bots: read whom they work for everywhere", "error", err)
		return
	}
	for _, b := range list {
		rules, err := s.deps.Store.ListBotAccessRules(b.ID)
		if err != nil {
			slog.Warn("bots: read whom a bot works for everywhere", "bot", b.ID, "error", err)
			continue
		}
		first := true
		for _, r := range rules {
			if !r.AloneWithBot() {
				continue
			}
			if r.Reach == "" {
				r.Reach = protocol.BotReachChat
				if first {
					r.Reach = protocol.BotReachAll
				}
				if _, err := s.deps.Store.SaveBotAccessRule(r); err != nil {
					slog.Warn("bots: save whom a bot works for everywhere", "bot", b.ID, "error", err)
				}
			}
			first = false
		}
	}
}
