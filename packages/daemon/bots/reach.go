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

// settleReach decides how far a new rule goes when it does not say: a person who is saved again keeps what they had, the first person a bot ever gets is taken for its owner, and everybody after stays in their chat until the owner turns their switch on.
func (s *Service) settleReach(rule *protocol.BotAccessRule) error {
	if !rule.AloneWithBot() {
		if rule.Reach == protocol.BotReachAll {
			return errors.New("only a person who writes to the bot in a chat service can use all projects and conversations")
		}
		rule.Reach = ""
		return nil
	}
	switch rule.Reach {
	case "", protocol.BotReachAll, protocol.BotReachChat:
	default:
		return errors.New("the reach of a person is all or chat")
	}
	rules, err := s.deps.Store.ListBotAccessRules(rule.BotID)
	if err != nil {
		return err
	}
	handedOn := false
	for _, r := range rules {
		if r.Source == rule.Source && strings.EqualFold(strings.TrimSpace(r.Principal), strings.TrimSpace(rule.Principal)) {
			if rule.Reach == "" {
				rule.Reach = r.Reach
			}
		} else if r.ID == rule.ID {
			handedOn = true
		}
	}
	first := false
	if _, _, err := s.deps.Store.UpdateBot(rule.BotID, func(b *protocol.Bot) { first, b.HadPerson = !b.HadPerson, true }); err != nil {
		return err
	}
	if handedOn {
		// The rule names somebody else now, who does not take over what the one before was given.
		rule.Reach = protocol.BotReachChat
	}
	if rule.Reach == "" {
		rule.Reach = protocol.BotReachChat
		if first && rule.Source != protocol.BotConnectorPlugin {
			rule.Reach = protocol.BotReachAll
		}
	}
	return nil
}

// settleOldReach decides for the rules from before Kaji asked how far a person reaches. The only person of a bot is its owner, and of several the oldest one if they may also decide in the chat. Everybody else stays in their chat, as does one whose rule cannot be saved.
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
		rules = slices.DeleteFunc(slices.Clone(rules), func(r protocol.BotAccessRule) bool { return !r.AloneWithBot() })
		if len(rules) == 0 || !slices.ContainsFunc(rules, func(r protocol.BotAccessRule) bool { return r.Reach == "" }) {
			continue
		}
		owner := ""
		if first := rules[0]; !b.HadPerson && first.Source != protocol.BotConnectorPlugin && (len(rules) == 1 || first.MayDecide && first.NamesPerson()) {
			owner = first.ID
		}
		for _, r := range rules {
			if r.Reach != "" {
				continue
			}
			r.Reach = protocol.BotReachChat
			if r.ID == owner {
				r.Reach = protocol.BotReachAll
			}
			if _, err := s.deps.Store.SaveBotAccessRule(r); err != nil {
				slog.Warn("bots: save whom a bot works for everywhere", "bot", b.ID, "error", err)
			}
		}
		if _, _, err := s.deps.Store.UpdateBot(b.ID, func(b *protocol.Bot) { b.HadPerson = true }); err != nil {
			slog.Warn("bots: save that a bot has a person", "bot", b.ID, "error", err)
		}
	}
}
