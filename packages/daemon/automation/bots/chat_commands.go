//go:build !js

package bots

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatPastLabel names the conversation that a session belongs to, also after the conversation began anew.
	chatPastLabel = "kaji.bot_chat_past"
	// chatTopicLabel is how the session began, in the words of the person.
	chatTopicLabel = "kaji.bot_chat_topic"

	chatTopicLimit  = 60
	chatThreadsMost = 10
	chatModelsMost  = 30
	chatModelsWait  = 30 * time.Second
)

// chatModel is the model of a conversation: the one that somebody chose there, as long as the bot has the settings it had then.
func (s *Service) chatModel(address string, b protocol.Bot) string {
	c, ok, err := s.deps.Store.GetBotChat(address)
	if err == nil && ok && c.Model != "" && c.ModelInsteadOf == b.Provider+"/"+b.Model {
		return c.Model
	}
	return b.Model
}

func (s *Service) setChatModel(address string, b protocol.Bot, model string) error {
	return s.deps.Store.UpdateBotChat(address, func(c *store.BotChatSettings) {
		c.Model, c.ModelInsteadOf = model, b.Provider+"/"+b.Model
	})
}

// chooseModel answers /model: it lists the models without name, and otherwise changes to the one that name means.
func (s *Service) chooseModel(ctx context.Context, conn protocol.BotConnector, who chatapp.Person, conversation, address, name string) string {
	b, err := s.GetBot(conn.BotID)
	if err != nil || s.deps.Models == nil {
		return "This is not possible right now."
	}
	ctx, cancel := context.WithTimeout(ctx, chatModelsWait)
	defer cancel()
	models := slices.DeleteFunc(slices.Clone(s.deps.Models(ctx, b.Provider)), func(m protocol.AgentModelDefinition) bool { return m.ID == "" || !m.IsSelectable })
	now := s.chatModel(address, b)
	current := func(m protocol.AgentModelDefinition) bool { return m.ID == now || now == "" && m.IsDefault }
	list := func(title string, models []protocol.AgentModelDefinition) string {
		var out strings.Builder
		out.WriteString(title)
		for i, m := range models {
			if i == chatModelsMost {
				fmt.Fprintf(&out, "\nand %d more", len(models)-i)
				break
			}
			out.WriteString("\n- " + modelName(m))
			if current(m) {
				out.WriteString(" (in use)")
			}
		}
		return out.String()
	}
	if name == "" {
		if len(models) == 0 {
			return "There are no models to choose from."
		}
		return list("Models:", models) + "\n\n/model and a part of a name changes it for this conversation."
	}
	// A rule for everybody lets people ask, not choose what their questions cost.
	conn.ChannelOrRepo = ""
	if named, err := s.chatCallerAllowed(conn, who); err != nil || !named {
		return "Only people whom the owner of this bot named can change the model."
	}
	found := findModels(models, name)
	switch len(found) {
	case 0:
		return "No model has this name. /model lists them."
	case 1:
	default:
		return list("Which one?", found)
	}
	model := found[0]
	if err := s.setChatModel(address, b, model.ID); err != nil {
		slog.Warn("bots: the model of a chat could not be saved", "connector", conn.ID, "error", err)
		return "This is not possible right now."
	}
	if a, ok := s.chatSession(conversation, func(a protocol.SessionSnapshot) bool { return a.Provider == b.Provider }); ok {
		if _, err := s.deps.Sessions.Update(protocol.UpdateSessionRequest{SessionID: a.ID, Model: model.ID}); err != nil {
			return "This is not possible right now."
		}
	}
	return "This conversation uses " + modelName(model) + " from the next message on."
}

func modelName(m protocol.AgentModelDefinition) string { return cmp.Or(m.Label, m.ID) }

func isASCIIOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiLowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func containsASCIILower(s, lowerNeedle string) bool {
	m := len(lowerNeedle)
	if m == 0 {
		return true
	}
	if len(s) < m {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - m
	for i := 0; i <= limit; i++ {
		if asciiLowerByte(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < m; j++ {
			if asciiLowerByte(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// findModels is the model with this name, or all whose name or ID contains it.
func findModels(models []protocol.AgentModelDefinition, name string) []protocol.AgentModelDefinition {
	lowerName := strings.ToLower(name)
	asciiNeedle := isASCIIOnly(lowerName)
	var part []protocol.AgentModelDefinition
	for i := range models {
		m := models[i]
		if strings.EqualFold(m.ID, lowerName) || strings.EqualFold(m.Label, lowerName) {
			return []protocol.AgentModelDefinition{m}
		}
		for _, a := range m.Aliases {
			if strings.EqualFold(a, lowerName) {
				return []protocol.AgentModelDefinition{m}
			}
		}
		if asciiNeedle {
			if containsASCIILower(m.ID, lowerName) || containsASCIILower(m.Label, lowerName) {
				part = append(part, m)
			}
		} else if strings.Contains(strings.ToLower(m.ID), lowerName) || strings.Contains(strings.ToLower(m.Label), lowerName) {
			part = append(part, m)
		}
	}
	return part
}

// chatThreads are the sessions that a conversation had, oldest first, so that each keeps its number.
func (s *Service) chatThreads(conversation string) []protocol.SessionSnapshot {
	list := slices.DeleteFunc(s.deps.Sessions.List("", true), func(a protocol.SessionSnapshot) bool {
		return a.Labels[chatLabel] != conversation && a.Labels[chatPastLabel] != conversation
	})
	slices.SortFunc(list, func(a, b protocol.SessionSnapshot) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return list
}

// listThreads answers /threads.
func (s *Service) listThreads(conversation string) string {
	var out strings.Builder
	shown := 0
	threads := s.chatThreads(conversation)
	for i, a := range slices.Backward(threads) {
		if a.Archived || shown == chatThreadsMost {
			continue
		}
		shown++
		// Not as a list, which the services would number anew.
		fmt.Fprintf(&out, "\n#%d %s, %s", i+1, cmp.Or(a.Labels[chatTopicLabel], a.Title), a.CreatedAt.Local().Format(time.DateOnly))
		if a.Labels[chatLabel] == conversation {
			out.WriteString(" (this one)")
		}
	}
	if shown == 0 {
		return "There are no conversations yet."
	}
	return "Conversations:" + out.String() + "\n/continue and a number goes back to one."
}

// continueThread answers /continue: the next message goes to an earlier session of the conversation, the last one without a number.
func (s *Service) continueThread(conn protocol.BotConnector, conversation, address, number string) string {
	b, err := s.GetBot(conn.BotID)
	if err != nil {
		return "This is not possible right now."
	}
	setup, err := s.chatSetup(address, "", b)
	if err != nil {
		return "This is not possible right now."
	}
	threads := s.chatThreads(conversation)
	i := -1
	if number == "" {
		for n, a := range threads {
			if !a.Archived && a.Labels[chatLabel] != conversation && a.Labels[chatSetupLabel] == setup.mark {
				i = n
			}
		}
	} else if n, err := strconv.Atoi(strings.TrimPrefix(number, "#")); err == nil && n > 0 && n <= len(threads) && !threads[n-1].Archived {
		i = n - 1
	}
	if i < 0 {
		return "There is no such conversation. /threads lists them."
	}
	a := threads[i]
	topic := cmp.Or(a.Labels[chatTopicLabel], a.Title)
	if a.Labels[chatLabel] == conversation {
		return "This is that conversation: " + topic
	}
	// Its folder and instructions are those of its start, which the owner has changed since.
	if a.Labels[chatSetupLabel] != setup.mark {
		return "The owner of this bot has changed the settings of this chat since then, so that conversation cannot go on."
	}
	// It goes on as the bot is set now, so that a mode the owner has narrowed since does not come back.
	change := protocol.UpdateSessionRequest{
		SessionID: a.ID, Mode: mapBotPermToSessionMode(s.outsidePermissionMode(b)), Model: s.chatModel(address, b),
		Labels: map[string]string{chatLabel: conversation, chatPastLabel: conversation},
	}
	switch {
	case a.Provider != b.Provider:
		change.Provider = b.Provider
	case change.Model == "" && a.Model != "":
		err = s.setChatModel(address, b, a.Model)
	}
	s.endChat(conversation)
	if err == nil {
		_, err = s.deps.Sessions.Update(change)
	}
	if err != nil {
		slog.Warn("bots: a conversation could not go on", "connector", conn.ID, "error", err)
		return "This is not possible right now."
	}
	return "Back to: " + topic
}

// chatTopic is how a message begins, as the name of the conversation that it starts.
func chatTopic(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if len(line) <= chatTopicLimit {
		return line
	}
	count := 0
	for i := range line {
		if count == chatTopicLimit {
			return strings.TrimSpace(line[:i]) + "…"
		}
		count++
	}
	return line
}
