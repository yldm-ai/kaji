package protocol

import (
	"cmp"
	"strings"
)

// Decisions of a ChatAnswer.
const (
	ChatAllowed  = "allowed"
	ChatDenied   = "denied"
	ChatAnswered = "answered"
)

// ChatAnswer details a notification row about a request of the session that somebody answered in a chat service.
type ChatAnswer struct {
	Service BotConnectorKind `json:"service"`
	// Person is the name that PersonID has in the service. The person can change the name, but not the ID.
	Person   string `json:"person,omitempty"`
	PersonID string `json:"personId"`
	Decision string `json:"decision"`
	// Subject is the command, the file or the question.
	Subject string `json:"subject,omitempty"`
	// Answer is what a ChatAnswered question was answered with.
	Answer string `json:"answer,omitempty"`
}

// Who is the person with the ID.
func (a ChatAnswer) Who() string {
	if a.Person == "" || a.Person == a.PersonID {
		return a.PersonID
	}
	return a.Person + " (" + a.PersonID + ")"
}

// Text is the English text of the row, which clients that do not know ChatAnswer show.
func (a ChatAnswer) Text() string {
	did := map[string]string{ChatAllowed: " allowed this once in ", ChatDenied: " refused this in ", ChatAnswered: " answered in "}[a.Decision]
	text := a.Who() + cmp.Or(did, " decided in ") + a.Service.ChatName() + ": " + a.Subject
	if a.Answer != "" {
		text += " " + a.Answer
	}
	return text
}

// ChatName is what the chat service is called.
func (k BotConnectorKind) ChatName() string {
	switch k {
	case BotConnectorTelegram:
		return "Telegram"
	case BotConnectorDiscord:
		return "Discord"
	case BotConnectorFeishu:
		return "Feishu"
	case BotConnectorLark:
		return "Lark"
	case BotConnectorDingTalk:
		return "DingTalk"
	}
	return string(k)
}

// telegramChannels is the ID under which Telegram hands on what any channel posts into the group that is linked to it.
const telegramChannels = "777000"

// NamesPerson reports whether the rule is for one person by the ID that the chat service gave them. A name can go to somebody else, a rule for everybody is for no one, and who writes in the chats of a plugin is only what the plugin says.
func (r BotAccessRule) NamesPerson() bool {
	who := strings.TrimSpace(r.Principal)
	switch r.Source {
	case BotConnectorTelegram, BotConnectorDiscord:
		return who != "" && strings.Trim(who, "0123456789") == "" && (r.Source != BotConnectorTelegram || who != telegramChannels)
	case BotConnectorFeishu, BotConnectorLark:
		return strings.HasPrefix(who, "ou_")
	case BotConnectorDingTalk:
		return who != "" && who != "*" && !strings.HasPrefix(who, "@")
	}
	return false
}
