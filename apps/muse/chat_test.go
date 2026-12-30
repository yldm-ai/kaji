//go:build !js

package main

import (
	"fmt"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
	"strings"
	"testing"
	"time"
)

func TestFocusedChat(t *testing.T) {
	a := focused.Start(t, shell.Client, "chat", false)
	const wait = 15 * time.Second
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Check the release plan")
	a.Press("id:bot-chat-send-btn")
	a.WaitFor("text:Check the release plan", wait)
	a.Type("id:focus-search", "PLANNING")
	a.WaitForGone("id:chat-bot-"+a.Bot.ID, wait)
	a.WaitFor("id:chat-group-"+a.Group.ID, wait)
	a.Press("id:chat-group-" + a.Group.ID)
	a.WaitFor("id:bot-group-composer", wait)
	a.Type("id:bot-group-composer", "Review our integration tests")
	a.Press("id:bot-group-send-btn")
	a.WaitFor("text:Review our integration tests", wait)
	a.Screenshot("chat")
}

// A bot that asks waits for the answer, so its page has to show the question. The suggestions below fill the window, and once took all its height from the conversation.
func TestABotAsksInItsChat(t *testing.T) {
	a := focused.Start(t, shell.Client, "chat", false)
	const wait = 15 * time.Second
	// Each planned item gets a suggestion.
	for i := range 8 {
		if _, err := a.Client.UpsertBotItem(t.Context(), protocol.BotItem{BotID: a.Bot.ID, AssigneeType: "bot", Title: fmt.Sprintf("Step %d", i), Status: protocol.BotItemPlanned}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Client.RunBotLookAround(t.Context(), a.Bot.ID); err != nil {
		t.Fatal(err)
	}
	var suggestions []protocol.BotSuggestion
	a.WaitUntil(wait, func() (enough bool) {
		var err error
		if suggestions, err = a.Client.ListBotSuggestions(t.Context(), a.Bot.ID, false); err != nil {
			t.Fatal(err)
		}
		return len(suggestions) >= 5
	})
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-suggestion-accept-"+suggestions[0].ID, wait)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Plan the release")
	a.Press("id:bot-chat-send-btn")
	a.WaitFor("id:plan-approval-card", wait)
	a.WaitFor("id:bot-home-messages", wait)
	if h := a.Find("id:bot-home-messages").Bounds().Size.Height; h < 20 {
		t.Errorf("the conversation is %v points high", h)
	}
	a.Screenshot("chat-question")
	a.Advance(state.CardGuard)
	a.Press("id:plan-approve-btn")
	a.WaitForGone("id:plan-approval-card", wait)
}

func TestLiveDirectAndGroup(t *testing.T) {
	a := focused.Live(t, shell.Client, "chat")
	const wait = 30 * time.Second
	a.WaitFor("id:chat-bot-"+a.Bot.ID, wait)
	a.Press("id:chat-bot-" + a.Bot.ID)
	a.WaitFor("id:bot-chat-input", wait)
	a.Type("id:bot-chat-input", "Reply with just the product of 67 and 89, no commas. Do not use tools.")
	a.Press("id:bot-chat-send-btn")
	a.WaitForReply(t, "5963")
	a.WaitFor("text:5963", wait)
	a.Press("id:chat-group-" + a.Group.ID)
	a.WaitFor("id:bot-group-composer", wait)
	a.Type("id:bot-group-composer", "@atlas Reply with just the product of 53 and 79, no commas. Do not use tools.")
	a.Press("id:bot-group-send-btn")
	a.WaitUntil(150*time.Second, func() bool {
		list, err := a.Client.ListBotGroupMessages(t.Context(), a.Group.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.SenderType == "bot" && m.SenderID == a.Bot.ID && !m.IsError && strings.Contains(m.Content, "4187") {
				return true
			}
		}
		return false
	})
	a.WaitFor("text:4187", wait)
}
