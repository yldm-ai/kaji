//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestConnectorHintsNameTheBotAsItIsCalledNow reads how to ask a bot that got another handle and another channel since its connectors were added, which the host still describes with the ones before.
func TestConnectorHintsNameTheBotAsItIsCalledNow(t *testing.T) {
	const before = "Mention @scout in #old or DM @scout"
	hint := func(kind protocol.BotConnectorKind, place string) func(*core.Scope) string {
		return func(cx *core.Scope) string {
			return LocalizedConnectorHint(cx, protocol.BotConnector{Kind: kind, ChannelOrRepo: place, HowToAsk: before}, "@ranger")
		}
	}
	you := func(cx *core.Scope) string { return BotGroupSenderDisplay(cx, "owner", "") }
	for language, want := range map[string]map[string]func(*core.Scope) string{
		"en": {
			"Mention @ranger in #new or DM @ranger":                          hint(protocol.BotConnectorSlack, "#new"),
			"Mention @ranger in a channel or send a DM":                      hint(protocol.BotConnectorSlack, ""),
			"Mention @kaji ranger on an issue or PR in org/repo":             hint(protocol.BotConnectorGitHub, "org/repo"),
			"Mention @Kaji on an issue of team Core or add label bot:ranger": hint(protocol.BotConnectorLinear, "Core"),
			"The tools of the MCP server files are for this bot only":        hint(protocol.BotConnectorMCP, "files"),
			"You": you,
		},
		"ja": {
			"#new で @ranger をメンション、または @ranger に DM":            hint(protocol.BotConnectorSlack, "#new"),
			"チーム Core の Issue で @Kaji をメンション、またはラベル bot:ranger": hint(protocol.BotConnectorLinear, "Core"),
			"自分": you,
		},
		"zh-Hans": {
			"在 #new 提及 @ranger 或直接私信 @ranger":          hint(protocol.BotConnectorSlack, "#new"),
			"在 org/repo 的 Issue / PR 中提及 @kaji ranger": hint(protocol.BotConnectorGitHub, "org/repo"),
			"我": you,
		},
	} {
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			for text, of := range want {
				if got := of(cx); got != text {
					t.Errorf("%s: %q, want %q", language, got, text)
				}
			}
			return core.Group{}
		}, nsgotest.Environment(core.Environment{Locale: language}))
	}
}
